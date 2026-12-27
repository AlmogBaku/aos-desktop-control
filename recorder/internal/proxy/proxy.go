// Package proxy bridges a browser noVNC WebSocket to the workspace's RFB socket
// and passively taps the client→server leg to feed the recorder.
package proxy

import (
	"context"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"go.uber.org/zap"

	"github.com/AlmogBaku/aos-desktop/recorder/internal/rfb"
)

// wsBufferSize is the read/write buffer size for both the WebSocket upgrader and
// the TCP→WS copy buffer. 64 KiB comfortably holds a full RFB framebuffer row.
const wsBufferSize = 64 << 10

// dialTimeout bounds the dial to the workspace RFB socket (TCP fallback).
const dialTimeout = 10 * time.Second

// Recorder is the subset of the recording.Recorder the proxy tap depends on.
type Recorder interface {
	IsActive() bool
	Feed(events []rfb.Event)
}

// Proxy bridges a browser noVNC WebSocket to the workspace's RFB socket,
// and passively taps the client→server leg to feed the recorder.
//
// Design invariants:
//   - The relay NEVER consults the framer: raw bytes are forwarded immediately.
//     Parsing happens on a copy, off the hot path, so a framing bug corrupts
//     the recording, never the live session.
//   - The framer follows the client→server leg from the handshake on, recording or
//     not: the console attaches before Record, and a framer started mid-stream
//     cannot find message boundaries. Idle = no events: nothing reaches the
//     recorder unless a recording is active.
type Proxy struct {
	workspaceAddr string
	recorder      Recorder
	log           *zap.SugaredLogger
	upgrader      websocket.Upgrader
}

// NewProxy builds the proxy. The upgrader accepts any origin; CheckOrigin and
// connection-object auth are added in the next slice (TODO(D7)).
// A nil logger becomes a no-op.
func NewProxy(workspaceAddr string, recorder Recorder, logger *zap.SugaredLogger) *Proxy {
	if logger == nil {
		logger = zap.NewNop().Sugar()
	}
	return &Proxy{
		workspaceAddr: workspaceAddr,
		recorder:      recorder,
		log:           logger,
		upgrader: websocket.Upgrader{
			Subprotocols:    []string{"binary"}, // noVNC requests "binary"
			CheckOrigin:     func(*http.Request) bool { return true },
			ReadBufferSize:  wsBufferSize,
			WriteBufferSize: wsBufferSize,
		},
	}
}

// dialWorkspace dials the workspace RFB socket. When the address starts with "/"
// it is treated as a Unix socket path (per API.md §4: /run/aos/rfb.sock),
// otherwise it is a TCP host:port.
func dialWorkspace(addr string) (net.Conn, error) {
	if strings.HasPrefix(addr, "/") {
		return net.Dial("unix", addr)
	}
	return net.DialTimeout("tcp", addr, dialTimeout)
}

// ServeWS handles GET /desktop/ws. It upgrades to WS, dials the workspace RFB
// socket, and relays bidirectionally while tapping client→server.
// The request context is propagated into the relay so a server shutdown
// promptly tears the long-lived connection down.
//
// Relay bridges an upgraded WebSocket to the lease's RFB socket for one connection object;
// the tap feeds rec while it reports active. Auth, origin and ticket checks happen in the
// server before this is called (API.md §1).
func Relay(ctx context.Context, ws *websocket.Conn, rfbSock string, rec Recorder, logger *zap.SugaredLogger) error {
	backend, err := dialWorkspace(rfbSock)
	if err != nil {
		return err
	}
	p := &Proxy{recorder: rec, log: logger}
	if logger == nil {
		p.log = zap.NewNop().Sugar()
	}
	p.relay(ctx, ws, backend)
	return nil
}

// Upgrader is the shared WebSocket upgrader (subprotocol binary; origin checked by the server).
func Upgrader(checkOrigin func(*http.Request) bool) websocket.Upgrader {
	return websocket.Upgrader{Subprotocols: []string{"binary"}, CheckOrigin: checkOrigin, ReadBufferSize: wsBufferSize, WriteBufferSize: wsBufferSize}
}

// relay copies bytes in both directions until either side closes or ctx is
// cancelled. The client→server direction is tapped: a copy of each chunk feeds
// a per-connection framer whose events are pushed to the recorder (only while
// recording).
func (p *Proxy) relay(ctx context.Context, ws *websocket.Conn, backend net.Conn) {
	var once sync.Once
	done := make(chan struct{})
	closeBoth := func() {
		once.Do(func() {
			_ = backend.Close()
			_ = ws.Close()
			close(done)
		})
	}

	// server → client (backend → WS): pure byte pump, never tapped.
	go func() {
		defer closeBoth()
		buf := make([]byte, wsBufferSize)
		for {
			n, err := backend.Read(buf)
			if n > 0 {
				if werr := ws.WriteMessage(websocket.BinaryMessage, buf[:n]); werr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()

	// client → server (WS → backend): forward raw immediately, then feed a copy
	// to the framer off the hot path.
	tap := newTap(p.recorder, p.log)
	defer tap.close()

	go func() {
		defer closeBoth()
		for {
			mt, data, err := ws.ReadMessage()
			if err != nil {
				return
			}
			if mt != websocket.BinaryMessage && mt != websocket.TextMessage {
				continue
			}
			// Forward raw FIRST (relay is non-blocking and authoritative).
			if _, werr := backend.Write(data); werr != nil {
				return
			}
			// Feed a copy to the tap (best-effort; dropped if the parser lags).
			tap.feed(data)
		}
	}()

	select {
	case <-done:
	case <-ctx.Done():
		_ = backend.SetReadDeadline(time.Now())
		_ = ws.SetReadDeadline(time.Now())
		closeBoth()
		<-done
	}
}

// tap runs the per-connection framer on its own goroutine, fed via a buffered
// channel. It frames every chunk and hands events on only while a recording is active.
type tap struct {
	recorder Recorder
	log      *zap.SugaredLogger
	ch       chan []byte
	wg       sync.WaitGroup
}

func newTap(recorder Recorder, logger *zap.SugaredLogger) *tap {
	t := &tap{
		recorder: recorder,
		log:      logger,
		ch:       make(chan []byte, 256),
	}
	t.wg.Add(1)
	go t.run()
	return t
}

// feed hands a COPY of the chunk to the parser goroutine. Non-blocking: if the
// buffer is full, the chunk is dropped — the recording may lose fidelity but the
// live session is never stalled.
func (t *tap) feed(data []byte) {
	cp := make([]byte, len(data))
	copy(cp, data)
	select {
	case t.ch <- cp:
	default:
		// parser is behind; drop to protect the relay
	}
}

func (t *tap) run() {
	defer t.wg.Done()
	framer := rfb.NewFramer()
	for chunk := range t.ch {
		events, err := framer.Feed(chunk)
		if len(events) > 0 && t.recorder.IsActive() {
			t.recorder.Feed(events)
		}
		if err != nil {
			t.log.Warnw("tap framer desync, stopping parse", "error", err)
			t.drain()
			return
		}
	}
}

// drain discards remaining queued chunks without parsing them (used after a
// desync so feed() never blocks on a full channel).
func (t *tap) drain() {
	for chunk := range t.ch {
		_ = chunk
	}
}

func (t *tap) close() {
	close(t.ch)
	t.wg.Wait()
}
