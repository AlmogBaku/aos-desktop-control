// Package rfbtest provides a minimal fake RFB server used as a test substrate by
// the recording and proxy packages. It lives in a normal (non-_test.go) package
// so it can be imported across package boundaries; it is only ever referenced
// from test files, so it adds no weight to the production binary.
package rfbtest

import (
	"encoding/binary"
	"io"
	"net"
	"sync"
	"testing"
)

// FakeRFBServer is a minimal RFB *server* substrate for tests: it performs the
// 3.8 / security-None handshake, accepts SetPixelFormat / SetEncodings, and
// answers each non-incremental FramebufferUpdateRequest with a Raw full-frame of
// a solid color (so the client decode is verifiable). It also records every
// client→server byte for tap assertions.
//
// It speaks exactly the dialect the vnc client and the browser tap expect; it is
// NOT a general VNC server.
type FakeRFBServer struct {
	ln    net.Listener
	w, h  int
	color [3]byte // R,G,B of the solid frame
	tb    testing.TB

	mu       sync.Mutex
	received []byte // all client→server bytes after the handshake
	conns    int
}

// New starts a fake RFB server listening on a random loopback port, serving
// frames of the given size and solid color. It is stopped via Close (callers
// typically defer it or register it with t.Cleanup).
func New(tb testing.TB, w, h int, color [3]byte) *FakeRFBServer {
	tb.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		tb.Fatalf("listen: %v", err)
	}
	s := &FakeRFBServer{ln: ln, w: w, h: h, color: color, tb: tb}
	go s.acceptLoop()
	return s
}

// Addr returns the host:port the server is listening on.
func (s *FakeRFBServer) Addr() string { return s.ln.Addr().String() }

// Close stops the listener.
func (s *FakeRFBServer) Close() { _ = s.ln.Close() }

// RecvBytes returns a copy of all client→server bytes seen after the handshake.
func (s *FakeRFBServer) RecvBytes() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := make([]byte, len(s.received))
	copy(cp, s.received)
	return cp
}

// ConnCount returns the number of connections accepted so far.
func (s *FakeRFBServer) ConnCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conns
}

func (s *FakeRFBServer) acceptLoop() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.conns++
		s.mu.Unlock()
		go s.handle(conn)
	}
}

func (s *FakeRFBServer) handle(conn net.Conn) {
	defer conn.Close()

	// ProtocolVersion: send, then read the client's 12-byte reply.
	if _, err := conn.Write([]byte("RFB 003.008\n")); err != nil {
		return
	}
	if _, err := io.ReadFull(conn, make([]byte, 12)); err != nil {
		return
	}

	// Security: offer [None], read 1-byte choice, send SecurityResult OK.
	_, _ = conn.Write([]byte{1, 1}) // count=1, type None
	if _, err := io.ReadFull(conn, make([]byte, 1)); err != nil {
		return
	}
	_, _ = conn.Write([]byte{0, 0, 0, 0}) // SecurityResult OK

	// ClientInit: read 1 shared-flag byte.
	if _, err := io.ReadFull(conn, make([]byte, 1)); err != nil {
		return
	}

	// ServerInit: w, h, 16-byte pixel format, name-length, name.
	si := make([]byte, 24)
	binary.BigEndian.PutUint16(si[0:2], uint16(s.w))
	binary.BigEndian.PutUint16(si[2:4], uint16(s.h))
	si[4] = 32 // bpp
	si[5] = 24 // depth
	si[6] = 1  // big-endian
	si[7] = 1  // true-colour
	binary.BigEndian.PutUint16(si[8:10], 255)
	binary.BigEndian.PutUint16(si[10:12], 255)
	binary.BigEndian.PutUint16(si[12:14], 255)
	si[14], si[15], si[16] = 16, 8, 0
	name := []byte("fake")
	binary.BigEndian.PutUint32(si[20:24], uint32(len(name)))
	_, _ = conn.Write(append(si, name...))

	// Message loop: consume client→server messages, answer FBURs with a frame.
	buf := make([]byte, 4096)
	for {
		n, err := conn.Read(buf)
		if n > 0 {
			s.mu.Lock()
			s.received = append(s.received, buf[:n]...)
			s.mu.Unlock()
			s.handleClientMessages(conn, buf[:n])
		}
		if err != nil {
			return
		}
	}
}

// handleClientMessages does a best-effort scan for FramebufferUpdateRequest
// (type 3, 10 bytes) and replies with a full Raw frame. Other messages are
// ignored (we already recorded the raw bytes). This is intentionally simple: in
// tests we drive whole messages, so we won't see split FBURs.
func (s *FakeRFBServer) handleClientMessages(conn net.Conn, data []byte) {
	i := 0
	for i < len(data) {
		switch data[i] {
		case 0: // SetPixelFormat (20)
			i += 20
		case 2: // SetEncodings (4 + 4N)
			if i+4 > len(data) {
				return
			}
			nEnc := int(binary.BigEndian.Uint16(data[i+2 : i+4]))
			i += 4 + 4*nEnc
		case 3: // FramebufferUpdateRequest (10) → send a frame
			i += 10
			s.sendFrame(conn)
		case 4: // KeyEvent (8)
			i += 8
		case 5: // PointerEvent (6/7)
			if i+2 <= len(data) && data[i+1]&0x80 != 0 {
				i += 7
			} else {
				i += 6
			}
		case 6: // ClientCutText (8 + abs(len))
			if i+8 > len(data) {
				return
			}
			ln := int32(binary.BigEndian.Uint32(data[i+4 : i+8]))
			if ln < 0 {
				ln = -ln
			}
			i += 8 + int(ln)
		default:
			return // unknown; stop scanning this chunk
		}
	}
}

// sendFrame writes a FramebufferUpdate with one Raw rectangle of the solid color.
func (s *FakeRFBServer) sendFrame(conn net.Conn) {
	hdr := make([]byte, 4)
	hdr[0] = 0                              // FramebufferUpdate
	binary.BigEndian.PutUint16(hdr[2:4], 1) // one rectangle

	rect := make([]byte, 12)
	binary.BigEndian.PutUint16(rect[0:2], 0) // x
	binary.BigEndian.PutUint16(rect[2:4], 0) // y
	binary.BigEndian.PutUint16(rect[4:6], uint16(s.w))
	binary.BigEndian.PutUint16(rect[6:8], uint16(s.h))
	binary.BigEndian.PutUint32(rect[8:12], 0) // Raw

	// Pixels: 32bpp big-endian, [unused, R, G, B].
	px := make([]byte, s.w*s.h*4)
	for p := 0; p < len(px); p += 4 {
		px[p+0] = 0
		px[p+1] = s.color[0]
		px[p+2] = s.color[1]
		px[p+3] = s.color[2]
	}
	_, _ = conn.Write(hdr)
	_, _ = conn.Write(rect)
	_, _ = conn.Write(px)
}
