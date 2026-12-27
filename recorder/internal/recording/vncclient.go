package recording

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"net"
	"strings"
	"time"
)

// vncClient is a minimal RFB *client* used only to grab framebuffer keyframes
// from the workspace. It is deliberately tiny: it negotiates RFB 3.8 with
// security-type None, forces Raw encoding (TigerVNC obliges), and decodes Raw
// FramebufferUpdate rectangles into an *image.RGBA.
//
// Why roll our own instead of a library: the maintained Go VNC libs are either
// stale (amitbet/vnc2video, 2019, with a nil-ColorModel footgun and an unused
// mjpeg dep) or need the same Raw-only conversion shim anyway. Raw decoding is
// ~100 LOC, has no dependencies, and is the most robust path for screenshots.
//
// Not safe for concurrent use; frames.go serializes all access behind a mutex.
type vncClient struct {
	conn net.Conn

	width, height int
	// pixel format (from ServerInit). We request our own 32bpp BGRX-ish format
	// in SetPixelFormat so decoding is a fixed, known layout.
	bytesPerPixel int

	// our requested pixel format fields (true-colour, 32bpp, 8/8/8)
	redShift, greenShift, blueShift uint8
}

// dialVNC connects to addr, performs the RFB 3.8 handshake with security None,
// reads ServerInit, then sets our preferred pixel format and Raw-only encoding.
// When addr starts with "/" it is treated as a Unix socket path (API.md §4:
// /run/aos/rfb.sock); otherwise it is a TCP host:port with the given timeout.
func dialVNC(addr string, timeout time.Duration) (*vncClient, error) {
	var conn net.Conn
	var err error
	if strings.HasPrefix(addr, "/") {
		conn, err = net.Dial("unix", addr)
	} else {
		conn, err = net.DialTimeout("tcp", addr, timeout)
	}
	if err != nil {
		return nil, fmt.Errorf("dial %s: %w", addr, err)
	}
	c := &vncClient{conn: conn}
	if err := c.handshake(); err != nil {
		conn.Close()
		return nil, err
	}
	if err := c.setup(); err != nil {
		conn.Close()
		return nil, err
	}
	return c, nil
}

func (c *vncClient) Close() error {
	if c.conn != nil {
		return c.conn.Close()
	}
	return nil
}

// handshake performs ProtocolVersion + Security(None) + SecurityResult + ClientInit
// + ServerInit for RFB 3.8.
func (c *vncClient) handshake() error {
	// --- ProtocolVersion: server sends 12 bytes, we reply with our version. ---
	ver := make([]byte, 12)
	if _, err := io.ReadFull(c.conn, ver); err != nil {
		return fmt.Errorf("read ProtocolVersion: %w", err)
	}
	// Always reply 3.8 (TigerVNC offers it; noVNC stack is 3.8).
	if _, err := c.conn.Write([]byte("RFB 003.008\n")); err != nil {
		return fmt.Errorf("write ProtocolVersion: %w", err)
	}

	// --- Security (3.8): U8 count, then that many U8 types. ---
	var nTypes [1]byte
	if _, err := io.ReadFull(c.conn, nTypes[:]); err != nil {
		return fmt.Errorf("read security count: %w", err)
	}
	if nTypes[0] == 0 {
		// Failure: U32 reason-length + reason string.
		return errors.New("server refused connection during security negotiation")
	}
	types := make([]byte, nTypes[0])
	if _, err := io.ReadFull(c.conn, types); err != nil {
		return fmt.Errorf("read security types: %w", err)
	}
	hasNone := false
	for _, t := range types {
		if t == 1 { // None
			hasNone = true
		}
	}
	if !hasNone {
		return fmt.Errorf("server does not offer security-type None: %v", types)
	}
	// Choose None.
	if _, err := c.conn.Write([]byte{1}); err != nil {
		return fmt.Errorf("write security choice: %w", err)
	}

	// --- SecurityResult (present under 3.8 even for None): U32 status. ---
	var res [4]byte
	if _, err := io.ReadFull(c.conn, res[:]); err != nil {
		return fmt.Errorf("read SecurityResult: %w", err)
	}
	if binary.BigEndian.Uint32(res[:]) != 0 {
		return errors.New("SecurityResult failed")
	}

	// --- ClientInit: 1 byte shared-flag (1 = shared, don't disconnect others). ---
	if _, err := c.conn.Write([]byte{1}); err != nil {
		return fmt.Errorf("write ClientInit: %w", err)
	}

	// --- ServerInit: U16 w, U16 h, 16-byte PIXEL_FORMAT, U32 name-len, name. ---
	hdr := make([]byte, 24)
	if _, err := io.ReadFull(c.conn, hdr); err != nil {
		return fmt.Errorf("read ServerInit: %w", err)
	}
	c.width = int(binary.BigEndian.Uint16(hdr[0:2]))
	c.height = int(binary.BigEndian.Uint16(hdr[2:4]))
	nameLen := int(binary.BigEndian.Uint32(hdr[20:24]))
	if nameLen > 0 {
		name := make([]byte, nameLen)
		if _, err := io.ReadFull(c.conn, name); err != nil {
			return fmt.Errorf("read ServerInit name: %w", err)
		}
	}
	return nil
}

