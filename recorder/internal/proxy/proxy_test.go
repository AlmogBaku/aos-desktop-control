package proxy

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"go.uber.org/zap"

	"github.com/AlmogBaku/aos-desktop/recorder/internal/config"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/recording"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/rfbtest"
)

// proxyHarness wires a fake RFB server + recorder + proxy behind an httptest
// server, and returns a connected WS client plus the recorder and recordings dir.
type proxyHarness struct {
	ts     *httptest.Server
	rec    *recording.Recorder
	recDir string
	srv    *rfbtest.FakeRFBServer
}

func newProxyHarness(t *testing.T) *proxyHarness {
	t.Helper()
	srv := rfbtest.New(t, 64, 48, [3]byte{9, 9, 9})
	t.Cleanup(srv.Close)
	recDir := t.TempDir()
	cfg := config.Defaults()
	cfg.RecordingsDir = recDir
	cfg.WorkspaceAddr = srv.Addr()
	fs := recording.NewFrameSource(srv.Addr())
	t.Cleanup(fs.Close)
	rec := recording.NewRecorder(cfg, fs, nil)
	up := websocket.Upgrader{Subprotocols: []string{"binary"}, CheckOrigin: func(*http.Request) bool { return true }}

	mux := http.NewServeMux()
	mux.HandleFunc("/desktop/ws", func(w http.ResponseWriter, r *http.Request) {
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		_ = Relay(r.Context(), ws, srv.Addr(), rec, nil)
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)

	return &proxyHarness{ts: ts, rec: rec, recDir: recDir, srv: srv}
}

func (h *proxyHarness) dialWS(t *testing.T) *websocket.Conn {
	t.Helper()
	url := "ws" + strings.TrimPrefix(h.ts.URL, "http") + "/desktop/ws"
	dialer := websocket.Dialer{Subprotocols: []string{"binary"}}
	ws, _, err := dialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	return ws
}

// clientHandshake plays the client→server side of the RFB handshake.
func clientHandshake(t *testing.T, ws *websocket.Conn) {
	t.Helper()
	readN(t, ws, 12) // ProtocolVersion from server
	writeWS(t, ws, []byte("RFB 003.008\n"))
	hdr := readN(t, ws, 1)
	readN(t, ws, int(hdr[0]))
	writeWS(t, ws, []byte{1}) // choose None
	readN(t, ws, 4)           // SecurityResult
	writeWS(t, ws, []byte{1}) // ClientInit
	si := readN(t, ws, 24)
	nameLen := int(binary.BigEndian.Uint32(si[20:24]))
	if nameLen > 0 {
		readN(t, ws, nameLen)
	}
}

func TestProxyRelayAndTap(t *testing.T) {
	h := newProxyHarness(t)

	// Start recording BEFORE connecting, so the tap is armed when the framer
	// attaches from the handshake (mirrors reconnect-on-record).
	id, err := h.rec.Start("role-interviewer", "")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	ws := h.dialWS(t)
	defer ws.Close()
	clientHandshake(t, ws)

	// Send input the tap should record: type "hi", Tab, click.
	writeWS(t, ws, keyEvent(true, 'h'))
	writeWS(t, ws, keyEvent(true, 'i'))
	writeWS(t, ws, keyEvent(true, 0xff09)) // Tab → flush "hi"
	writeWS(t, ws, pointerEvent(0x01, 30, 40))

	// Exercise relay round-trip.
	writeWS(t, ws, framebufferUpdateRequest(64, 48))
	frame := readFramebufferUpdate(t, ws, 64, 48)
	if frame[1] != 9 { // R channel of solid (9,9,9)
		t.Fatalf("relayed frame pixel wrong: %v", frame[:4])
	}

	waitFor(t, 2*time.Second, func() bool {
		evs := readEventsIfExists(filepath.Join(h.recDir, id))
		return hasTypedLen(evs, 2) && hasClickWithFrame(evs)
	})

	h.rec.Stop(0, nil)
	events := readEventsIfExists(filepath.Join(h.recDir, id))
	if !hasTypedLen(events, 2) { // D9: "hi" is recorded as len 2, never as text
		t.Errorf("tap did not record the typed burst as a length: %+v", events)
	}
	for _, e := range events {
		if _, has := e["text"]; has {
			t.Errorf("typed text leaked through the tap: %+v", e)
		}
	}
	if !hasClickWithFrame(events) {
		t.Errorf("tap did not record click with keyframe")
	}
}

// TestProxyRecordAfterConnect is the live console's order: the WS attaches (handshake) while idle,
// then Record is pressed. The tap must still be in frame, and nothing from before Record is kept.
func TestProxyRecordAfterConnect(t *testing.T) {
	h := newProxyHarness(t)
	ws := h.dialWS(t)
	defer ws.Close()
	clientHandshake(t, ws)

	writeWS(t, ws, pointerEvent(0x01, 5, 5)) // idle click: must not be recorded
	writeWS(t, ws, pointerEvent(0x00, 5, 5))
	writeWS(t, ws, framebufferUpdateRequest(64, 48))
	readFramebufferUpdate(t, ws, 64, 48)

	id, err := h.rec.Start("role-interviewer", "")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	writeWS(t, ws, keyEvent(true, 'h'))
	writeWS(t, ws, keyEvent(true, 'i'))
	writeWS(t, ws, keyEvent(true, 0xff09))
	writeWS(t, ws, pointerEvent(0x01, 30, 40))

	waitFor(t, 2*time.Second, func() bool {
		evs := readEventsIfExists(filepath.Join(h.recDir, id))
		return hasTypedLen(evs, 2) && hasClickWithFrame(evs)
	})
	h.rec.Stop(0, nil)
	clicks := 0
	for _, e := range readEventsIfExists(filepath.Join(h.recDir, id)) {
		if e["type"] == "click" {
			clicks++
		}
	}
	if clicks != 1 {
		t.Errorf("want only the click after Record, got %d", clicks)
	}
}

func TestProxyIdleNoParse(t *testing.T) {
	h := newProxyHarness(t)
	ws := h.dialWS(t)
	defer ws.Close()
	clientHandshake(t, ws)

	writeWS(t, ws, keyEvent(true, 'x'))
	writeWS(t, ws, framebufferUpdateRequest(64, 48))
	frame := readFramebufferUpdate(t, ws, 64, 48)
	if frame[1] != 9 {
		t.Fatalf("relay broken while idle: %v", frame[:4])
	}
	entries, _ := os.ReadDir(h.recDir)
	if len(entries) != 0 {
		t.Fatalf("idle proxy created recordings: %v", entries)
	}
}

func TestProxyTapDesyncDoesNotBreakRelay(t *testing.T) {
	h := newProxyHarness(t)
	if _, err := h.rec.Start("role-interviewer", ""); err != nil {
		t.Fatalf("Start: %v", err)
	}

	ws := h.dialWS(t)
	defer ws.Close()
	clientHandshake(t, ws)

	// 0xff is not a valid client→server message type → framer desync.
	writeWS(t, ws, []byte{0xff, 0x00, 0x00, 0x00})
	writeWS(t, ws, keyEvent(true, 'z'))
	writeWS(t, ws, keyEvent(true, 'y'))

	done := make(chan error, 1)
	go func() { _, err := h.rec.Stop(0, nil); done <- err }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Stop after desync: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Stop hung after tap desync (drain/close deadlock?)")
	}
}

