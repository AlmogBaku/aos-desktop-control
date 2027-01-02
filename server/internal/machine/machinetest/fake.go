// Package machinetest runs pretend machines for tests: the page helper's and Selkies' answers over
// real HTTP, with no container.
package machinetest

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"

	"github.com/gorilla/websocket"

	"github.com/AlmogBaku/aos-desktop-control/server/internal/machine"
)

// Machine is one pretend machine and what was done to it.
type Machine struct {
	ID, Name string
	Mode     machine.Mode

	mu      sync.Mutex
	started machine.State
	storage json.RawMessage
	acts    []map[string]any
	texts   []string
	zoom    int
	toolbar bool
	files   map[string][]byte
	block   chan struct{}
}

// Backend starts them.
type Backend struct {
	mu   sync.Mutex
	all  map[string]*Machine
	last *Machine
	stop map[string]func()
}

func (b *Backend) Start(_ context.Context, name string, mode machine.Mode) (*machine.Machine, error) {
	f := &Machine{ID: machine.Random(4), Name: name, Mode: mode}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("GET /api/health", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Set-Cookie", "a=b")
		_, _ = w.Write([]byte("page"))
	})
	mux.HandleFunc("POST /start", f.start)
	mux.HandleFunc("GET /state", f.state)
	mux.HandleFunc("POST /act", f.act)
	mux.HandleFunc("POST /zoom", f.zooms)
	mux.HandleFunc("GET /files", f.list)
	mux.HandleFunc("GET /files/{name}", f.get)
	mux.HandleFunc("PUT /files/{name}", f.put)
	mux.HandleFunc("PUT /secrets/{name}", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if string(b) != "hunter2" || r.URL.Query().Get("site") != "https://one.test" {
			reply(w, map[string]any{"error": "not that"})
			return
		}
		reply(w, map[string]any{})
	})
	mux.HandleFunc("POST /toolbar", f.toolbars)
	mux.HandleFunc("POST /back", func(w http.ResponseWriter, _ *http.Request) { reply(w, map[string]any{}) })
	mux.HandleFunc("POST /api/computer-use", func(w http.ResponseWriter, _ *http.Request) { reply(w, map[string]any{"data": "iVBORw0KGgo="}) })
	mux.HandleFunc("GET /api/websockets", f.live)
	srv := httptest.NewServer(mux)
	host := strings.TrimPrefix(srv.URL, "http://")
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.all == nil {
		b.all, b.stop = map[string]*Machine{}, map[string]func(){}
	}
	b.all[f.ID], b.stop[f.ID], b.last = f, func() { srv.CloseClientConnections(); srv.Close() }, f
	return &machine.Machine{ID: f.ID, Secret: "s", Helper: host, Screen: host}, nil
}

func (b *Backend) Stop(_ context.Context, id string) error {
	b.mu.Lock()
	stop := b.stop[id]
	delete(b.all, id)
	delete(b.stop, id)
	b.mu.Unlock()
	if stop != nil {
		stop()
	}
	return nil
}

func (b *Backend) List(context.Context) ([]string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	ids := make([]string, 0, len(b.all))
	for id := range b.all {
		ids = append(ids, id)
	}
	return ids, nil
}

// Last is the machine that started last; Count is how many run.
func (b *Backend) Last() *Machine { b.mu.Lock(); defer b.mu.Unlock(); return b.last }
func (b *Backend) Count() int     { b.mu.Lock(); defer b.mu.Unlock(); return len(b.all) }

// Started is the state it was started with.
func (f *Machine) Started() machine.State { f.mu.Lock(); defer f.mu.Unlock(); return f.started }

// LogIn changes what its browser has stored.
func (f *Machine) LogIn(storage string) {
	f.mu.Lock()
	f.storage = json.RawMessage(storage)
	f.mu.Unlock()
}

// Block makes the next actions wait until the returned function is called.
func (f *Machine) Block() (free func()) {
	c := make(chan struct{})
	f.mu.Lock()
	f.block = c
	f.mu.Unlock()
	return func() {
		f.mu.Lock()
		f.block = nil
		f.mu.Unlock()
		close(c)
	}
}

// Acts are the browser actions it was asked for; Texts are the messages its live connection got.
func (f *Machine) Acts() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any{}, f.acts...)
}

func (f *Machine) Texts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.texts...)
}

// Zoom is how large its browser draws, in percent.
func (f *Machine) Zoom() int { f.mu.Lock(); defer f.mu.Unlock(); return f.zoom }

// Toolbar reports whether its browser shows more than the page.
func (f *Machine) Toolbar() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.toolbar }

func (f *Machine) toolbars(w http.ResponseWriter, r *http.Request) {
	var in struct{ Show bool }
	_ = json.NewDecoder(r.Body).Decode(&in)
	f.mu.Lock()
	f.toolbar = in.Show
	f.mu.Unlock()
	reply(w, map[string]any{})
}

func (f *Machine) list(w http.ResponseWriter, _ *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []machine.File{}
	for name, b := range f.files {
		out = append(out, machine.File{Name: name, Size: int64(len(b))})
	}
	reply(w, map[string]any{"files": out})
}

func (f *Machine) get(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	b, ok := f.files[r.PathValue("name")]
	f.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	_, _ = w.Write(b)
}

func (f *Machine) put(w http.ResponseWriter, r *http.Request) {
	b, err := io.ReadAll(r.Body)
	if err != nil {
		return
	}
	f.mu.Lock()
	if f.files == nil {
		f.files = map[string][]byte{}
	}
	f.files[r.PathValue("name")] = b
	f.mu.Unlock()
	reply(w, map[string]any{})
}

func (f *Machine) zooms(w http.ResponseWriter, r *http.Request) {
	var in struct{ Percent int }
	_ = json.NewDecoder(r.Body).Decode(&in)
	f.mu.Lock()
	f.zoom = in.Percent
	f.mu.Unlock()
	reply(w, map[string]any{})
}

func (f *Machine) start(w http.ResponseWriter, r *http.Request) {
	var in struct {
		State machine.State `json:"state"`
		URL   string        `json:"url"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	in.State.URL = in.URL
	f.mu.Lock()
	f.started, f.storage = in.State, in.State.Storage
	f.mu.Unlock()
	reply(w, map[string]any{"url": in.URL, "title": ""})
}

func (f *Machine) state(w http.ResponseWriter, _ *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	reply(w, machine.State{Identity: json.RawMessage(`{"v":1}`), Storage: f.storage, URL: f.started.URL})
}

func (f *Machine) act(w http.ResponseWriter, r *http.Request) {
	var a map[string]any
	_ = json.NewDecoder(r.Body).Decode(&a)
	f.mu.Lock()
	f.acts = append(f.acts, a)
	block := f.block
	if u, ok := a["url"].(string); ok {
		f.started.URL = u
	}
	url := f.started.URL
	f.mu.Unlock()
	if block != nil {
		<-block
	}
	if a["ref"] == "e404" {
		reply(w, map[string]any{"error": "no such element"})
		return
	}
	reply(w, map[string]any{"url": url, "title": "t", "text": "page text"})
}

func (f *Machine) live(w http.ResponseWriter, r *http.Request) {
	ws, err := (&websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}).Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = ws.Close() }()
	for {
		_, msg, err := ws.ReadMessage()
		if err != nil {
			return
		}
		f.mu.Lock()
		f.texts = append(f.texts, string(msg))
		f.mu.Unlock()
	}
}

func reply(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }
