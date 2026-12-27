package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/gorilla/websocket"
)

// drive is the dev round trip's RFB client over the live tool: RFB 3.8 handshake (security None) →
// key events that focus the fixture form, type into it and activate the Save button. The recorder's
// tap sees these bytes exactly as a human's noVNC session would produce them.
func drive(call caller, handle string, keys []string, hold time.Duration) error {
	ws, err := open(call, handle)
	if err != nil {
		return err
	}
	defer ws.Close()
	rd := &wsReader{ws: ws}

	// RFB 3.8 handshake, security None.
	ver := make([]byte, 12)
	if _, err := io.ReadFull(rd, ver); err != nil {
		return fmt.Errorf("server version: %w", err)
	}
	if err := ws.WriteMessage(websocket.BinaryMessage, []byte("RFB 003.008\n")); err != nil {
		return err
	}
	n := make([]byte, 1)
	if _, err := io.ReadFull(rd, n); err != nil {
		return err
	}
	if n[0] == 0 {
		return fmt.Errorf("server refused: no security types")
	}
	types := make([]byte, int(n[0]))
	if _, err := io.ReadFull(rd, types); err != nil {
		return err
	}
	if !bytes.Contains(types, []byte{1}) {
		return fmt.Errorf("security None not offered: %v", types)
	}
	_ = ws.WriteMessage(websocket.BinaryMessage, []byte{1})
	res := make([]byte, 4)
	if _, err := io.ReadFull(rd, res); err != nil {
		return err
	}
	if binary.BigEndian.Uint32(res) != 0 {
		return fmt.Errorf("security result %d", binary.BigEndian.Uint32(res))
	}
	_ = ws.WriteMessage(websocket.BinaryMessage, []byte{1}) // ClientInit shared
	init := make([]byte, 24)
	if _, err := io.ReadFull(rd, init); err != nil {
		return fmt.Errorf("server init: %w", err)
	}
	nameLen := binary.BigEndian.Uint32(init[20:24])
	if nameLen > 0 {
		if _, err := io.ReadFull(rd, make([]byte, nameLen)); err != nil {
			return err
		}
	}
	w, h := binary.BigEndian.Uint16(init[0:2]), binary.BigEndian.Uint16(init[2:4])
	fmt.Printf("drive: connected, framebuffer %dx%d\n", w, h)

	// Drain server→client bytes in the background so the socket never stalls.
	go func() {
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
		}
	}()

	send := func(b []byte) { _ = ws.WriteMessage(websocket.BinaryMessage, b) }
	key := func(sym uint32, down bool) {
		b := make([]byte, 8)
		b[0] = 4
		if down {
			b[1] = 1
		}
		binary.BigEndian.PutUint32(b[4:], sym)
		send(b)
	}
	press := func(sym uint32) {
		key(sym, true)
		time.Sleep(30 * time.Millisecond)
		key(sym, false)
		time.Sleep(80 * time.Millisecond)
	}
	pointer := func(mask byte, x, y uint16) {
		b := make([]byte, 6)
		b[0], b[1] = 5, mask
		binary.BigEndian.PutUint16(b[2:], x)
		binary.BigEndian.PutUint16(b[4:], y)
		send(b)
	}
	if hold > 0 { // lease-only: keep the desktop session up so the browser starts and the shim connects
		time.Sleep(hold)
		return nil
	}
	// click in the page body first so the page has focus
	pointer(0, w/2, h/2)
	time.Sleep(50 * time.Millisecond)
	pointer(1, w/2, h/2)
	time.Sleep(50 * time.Millisecond)
	pointer(0, w/2, h/2)
	time.Sleep(400 * time.Millisecond)
	for _, k := range keys {
		switch k {
		case "Tab":
			press(0xff09)
		case "Return":
			press(0xff0d)
		case "Escape":
			press(0xff1b)
		default:
			for _, r := range k { // ASCII keysyms equal their code points
				press(uint32(r))
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
	time.Sleep(2 * time.Second) // let the XHR complete and the burst flush
	return nil
}

type caller func(tool string, args map[string]any) json.RawMessage

// stream speaks the live tool as the console does.
type stream struct {
	call         caller
	handle, conn string
	got, n       uint64
	in           [][]byte
}

func open(call caller, handle string) (*stream, error) {
	s := &stream{call: call, handle: handle}
	var out struct{ Conn string }
	if err := json.Unmarshal(call("live", map[string]any{"handle": handle}), &out); err != nil || out.Conn == "" {
		return nil, fmt.Errorf("live: no stream: %v", err)
	}
	s.conn = out.Conn
	return s, nil
}

func (s *stream) WriteMessage(_ int, b []byte) error {
	s.n++
	s.call("live", map[string]any{"handle": s.handle, "conn": s.conn, "n": s.n, "send": []string{"b" + base64.StdEncoding.EncodeToString(b)}})
	return nil
}

func (s *stream) ReadMessage() (int, []byte, error) {
	for len(s.in) == 0 {
		var out struct {
			Seq      uint64
			Messages []string
			Closed   int
		}
		if err := json.Unmarshal(s.call("live", map[string]any{"handle": s.handle, "conn": s.conn, "got": s.got}), &out); err != nil {
			return 0, nil, err
		}
		s.got = out.Seq
		for _, m := range out.Messages {
			b, err := base64.StdEncoding.DecodeString(m[1:])
			if err != nil {
				return 0, nil, err
			}
			s.in = append(s.in, b)
		}
		if out.Closed != 0 && len(s.in) == 0 {
			return 0, nil, fmt.Errorf("closed (%d)", out.Closed)
		}
	}
	b := s.in[0]
	s.in = s.in[1:]
	return websocket.BinaryMessage, b, nil
}

func (s *stream) Close() {
	s.call("live", map[string]any{"handle": s.handle, "conn": s.conn, "close": true})
}

type wsReader struct {
	ws  *stream
	buf []byte
}

func (r *wsReader) Read(p []byte) (int, error) {
	for len(r.buf) == 0 {
		_, data, err := r.ws.ReadMessage()
		if err != nil {
			return 0, err
		}
		r.buf = data
	}
	n := copy(p, r.buf)
	r.buf = r.buf[n:]
	return n, nil
}