// setup sends SetPixelFormat (32bpp true-colour, R8 G8 B8) and SetEncodings([Raw]).
func (c *vncClient) setup() error {
	c.bytesPerPixel = 4
	c.redShift, c.greenShift, c.blueShift = 16, 8, 0

	// SetPixelFormat (type 0): 1 type + 3 pad + 16 PIXEL_FORMAT.
	spf := make([]byte, 20)
	spf[0] = 0
	pf := spf[4:]
	pf[0] = 32                                // bits-per-pixel
	pf[1] = 24                                // depth
	pf[2] = 1                                 // big-endian-flag: we read bytes big-endian so shifts apply directly
	pf[3] = 1                                 // true-colour-flag
	binary.BigEndian.PutUint16(pf[4:6], 255)  // red-max
	binary.BigEndian.PutUint16(pf[6:8], 255)  // green-max
	binary.BigEndian.PutUint16(pf[8:10], 255) // blue-max
	pf[10] = c.redShift
	pf[11] = c.greenShift
	pf[12] = c.blueShift
	// pf[13:16] padding
	if _, err := c.conn.Write(spf); err != nil {
		return fmt.Errorf("write SetPixelFormat: %w", err)
	}

	// SetEncodings (type 2): 1 type + 1 pad + U16 count + N*S32. Just Raw (0).
	se := make([]byte, 8)
	se[0] = 2
	binary.BigEndian.PutUint16(se[2:4], 1)
	binary.BigEndian.PutUint32(se[4:8], 0) // Raw
	if _, err := c.conn.Write(se); err != nil {
		return fmt.Errorf("write SetEncodings: %w", err)
	}
	return nil
}

// Capture requests a full, non-incremental FramebufferUpdate and decodes it to
// an RGBA image. deadline bounds the whole operation.
func (c *vncClient) Capture(deadline time.Time) (*image.RGBA, error) {
	_ = c.conn.SetDeadline(deadline)
	defer c.conn.SetDeadline(time.Time{})

	// FramebufferUpdateRequest (type 3): incremental=0 (full), x=0,y=0,w,h.
	req := make([]byte, 10)
	req[0] = 3
	req[1] = 0 // non-incremental: force a full frame
	binary.BigEndian.PutUint16(req[2:4], 0)
	binary.BigEndian.PutUint16(req[4:6], 0)
	binary.BigEndian.PutUint16(req[6:8], uint16(c.width))
	binary.BigEndian.PutUint16(req[8:10], uint16(c.height))
	if _, err := c.conn.Write(req); err != nil {
		return nil, fmt.Errorf("write FramebufferUpdateRequest: %w", err)
	}

	img := image.NewRGBA(image.Rect(0, 0, c.width, c.height))
	return c.readUpdate(img)
}