// TestRelayClosesOnContextCancel proves the ctx-aware shutdown path: when the
// request context is cancelled, relay() must tear the connection down.
func TestRelayClosesOnContextCancel(t *testing.T) {
	srv := rfbtest.New(t, 16, 16, [3]byte{1, 2, 3})
	t.Cleanup(srv.Close)
	p := &Proxy{recorder: recording.NewRecorder(config.Defaults(), nil, nil), log: zap.NewNop().Sugar()}
	upgrader := websocket.Upgrader{}

	ctx, cancel := context.WithCancel(context.Background())
	relayReturned := make(chan struct{})

	mux := http.NewServeMux()
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		backend, err := dialWorkspace(srv.Addr())
		if err != nil {
			t.Errorf("dial workspace: %v", err)
			return
		}
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade: %v", err)
			_ = backend.Close()
			return
		}
		p.relay(ctx, ws, backend)
		close(relayReturned)
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)

	url := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	dialer := websocket.Dialer{Subprotocols: []string{"binary"}}
	ws, _, err := dialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	defer ws.Close()

	cancel()

	select {
	case <-relayReturned:
	case <-time.After(2 * time.Second):
		t.Fatal("relay did not return within 2s after context cancel")
	}

	_ = ws.SetReadDeadline(time.Now().Add(2 * time.Second))
	readErr := false
	for range 100 {
		if _, _, err := ws.ReadMessage(); err != nil {
			readErr = true
			break
		}
	}
	if !readErr {
		t.Fatal("expected WS read to fail after relay shutdown")
	}
}

