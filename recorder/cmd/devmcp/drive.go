package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"time"

	"github.com/gorilla/websocket"
)

// drive is the dev round trip's RFB client: WS (with a ticket from ws_ticket) → RFB 3.8 handshake
// (security None) → key events that focus the fixture form, type into it and activate the Save
// button. The recorder's tap sees these bytes on the wire exactly as a human's noVNC session would
// produce them. No Origin header: the MCP App's sandbox sends none either.
func drive(wsURL string, keys []string, hold time.Duration) error {
	d := websocket.Dialer{Subprotocols: []string{"binary"}, HandshakeTimeout: 10 * time.Second}
	ws, hresp, err := d.Dial(wsURL, nil)
	if err != nil {
		code := 0
		if hresp != nil {
			code = hresp.StatusCode
		}
		return fmt.Errorf("ws dial (%d): %w", code, err)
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

type wsReader struct {
	ws  *websocket.Conn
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
