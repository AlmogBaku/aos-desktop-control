// Package rfb implements a passive, streaming framer for the client→server leg
// of the RFB (VNC) protocol, plus a keystroke→text reconstructor. It is a pure
// library: no network, no HTTP, no goroutines. Feed it arbitrary byte chunks
// (which never align to RFB message boundaries) and it emits one decoded
// message at a time.
//
// The framer is a TAP: it observes the stream while the proxy relays raw bytes
// independently. A framing bug therefore corrupts the *recording*, never the
// live session. See ../../../docs/rfb-protocol-reference.md for the wire format
// and the three traps this code defends against:
//
//  1. signed ClientCutText length (Extended Clipboard) — read int32, frame on abs
//  2. 7-byte PointerEvent (ExtendedMouseButtons) — detected via the 0x80 marker bit
//  3. SecurityResult absent for security-type None under RFB 3.3/3.7
//
// All protocol integers are big-endian.
package rfb

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// phase is the handshake state machine. The client→server and server→client
// legs interleave during the handshake, so a framer watching ONE direction must
// still know which bytes to expect next on its own leg.
type phase int

const (
	phaseProtocolVersion phase = iota // we read the 12-byte version the client echoes
	phaseSecurityType                 // 3.7/3.8: client sends 1 chosen type byte
	phaseClientInit                   // client sends 1 shared-flag byte
	phaseMessages                     // steady state: typed client→server messages
)

// Client→server message types we care to frame.
const (
	msgSetPixelFormat           = 0
	msgSetEncodings             = 2
	msgFramebufferUpdateRequest = 3
	msgKeyEvent                 = 4
	msgPointerEvent             = 5
	msgClientCutText            = 6
	// Extensions noVNC sends to a TigerVNC server (RFB community spec).
	msgEnableContinuousUpdates = 150
	msgClientFence             = 248
	msgXvp                     = 250
	msgSetDesktopSize          = 251
	msgQEMU                    = 255 // subtype 0 = extended key event, used for EVERY key once advertised
)

const qemuExtendedKeyEvent = 0

// pseudoEncExtendedMouseButtons is the SetEncodings ID that lets the client use
// the 7-byte PointerEvent. We don't strictly need it (the 0x80 marker bit on
// each PointerEvent is self-describing) but we surface it for completeness.
const pseudoEncExtendedMouseButtons = -316

// Event is one decoded client→server message worth recording. Frame-only
// messages (SetPixelFormat/SetEncodings/FramebufferUpdateRequest) are consumed
// for framing but never emitted.
type Event struct {
	Type string // "key" | "pointer" | "cuttext"
	Down bool   // KeyEvent: down-flag
	Sym  uint32 // KeyEvent: X11 keysym
	Mask uint8  // PointerEvent: button-mask (low 7 bits)
	X, Y uint16 // PointerEvent: position
	Text string // ClientCutText: payload (Latin-1 decoded to UTF-8)
}

// ErrDesync is returned when the framer sees an unknown message type. Per the
// spec there is no safe way to resync mid-stream, so the caller should stop
// parsing (the relay is unaffected — it never consults the framer).
var ErrDesync = errors.New("rfb: unknown message type; cannot resync")

// Framer is a stateful, streaming parser for one client→server byte stream.
// The zero value is NOT ready; use NewFramer.
type Framer struct {
	buf   []byte // accumulated, not-yet-consumed bytes
	phase phase

	// extendedClipboard / extendedMouse are negotiated via SetEncodings. We
	// track extendedMouse for diagnostics; framing uses the per-message marker.
	extendedMouse bool
}

// NewFramer returns a framer positioned at the start of the client→server
// stream. The first thing a client sends is its 12-byte ProtocolVersion reply,
// so we begin there. (The server→client handshake — version offer, security
// list, SecurityResult, ServerInit — flows on the other leg and is not seen by
// this framer; we only need our own leg's expectations.)
func NewFramer() *Framer {
	return &Framer{phase: phaseProtocolVersion}
}

// Feed appends a chunk and drains every complete message, returning them in
// order. A partial trailing message is retained for the next Feed. On an
// unknown message type it returns the events decoded so far plus ErrDesync.
func (f *Framer) Feed(chunk []byte) ([]Event, error) {
	f.buf = append(f.buf, chunk...)
	var out []Event
	for {
		ev, ok, err := f.step()
		if err != nil {
			return out, err
		}
		if !ok {
			return out, nil // need more bytes
		}
		if ev != nil {
			out = append(out, *ev)
		}
	}
}

// step tries to consume exactly one protocol unit from the front of buf.
// Returns (event-or-nil, consumed?, err). consumed=false means "need more
// bytes; try again after the next Feed".
func (f *Framer) step() (*Event, bool, error) {
	switch f.phase {
	case phaseProtocolVersion:
		if len(f.buf) < 12 {
			return nil, false, nil
		}
		f.consume(12)
		f.phase = phaseSecurityType
		return nil, true, nil

	case phaseSecurityType:
		// RFB 3.7/3.8: client replies with one U8 chosen security type. Our
		// TigerVNC↔noVNC stack negotiates 3.8, so this byte is always present
		// on the client leg. (Under 3.3 the client sends nothing here, but 3.3
		// is unreachable in our stack — noVNC caps at 3.8.)
		if len(f.buf) < 1 {
			return nil, false, nil
		}
		f.consume(1)
		f.phase = phaseClientInit
		return nil, true, nil

	case phaseClientInit:
		if len(f.buf) < 1 {
			return nil, false, nil
		}
		f.consume(1) // shared-flag
		f.phase = phaseMessages
		return nil, true, nil

	case phaseMessages:
		return f.stepMessage()
	}
	return nil, false, fmt.Errorf("rfb: impossible phase %d", f.phase)
}