// --- WS helpers ------------------------------------------------------------

func writeWS(t *testing.T, ws *websocket.Conn, data []byte) {
	t.Helper()
	if err := ws.WriteMessage(websocket.BinaryMessage, data); err != nil {
		t.Fatalf("ws write: %v", err)
	}
}

type wsReader struct {
	ws  *websocket.Conn
	buf []byte
}

var readers = map[*websocket.Conn]*wsReader{}

func readN(t *testing.T, ws *websocket.Conn, n int) []byte {
	t.Helper()
	r := readers[ws]
	if r == nil {
		r = &wsReader{ws: ws}
		readers[ws] = r
	}
	ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	for len(r.buf) < n {
		_, data, err := ws.ReadMessage()
		if err != nil {
			t.Fatalf("ws read: %v", err)
		}
		r.buf = append(r.buf, data...)
	}
	out := r.buf[:n]
	r.buf = r.buf[n:]
	return out
}

func keyEvent(down bool, sym uint32) []byte {
	b := make([]byte, 8)
	b[0] = 4
	if down {
		b[1] = 1
	}
	binary.BigEndian.PutUint32(b[4:8], sym)
	return b
}

func pointerEvent(mask uint8, x, y uint16) []byte {
	b := make([]byte, 6)
	b[0] = 5
	b[1] = mask
	binary.BigEndian.PutUint16(b[2:4], x)
	binary.BigEndian.PutUint16(b[4:6], y)
	return b
}

func framebufferUpdateRequest(w, h int) []byte {
	b := make([]byte, 10)
	b[0] = 3
	binary.BigEndian.PutUint16(b[6:8], uint16(w))
	binary.BigEndian.PutUint16(b[8:10], uint16(h))
	return b
}

func readFramebufferUpdate(t *testing.T, ws *websocket.Conn, w, h int) []byte {
	t.Helper()
	hdr := readN(t, ws, 4)
	if hdr[0] != 0 {
		t.Fatalf("expected FramebufferUpdate, got type %d", hdr[0])
	}
	readN(t, ws, 12)
	return readN(t, ws, w*h*4)
}

func readEventsIfExists(dir string) []map[string]any {
	b, err := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		return nil
	}
	var out []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(string(b)), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) == nil {
			out = append(out, m)
		}
	}
	return out
}

func waitFor(t *testing.T, d time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func hasTextEvent(events []map[string]any, text string) bool {
	for _, e := range events {
		if e["type"] == "text" && e["text"] == text {
			return true
		}
	}
	return false
}

func hasClickWithFrame(events []map[string]any) bool {
	for _, e := range events {
		if e["type"] == "click" {
			if f, ok := e["frame"].(string); ok && f != "" {
				return true
			}
		}
	}
	return false
}

// dialWorkspace re-export for the test's TestRelayClosesOnContextCancel
func init() {
	// ensure dialWorkspace is accessible in tests via proxy package's dialWorkspace
	_ = net.Conn(nil)
}

func hasTypedLen(events []map[string]any, n int) bool {
	for _, e := range events {
		if e["type"] == "typed" {
			if l, _ := e["len"].(float64); int(l) == n {
				return true
			}
		}
	}
	return false
}
