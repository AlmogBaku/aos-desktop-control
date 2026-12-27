// Package pooltest is a fake workspace supervisor speaking the API.md §4 grammar over a real
// Unix socket, for tests of the pool driver and everything above it.
package pooltest

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type Fake struct {
	Dir         string
	RefuseLease bool
	mu          sync.Mutex
	conns       []net.Conn
	Cmds        []map[string]any
}

// Start creates <Dir>/workspace.sock and serves the grammar until the test ends.
func Start(t *testing.T, refuseLease bool) *Fake {
	dir, err := os.MkdirTemp("/tmp", "pooltest")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	f := &Fake{Dir: dir, RefuseLease: refuseLease}
	l, err := net.Listen("unix", filepath.Join(dir, "workspace.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			f.mu.Lock()
			f.conns = append(f.conns, c)
			f.mu.Unlock()
			go f.serve(c)
		}
	}()
	return f
}

func (f *Fake) serve(c net.Conn) {
	sc := bufio.NewScanner(c)
	for sc.Scan() {
		var cmd map[string]any
		_ = json.Unmarshal(sc.Bytes(), &cmd)
		f.mu.Lock()
		f.Cmds = append(f.Cmds, cmd)
		f.mu.Unlock()
		var r map[string]any
		switch cmd["cmd"] {
		case "lease":
			if f.RefuseLease {
				r = map[string]any{"ok": false, "state": "broken"}
			} else {
				r = map[string]any{"ok": true, "state": "leased"}
			}
		case "reset":
			r = map[string]any{"ok": true, "state": "free", "report": map[string]any{"browser_procs": 0, "foreign_files": 0,
				"profile_wiped": true, "home_wiped": true, "tmp_wiped": true, "shm_wiped": true, "run_aos_wiped": true,
				"clipboard_cleared": true, "openbox_restarted": true, "capture_idle": true, "egress_denied": true}}
		case "record":
			if cmd["action"] == "start" {
				r = map[string]any{"ok": true}
			} else {
				r = map[string]any{"ok": true, "offset_ms": 42, "caps_hit": []string{}}
			}
		case "status":
			r = map[string]any{"state": "leased", "capture": "idle"}
		default:
			r = map[string]any{"ok": false, "error": "grammar"}
		}
		b, _ := json.Marshal(r)
		_, _ = c.Write(append(b, '\n'))
	}
}

// Inject writes a record line on the most recent connection.
func (f *Fake) Inject(t *testing.T, rec map[string]any) {
	deadline := time.Now().Add(2 * time.Second)
	for {
		f.mu.Lock()
		n := len(f.conns)
		var c net.Conn
		if n > 0 {
			c = f.conns[n-1]
		}
		f.mu.Unlock()
		if c != nil {
			b, _ := json.Marshal(rec)
			_, _ = c.Write(append(b, '\n'))
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("no supervisor connection")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// CmdNames returns the commands seen so far.
func (f *Fake) CmdNames() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.Cmds))
	for _, c := range f.Cmds {
		name, _ := c["cmd"].(string)
		if a, ok := c["action"].(string); ok {
			name += " " + a
		}
		out = append(out, name)
	}
	return out
}