// stepMessage frames one steady-state client→server message.
func (f *Framer) stepMessage() (*Event, bool, error) {
	if len(f.buf) < 1 {
		return nil, false, nil
	}
	switch f.buf[0] {
	case msgSetPixelFormat:
		return f.frameOnly(20)

	case msgFramebufferUpdateRequest:
		return f.frameOnly(10)

	case msgKeyEvent:
		if len(f.buf) < 8 {
			return nil, false, nil
		}
		down := f.buf[1] != 0
		sym := binary.BigEndian.Uint32(f.buf[4:8])
		f.consume(8)
		return &Event{Type: "key", Down: down, Sym: sym}, true, nil

	case msgPointerEvent:
		if len(f.buf) < 2 {
			return nil, false, nil // need the button-mask to know 6 vs 7
		}
		mask := f.buf[1]
		size := 6
		if mask&0x80 != 0 { // marker bit → 7-byte extended PointerEvent
			size = 7
		}
		if len(f.buf) < size {
			return nil, false, nil
		}
		x := binary.BigEndian.Uint16(f.buf[2:4])
		y := binary.BigEndian.Uint16(f.buf[4:6])
		f.consume(size)
		return &Event{Type: "pointer", Mask: mask & 0x7f, X: x, Y: y}, true, nil

	case msgSetEncodings:
		// 4 + 4*N. Read N (U16 @2) before declaring complete.
		if len(f.buf) < 4 {
			return nil, false, nil
		}
		n := int(binary.BigEndian.Uint16(f.buf[2:4]))
		total := 4 + 4*n
		if len(f.buf) < total {
			return nil, false, nil
		}
		for i := range n {
			enc := int32(binary.BigEndian.Uint32(f.buf[4+4*i : 8+4*i]))
			if enc == pseudoEncExtendedMouseButtons {
				f.extendedMouse = true
			}
		}
		f.consume(total)
		return nil, true, nil

	case msgEnableContinuousUpdates:
		return f.frameOnly(10)

	case msgXvp:
		return f.frameOnly(4)

	case msgClientFence:
		// 9 + payload length (U8 @8, ≤ 64).
		if len(f.buf) < 9 {
			return nil, false, nil
		}
		return f.frameOnly(9 + int(f.buf[8]))

	case msgSetDesktopSize:
		// 8 + 16 per screen (U8 @6).
		if len(f.buf) < 8 {
			return nil, false, nil
		}
		return f.frameOnly(8 + 16*int(f.buf[6]))

	case msgQEMU:
		if len(f.buf) < 2 {
			return nil, false, nil
		}
		if f.buf[1] != qemuExtendedKeyEvent {
			return nil, false, ErrDesync // other subtypes (audio) have no fixed size
		}
		if len(f.buf) < 12 {
			return nil, false, nil
		}
		down := binary.BigEndian.Uint16(f.buf[2:4]) != 0
		sym := binary.BigEndian.Uint32(f.buf[4:8])
		f.consume(12)
		return &Event{Type: "key", Down: down, Sym: sym}, true, nil

	case msgClientCutText:
		// 8 + abs(int32 length @4). Extended Clipboard makes length signed; a
		// negative value flags the extended format with abs(length) bytes
		// following. Read as int32 and frame on abs — never as raw U32, or a
		// high-bit length triggers a ~4 GB phantom read.
		if len(f.buf) < 8 {
			return nil, false, nil
		}
		raw := int32(binary.BigEndian.Uint32(f.buf[4:8]))
		n := int(raw)
		if n < 0 {
			n = -n
		}
		total := 8 + n
		if len(f.buf) < total {
			return nil, false, nil
		}
		var text string
		if raw >= 0 {
			// Standard clipboard: Latin-1 text. Extended-format payloads
			// (raw < 0) are an opaque zlib blob — frame but don't decode.
			text = latin1(f.buf[8:total])
		}
		f.consume(total)
		return &Event{Type: "cuttext", Text: text}, true, nil

	default:
		return nil, false, ErrDesync
	}
}

// frameOnly consumes a fixed-size message we don't emit (returns nil event).
func (f *Framer) frameOnly(size int) (*Event, bool, error) {
	if len(f.buf) < size {
		return nil, false, nil
	}
	f.consume(size)
	return nil, true, nil
}

// consume drops n bytes from the front of buf.
func (f *Framer) consume(n int) {
	f.buf = f.buf[n:]
}

// latin1 decodes ISO-8859-1 bytes (RFB ClientCutText charset) to a UTF-8 string.
// Every byte 0x00–0xFF maps 1:1 to the same Unicode code point.
func latin1(b []byte) string {
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}
