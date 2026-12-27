package rfb

import (
	"encoding/binary"
	"errors"
	"reflect"
	"testing"
)

// handshake builds the 12+1+1 client→server handshake bytes the framer expects
// before the message phase: ProtocolVersion reply, chosen security type, ClientInit.
func handshake() []byte {
	b := []byte("RFB 003.008\n") // 12
	b = append(b, 1)             // security type None
	b = append(b, 1)             // shared-flag
	return b
}

// helpers to build client→server messages.
func keyEvent(down bool, sym uint32) []byte {
	b := make([]byte, 8)
	b[0] = msgKeyEvent
	if down {
		b[1] = 1
	}
	binary.BigEndian.PutUint32(b[4:8], sym)
	return b
}

func pointerEvent(mask uint8, x, y uint16) []byte {
	b := make([]byte, 6)
	b[0] = msgPointerEvent
	b[1] = mask
	binary.BigEndian.PutUint16(b[2:4], x)
	binary.BigEndian.PutUint16(b[4:6], y)
	return b
}

func extPointerEvent(low uint8, x, y uint16, high uint8) []byte {
	b := make([]byte, 7)
	b[0] = msgPointerEvent
	b[1] = low | 0x80 // marker bit → 7-byte form
	binary.BigEndian.PutUint16(b[2:4], x)
	binary.BigEndian.PutUint16(b[4:6], y)
	b[6] = high
	return b
}

func cutText(length int32, payload []byte) []byte {
	b := make([]byte, 8)
	b[0] = msgClientCutText
	binary.BigEndian.PutUint32(b[4:8], uint32(length))
	return append(b, payload...)
}

func setEncodings(encs ...int32) []byte {
	b := make([]byte, 4)
	b[0] = msgSetEncodings
	binary.BigEndian.PutUint16(b[2:4], uint16(len(encs)))
	for _, e := range encs {
		x := make([]byte, 4)
		binary.BigEndian.PutUint32(x, uint32(e))
		b = append(b, x...)
	}
	return b
}

// feedAll feeds the whole buffer in one shot and asserts no error.
func feedAll(t *testing.T, f *Framer, b []byte) []Event {
	t.Helper()
	evs, err := f.Feed(b)
	if err != nil {
		t.Fatalf("Feed error: %v", err)
	}
	return evs
}

func TestHandshakeThenMessagePhase(t *testing.T) {
	f := NewFramer()
	// Handshake produces no events but advances to the message phase.
	if evs := feedAll(t, f, handshake()); len(evs) != 0 {
		t.Fatalf("handshake emitted %d events, want 0", len(evs))
	}
	if f.phase != phaseMessages {
		t.Fatalf("phase = %d, want phaseMessages(%d)", f.phase, phaseMessages)
	}
	// A KeyEvent in the message phase decodes.
	evs := feedAll(t, f, keyEvent(true, 0x0061))
	want := []Event{{Type: "key", Down: true, Sym: 0x61}}
	if !reflect.DeepEqual(evs, want) {
		t.Fatalf("got %+v, want %+v", evs, want)
	}
}

func TestNegativeLengthClientCutText(t *testing.T) {
	// Extended Clipboard: length is signed-negative; abs(length) bytes follow,
	// and the payload is an opaque blob (not decoded to Text).
	f := NewFramer()
	feedAll(t, f, handshake())
	blob := []byte{0xde, 0xad, 0xbe, 0xef}
	msg := cutText(-4, blob)
	evs := feedAll(t, f, msg)
	want := []Event{{Type: "cuttext", Text: ""}} // framed, opaque
	if !reflect.DeepEqual(evs, want) {
		t.Fatalf("got %+v, want %+v", evs, want)
	}
	// Crucially: a following KeyEvent must still decode (no 4 GB desync).
	evs = feedAll(t, f, keyEvent(true, 0x41))
	if len(evs) != 1 || evs[0].Type != "key" || evs[0].Sym != 0x41 {
		t.Fatalf("post-cuttext key desynced: %+v", evs)
	}
}

func TestPositiveClientCutTextDecodesLatin1(t *testing.T) {
	f := NewFramer()
	feedAll(t, f, handshake())
	payload := []byte("paste\xe9") // é in Latin-1
	evs := feedAll(t, f, cutText(int32(len(payload)), payload))
	if len(evs) != 1 || evs[0].Type != "cuttext" || evs[0].Text != "pasteé" {
		t.Fatalf("got %+v, want cuttext 'pasteé'", evs)
	}
}

func TestSevenBytePointerEvent(t *testing.T) {
	f := NewFramer()
	feedAll(t, f, handshake())
	// 7-byte extended pointer (marker bit set), low button-1 pressed.
	evs := feedAll(t, f, extPointerEvent(0x01, 100, 200, 0x00))
	want := []Event{{Type: "pointer", Mask: 0x01, X: 100, Y: 200}}
	if !reflect.DeepEqual(evs, want) {
		t.Fatalf("got %+v, want %+v", evs, want)
	}
	// A following 6-byte pointer must still frame correctly.
	evs = feedAll(t, f, pointerEvent(0x00, 5, 6))
	want = []Event{{Type: "pointer", Mask: 0x00, X: 5, Y: 6}}
	if !reflect.DeepEqual(evs, want) {
		t.Fatalf("6-byte after 7-byte desynced: got %+v", evs)
	}
}

func TestSetEncodingsSplitAcrossChunks(t *testing.T) {
	f := NewFramer()
	feedAll(t, f, handshake())
	msg := setEncodings(0, 1, pseudoEncExtendedMouseButtons, 0xc0a1e5ce-(1<<32))
	// Feed it one byte at a time; only complete messages may be consumed.
	var all []Event
	for i := range msg {
		evs, err := f.Feed(msg[i : i+1])
		if err != nil {
			t.Fatalf("Feed err at byte %d: %v", i, err)
		}
		all = append(all, evs...)
	}
	if len(all) != 0 {
		t.Fatalf("SetEncodings should emit no events, got %+v", all)
	}
	if !f.extendedMouse {
		t.Fatalf("extendedMouse not detected from SetEncodings")
	}
	// And the framer is still synced: a KeyEvent decodes.
	evs := feedAll(t, f, keyEvent(true, 0x62))
	if len(evs) != 1 || evs[0].Sym != 0x62 {
		t.Fatalf("post-SetEncodings key desynced: %+v", evs)
	}
}

func TestMultipleMessagesPerChunk(t *testing.T) {
	f := NewFramer()
	feedAll(t, f, handshake())
	var chunk []byte
	chunk = append(chunk, keyEvent(true, 0x68)...)       // 'h'
	chunk = append(chunk, keyEvent(true, 0x69)...)       // 'i'
	chunk = append(chunk, pointerEvent(0x01, 10, 20)...) // click
	chunk = append(chunk, cutText(3, []byte("abc"))...)  // clipboard
	evs := feedAll(t, f, chunk)
	if len(evs) != 4 {
		t.Fatalf("got %d events, want 4: %+v", len(evs), evs)
	}
	if evs[0].Sym != 0x68 || evs[1].Sym != 0x69 ||
		evs[2].Type != "pointer" || evs[3].Text != "abc" {
		t.Fatalf("unexpected events: %+v", evs)
	}
}

func TestSplitMidMessage(t *testing.T) {
	f := NewFramer()
	feedAll(t, f, handshake())
	ke := keyEvent(true, 0xff0d) // Return
	// Split mid-message: 3 bytes then the rest.
	if evs := feedAll(t, f, ke[:3]); len(evs) != 0 {
		t.Fatalf("partial key emitted %d events, want 0", len(evs))
	}
	evs := feedAll(t, f, ke[3:])
	if len(evs) != 1 || evs[0].Sym != 0xff0d {
		t.Fatalf("reassembled key wrong: %+v", evs)
	}
}

func TestFrameOnlyMessages(t *testing.T) {
	f := NewFramer()
	feedAll(t, f, handshake())
	// SetPixelFormat (20) and FramebufferUpdateRequest (10) emit nothing but stay synced.
	spf := make([]byte, 20)
	spf[0] = msgSetPixelFormat
	fbur := make([]byte, 10)
	fbur[0] = msgFramebufferUpdateRequest
	combined := append(append([]byte{}, spf...), fbur...)
	if evs := feedAll(t, f, combined); len(evs) != 0 {
		t.Fatalf("frame-only msgs emitted %d events", len(evs))
	}
	evs := feedAll(t, f, keyEvent(true, 0x7a))
	if len(evs) != 1 || evs[0].Sym != 0x7a {
		t.Fatalf("desync after frame-only msgs: %+v", evs)
	}
}

func TestUnknownTypeDesyncs(t *testing.T) {
	f := NewFramer()
	feedAll(t, f, handshake())
	_, err := f.Feed([]byte{0xfe}) // not a valid client→server type
	if !errors.Is(err, ErrDesync) {
		t.Fatalf("got err %v, want ErrDesync", err)
	}
}

// qemuKeyEvent is noVNC's key message once the server advertises QEMUExtendedKeyEvent
// (TigerVNC does): type 255, subtype 0, U16 down, U32 keysym, U32 keycode.
func qemuKeyEvent(down bool, sym, code uint32) []byte {
	b := make([]byte, 12)
	b[0], b[1] = msgQEMU, qemuExtendedKeyEvent
	if down {
		b[3] = 1
	}
	binary.BigEndian.PutUint32(b[4:8], sym)
	binary.BigEndian.PutUint32(b[8:12], code)
	return b
}

// TestNoVNCExtensionMessages: the messages noVNC sends to a TigerVNC server beyond the core six
// are framed (fence, continuous updates, desktop size, xvp) or decoded (QEMU key events).
func TestNoVNCExtensionMessages(t *testing.T) {
	s := handshake()
	fence := []byte{msgClientFence, 0, 0, 0, 0x80, 0, 0, 0, 3, 'a', 'b', 'c'}
	ecu := []byte{msgEnableContinuousUpdates, 1, 0, 0, 0, 0, 5, 0x56, 3, 0}
	sds := make([]byte, 8+16)
	sds[0], sds[6] = msgSetDesktopSize, 1
	xvp := []byte{msgXvp, 0, 1, 2}
	for _, m := range [][]byte{fence, ecu, sds, xvp, qemuKeyEvent(true, 'a', 30), qemuKeyEvent(false, 'a', 30), pointerEvent(1, 7, 8)} {
		s = append(s, m...)
	}
	f := NewFramer()
	var got []Event
	for i := range s { // one byte at a time: no message may assume alignment
		evs, err := f.Feed(s[i : i+1])
		if err != nil {
			t.Fatalf("byte %d: %v", i, err)
		}
		got = append(got, evs...)
	}
	want := []Event{{Type: "key", Down: true, Sym: 'a'}, {Type: "key", Sym: 'a'}, {Type: "pointer", Mask: 1, X: 7, Y: 8}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

func TestQEMUUnknownSubtypeDesyncs(t *testing.T) {
	f := NewFramer()
	if _, err := f.Feed(append(handshake(), msgQEMU, 1, 0, 0)); !errors.Is(err, ErrDesync) {
		t.Fatalf("want ErrDesync, got %v", err)
	}
}