// readUpdate reads server→client messages until it has consumed one full
// FramebufferUpdate, decoding Raw rectangles into img. Non-update messages
// (SetColourMapEntries, Bell, ServerCutText) are skipped.
func (c *vncClient) readUpdate(img *image.RGBA) (*image.RGBA, error) {
	for {
		var t [1]byte
		if _, err := io.ReadFull(c.conn, t[:]); err != nil {
			return nil, fmt.Errorf("read message type: %w", err)
		}
		switch t[0] {
		case 0: // FramebufferUpdate
			return c.readFramebufferUpdate(img)
		case 1: // SetColourMapEntries
			if err := c.skipColourMap(); err != nil {
				return nil, err
			}
		case 2: // Bell — no body
		case 3: // ServerCutText: 3 pad + U32 len + text
			if err := c.skipServerCutText(); err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("unexpected server message type %d", t[0])
		}
	}
}

func (c *vncClient) readFramebufferUpdate(img *image.RGBA) (*image.RGBA, error) {
	hdr := make([]byte, 3) // 1 pad + U16 number-of-rectangles
	if _, err := io.ReadFull(c.conn, hdr); err != nil {
		return nil, fmt.Errorf("read FBUpdate header: %w", err)
	}
	nRects := int(binary.BigEndian.Uint16(hdr[1:3]))
	for range nRects {
		rhdr := make([]byte, 12) // U16 x,y,w,h + S32 encoding
		if _, err := io.ReadFull(c.conn, rhdr); err != nil {
			return nil, fmt.Errorf("read rect header: %w", err)
		}
		x := int(binary.BigEndian.Uint16(rhdr[0:2]))
		y := int(binary.BigEndian.Uint16(rhdr[2:4]))
		w := int(binary.BigEndian.Uint16(rhdr[4:6]))
		h := int(binary.BigEndian.Uint16(rhdr[6:8]))
		enc := int32(binary.BigEndian.Uint32(rhdr[8:12]))
		if enc != 0 {
			return nil, fmt.Errorf("non-Raw encoding %d (we forced Raw)", enc)
		}
		if err := c.readRawRect(img, x, y, w, h); err != nil {
			return nil, err
		}
	}
	return img, nil
}

// readRawRect reads w*h*bpp Raw pixels and writes them into img at (x,y).
func (c *vncClient) readRawRect(img *image.RGBA, x, y, w, h int) error {
	bpp := c.bytesPerPixel
	row := make([]byte, w*bpp)
	for ry := range h {
		if _, err := io.ReadFull(c.conn, row); err != nil {
			return fmt.Errorf("read raw row: %w", err)
		}
		// Destination offset in img.Pix for the start of this row.
		dstBase := img.PixOffset(x, y+ry)
		for rx := range w {
			px := row[rx*bpp : rx*bpp+bpp]
			// We requested big-endian 32bpp with R<<16, G<<8, B<<0, so the 4
			// bytes arrive as [unused, R, G, B] → px[1]=R, px[2]=G, px[3]=B.
			d := dstBase + rx*4
			img.Pix[d+0] = px[1] // R
			img.Pix[d+1] = px[2] // G
			img.Pix[d+2] = px[3] // B
			img.Pix[d+3] = 0xff  // A (opaque)
		}
	}
	return nil
}

func (c *vncClient) skipColourMap() error {
	hdr := make([]byte, 5) // 1 pad + U16 first-colour + U16 number-of-colours
	if _, err := io.ReadFull(c.conn, hdr); err != nil {
		return err
	}
	n := int(binary.BigEndian.Uint16(hdr[3:5]))
	_, err := io.CopyN(io.Discard, c.conn, int64(n*6)) // each colour = 3*U16
	return err
}

func (c *vncClient) skipServerCutText() error {
	hdr := make([]byte, 7) // 3 pad + U32 len
	if _, err := io.ReadFull(c.conn, hdr); err != nil {
		return err
	}
	n := int(binary.BigEndian.Uint32(hdr[3:7]))
	_, err := io.CopyN(io.Discard, c.conn, int64(n))
	return err
}
