// Package browsertest is a fake browser container: the socket API of browser/service.py without a browser.
package browsertest

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type Fake struct {
	Dir string

	mu      sync.Mutex
	actions int
	input   string
	gate    chan struct{}
}

func Start(t *testing.T) *Fake {
	t.Helper()
	dir, err := os.MkdirTemp("", "br") // t.TempDir can exceed the unix socket path limit
	if err != nil {
		t.Fatal(err)
	}
	f := &Fake{Dir: dir}
	ln, err := net.Listen("unix", filepath.Join(dir, "browser.sock"))
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /act", func(w http.ResponseWriter, r *http.Request) {
		var a map[string]any
		_ = json.NewDecoder(r.Body).Decode(&a)
		f.mu.Lock()
		f.actions++
		gate := f.gate
		f.mu.Unlock()
		if gate != nil {
			<-gate
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"url": "https://fixture.example/", "title": "Fixture", "text": "page of " + dir})
	})
	mux.HandleFunc("GET /view", func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{}
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		for {
			var in struct{ Text string }
			if ws.ReadJSON(&in) != nil {
				return
			}
			f.mu.Lock()
			f.input += in.Text
			f.mu.Unlock()
		}
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close(); _ = os.RemoveAll(dir) })
	return f
}

// Block makes every following action wait for Unblock.
func (f *Fake) Block()   { f.mu.Lock(); f.gate = make(chan struct{}); f.mu.Unlock() }
func (f *Fake) Unblock() { f.mu.Lock(); close(f.gate); f.gate = nil; f.mu.Unlock() }

func (f *Fake) Actions() int  { f.mu.Lock(); defer f.mu.Unlock(); return f.actions }
func (f *Fake) Input() string { f.mu.Lock(); defer f.mu.Unlock(); return f.input }

func (f *Fake) WaitActions(t *testing.T, n int) {
	t.Helper()
	wait(t, func() bool { return f.Actions() >= n })
}

func (f *Fake) WaitInput(t *testing.T, want string) {
	t.Helper()
	wait(t, func() bool { return f.Input() == want })
}

func wait(t *testing.T, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("timed out")
}
