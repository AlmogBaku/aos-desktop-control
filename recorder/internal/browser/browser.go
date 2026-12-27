// Package browser is the recorder's side of an agent's browser (API.md §10): the control gate, the
// client of the browser container's socket, and the relay of the live view. Either the agent or one
// person holds control. While a person does, every agent action is refused, reads included, and only
// that person's input reaches the browser. Input is never logged.
package browser

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// ErrHuman is the one answer an agent gets while a person holds control.
var ErrHuman = errors.New("a person has control of the browser: end your turn now, they will send a message when they hand it back")

const (
	actTimeout   = 60 * time.Second
	writeTimeout = 15 * time.Second
	maxReply     = 16 << 20
	maxInput     = 64 << 10
)

type Browser struct {
	Agent, ID, Handle string

	acting chan struct{} // held for the length of one agent action
	client *http.Client
	dialer *websocket.Dialer

	mu       sync.Mutex
	holder   string // the viewer in control; "" = the agent
	reason   string // what the agent asked for, until the hand-back
	watchers map[*watcher]bool
}

type watcher struct {
	viewer string
	ws     *websocket.Conn
	mu     sync.Mutex // gorilla allows one writer at a time
}

func (w *watcher) write(kind int, b []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.ws.SetWriteDeadline(time.Now().Add(writeTimeout))
	return w.ws.WriteMessage(kind, b)
}

func NewID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // never fails (crypto/rand aborts the process instead)
	return hex.EncodeToString(b)
}

func New(agent, dir string) *Browser {
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(dir, "browser.sock"))
	}
	return &Browser{Agent: agent, ID: NewID(), Handle: NewID(), acting: make(chan struct{}, 1), watchers: map[*watcher]bool{},
		client: &http.Client{Transport: &http.Transport{DialContext: dial}},
		dialer: &websocket.Dialer{NetDialContext: dial, HandshakeTimeout: 10 * time.Second}}
}

// Set holds every agent's browser. It does not change after start.
type Set []*Browser

// Parse reads "<agent>=<socket dir>,…".
func Parse(s string) (Set, error) {
	var out Set
	seen := map[string]bool{}
	for _, item := range strings.Split(s, ",") {
		if item = strings.TrimSpace(item); item == "" {
			continue
		}
		agent, dir, ok := strings.Cut(item, "=")
		if !ok || agent == "" || !filepath.IsAbs(dir) || seen[agent] || seen[dir] {
			return nil, errors.New("AOS_DESKTOP_BROWSERS: each entry must be <agent>=<absolute dir>, every agent and dir once")
		}
		seen[agent], seen[dir] = true, true
		out = append(out, New(agent, dir))
	}
	return out, nil
}

func (s Set) find(match func(*Browser) bool) *Browser {
	for _, b := range s {
		if match(b) {
			return b
		}
	}
	return nil
}

func (s Set) ByAgent(name string) *Browser {
	return s.find(func(b *Browser) bool { return b.Agent == name })
}
func (s Set) ByHandle(h string) *Browser {
	return s.find(func(b *Browser) bool { return b.Handle == h })
}
func (s Set) ByID(id string) *Browser { return s.find(func(b *Browser) bool { return b.ID == id }) }

func (b *Browser) humanHolds() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.holder != ""
}

// Act runs one agent action. The check after the action drops a result that was under way when a
// person took over. take waits for the action to end, so no agent input can follow a person's.
func (b *Browser) Act(ctx context.Context, action map[string]any) (map[string]any, error) {
	select {
	case b.acting <- struct{}{}:
		defer func() { <-b.acting }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if b.humanHolds() {
		return nil, ErrHuman
	}
	// A caller that hangs up does not stop the browser, so the action keeps the gate until it ends.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), actTimeout)
	defer cancel()
	out, err := b.post(ctx, action)
	if b.humanHolds() {
		return nil, ErrHuman
	}
	return out, err
}

func (b *Browser) post(ctx context.Context, action map[string]any) (map[string]any, error) {
	body, err := json.Marshal(action)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://browser/act", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	res, err := b.client.Do(req)
	if err != nil {
		return nil, errors.New("the browser is not answering")
	}
	defer func() { _ = res.Body.Close() }()
	var out map[string]any
	if err := json.NewDecoder(io.LimitReader(res.Body, maxReply)).Decode(&out); err != nil {
		return nil, fmt.Errorf("the browser failed (status %d)", res.StatusCode)
	}
	if msg, ok := out["error"].(string); ok {
		return nil, errors.New(msg)
	}
	return out, nil
}

// Ask records what the agent needs a person for; the live view shows it.
func (b *Browser) Ask(reason string) {
	b.mu.Lock()
	b.reason = reason
	b.mu.Unlock()
	b.tellAll(nil)
}

func (b *Browser) take(w *watcher) {
	b.mu.Lock()
	b.holder = w.viewer
	b.mu.Unlock()
	b.tellAll(w)
	b.acting <- struct{}{} // wait for the agent's running action
	<-b.acting
	b.tell(w)
}

func (b *Browser) handBack(w *watcher) {
	b.mu.Lock()
	ok := b.holder == w.viewer
	if ok {
		b.holder, b.reason = "", ""
	}
	b.mu.Unlock()
	if ok {
		b.tellAll(nil)
	}
}

func (b *Browser) tell(w *watcher) {
	b.mu.Lock()
	msg, _ := json.Marshal(map[string]any{"type": "control", "you": b.holder == w.viewer, "human": b.holder != "", "reason": b.reason})
	b.mu.Unlock()
	_ = w.write(websocket.TextMessage, msg)
}

func (b *Browser) tellAll(except *watcher) {
	b.mu.Lock()
	all := make([]*watcher, 0, len(b.watchers))
	for w := range b.watchers {
		if w != except {
			all = append(all, w)
		}
	}
	b.mu.Unlock()
	for _, w := range all {
		b.tell(w)
	}
}

// Relay serves one viewer until either side closes. Losing the connection does not give control back:
// the same viewer keeps it when it reconnects.
func (b *Browser) Relay(ctx context.Context, ws *websocket.Conn, viewer string) {
	defer func() { _ = ws.Close() }()
	up, res, err := b.dialer.DialContext(ctx, "ws://browser/view", nil)
	if res != nil && res.Body != nil {
		defer func() { _ = res.Body.Close() }()
	}
	if err != nil {
		return
	}
	defer func() { _ = up.Close() }()
	ws.SetReadLimit(maxInput)

	w := &watcher{viewer: viewer, ws: ws}
	b.mu.Lock()
	b.watchers[w] = true
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.watchers, w)
		b.mu.Unlock()
	}()
	b.tell(w)

	go func() {
		defer func() { _ = ws.Close() }()
		for {
			kind, msg, err := up.ReadMessage()
			if err != nil || w.write(kind, msg) != nil {
				return
			}
		}
	}()
	for {
		kind, msg, err := ws.ReadMessage()
		if err != nil {
			return
		}
		var in struct {
			Type string `json:"type"`
		}
		if kind != websocket.TextMessage || json.Unmarshal(msg, &in) != nil {
			continue
		}
		switch in.Type {
		case "take":
			b.take(w)
		case "hand_back":
			b.handBack(w)
		default:
			b.mu.Lock()
			mine := b.holder == viewer
			b.mu.Unlock()
			if mine && up.WriteMessage(websocket.TextMessage, msg) != nil {
				return
			}
		}
	}
}
