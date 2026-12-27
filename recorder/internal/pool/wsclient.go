// Package pool drives the workspace containers over their workspace.sock (API.md §4) and
// hands out leases keyed by (ref, inv_tid) (D7). Nothing outside this package knows the
// socket paths or the grammar — it is the Docker driver of D15.
package pool

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"
)

// Record is a nonce-stripped layer record forwarded by the supervisor while a recording is open.
type Record struct {
	Layer string
	Body  map[string]any
}

// wsClient is one connection to a workspace's supervisor. Replies to commands are matched in
// order (the supervisor answers every command exactly once); records arrive interleaved and
// are pushed to Records.
type wsClient struct {
	conn    net.Conn
	mu      sync.Mutex // serializes command/reply pairs
	replies chan map[string]any
	Records chan Record
	closed  chan struct{}
}

const cmdTimeout = 30 * time.Second

func dialWorkspace(sockPath string) (*wsClient, error) {
	c, err := net.DialTimeout("unix", sockPath, 3*time.Second)
	if err != nil {
		return nil, err
	}
	w := &wsClient{conn: c, replies: make(chan map[string]any, 4), Records: make(chan Record, 1024), closed: make(chan struct{})}
	go w.readLoop()
	return w, nil
}

func (w *wsClient) readLoop() {
	defer close(w.closed)
	defer close(w.Records)
	sc := bufio.NewScanner(w.conn)
	sc.Buffer(make([]byte, 0, 4096), 17*1024)
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			continue
		}
		if layer, ok := m["layer"].(string); ok {
			select {
			case w.Records <- Record{Layer: layer, Body: m}:
			default: // intake lagging: drop (fail closed, never block the control plane)
			}
			continue
		}
		select {
		case w.replies <- m:
		default:
		}
	}
}

func (w *wsClient) call(cmd map[string]any) (map[string]any, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	b, _ := json.Marshal(cmd)
	_ = w.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if _, err := w.conn.Write(append(b, '\n')); err != nil {
		w.Close() // a half-sent command would desync reply matching; the workspace is now untrusted
		return nil, err
	}
	select {
	case r := <-w.replies:
		return r, nil
	case <-time.After(cmdTimeout):
		w.Close() // a late reply must never be read as the answer to the next command
		return nil, errors.New("workspace timeout")
	case <-w.closed:
		return nil, errors.New("workspace closed")
	}
}

func (w *wsClient) Close() { _ = w.conn.Close() }

func okReply(r map[string]any, err error) error {
	if err != nil {
		return err
	}
	if r["ok"] != true {
		return fmt.Errorf("workspace refused: state=%v", r["state"])
	}
	return nil
}
