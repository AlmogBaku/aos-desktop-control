package pool

import (
	"crypto/rand"
	"encoding/base32"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrExhausted = errors.New("no workspace available")
	ErrBroken    = errors.New("workspace broken")
)

// Workspace is one pool slot: a shared volume with rfb.sock + workspace.sock.
type Workspace struct {
	ID     string
	Dir    string
	broken bool
	lease  *Lease
}

func (w *Workspace) RFBSock() string { return filepath.Join(w.Dir, "rfb.sock") }
func (w *Workspace) ctlSock() string { return filepath.Join(w.Dir, "workspace.sock") }

// Lease binds a workspace to one (ref, inv_tid) until released.
type Lease struct {
	Nonce   string
	WS      *Workspace
	client  *wsClient
	Records <-chan Record
	pool    *Pool
	once    sync.Once
}

func (l *Lease) RFBSock() string { return l.WS.RFBSock() }

// RecordStart tells the supervisor to open capture; nonce is per recording.
func (l *Lease) RecordStart(t0 time.Time) (string, error) {
	nonce := newNonce()
	err := okReply(l.client.call(map[string]any{"cmd": "record", "action": "start", "nonce": nonce, "t0": t0.UnixMilli()}))
	return nonce, err
}

// RecordStop closes capture and returns the clock offset (ms) and caps hit.
func (l *Lease) RecordStop() (offsetMs int64, capsHit []string, err error) {
	r, err := l.client.call(map[string]any{"cmd": "record", "action": "stop"})
	if err != nil {
		return 0, nil, err
	}
	if f, ok := r["offset_ms"].(float64); ok {
		offsetMs = int64(f)
	}
	if arr, ok := r["caps_hit"].([]any); ok {
		for _, x := range arr {
			if s, ok := x.(string); ok {
				capsHit = append(capsHit, s)
			}
		}
	}
	return offsetMs, capsHit, nil
}

// Release resets the workspace; a failed reset marks it broken (out of the pool).
func (l *Lease) Release() {
	l.once.Do(func() {
		r, err := l.client.call(map[string]any{"cmd": "reset"})
		l.client.Close()
		l.pool.mu.Lock()
		defer l.pool.mu.Unlock()
		l.WS.lease = nil
		// free only on a verified clean report (API.md §4 predicate); anything else → broken
		if err != nil || r["ok"] != true || r["state"] != "free" || !cleanReport(r["report"]) {
			l.WS.broken = true
		}
	})
}

// Pool is the fixed set of workspaces (AOS_DESKTOP_WORKSPACES).
type Pool struct {
	mu sync.Mutex
	ws []*Workspace
}

func New(dirs []string) *Pool {
	p := &Pool{}
	for i, d := range dirs {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		p.ws = append(p.ws, &Workspace{ID: filepath.Base(d) + "-" + itoa(i+1), Dir: d})
	}
	return p
}

// Prime runs at recorder boot (API.md §4): every workspace is `reset` before it is offered, so a
// lease a previous recorder process held (its browser still running) never surfaces as free. A
// workspace whose socket cannot be reached within wait, or whose report is not clean, is broken.
// Returns the number of workspaces left in the pool.
func (p *Pool) Prime(wait time.Duration, logf func(msg string, kv ...any)) int {
	p.mu.Lock()
	ws := append([]*Workspace(nil), p.ws...)
	p.mu.Unlock()
	if logf == nil {
		logf = func(string, ...any) {}
	}
	ok := 0
	for _, w := range ws {
		deadline := time.Now().Add(wait)
		var client *wsClient
		var err error
		for {
			client, err = dialWorkspace(w.ctlSock())
			if err == nil || time.Now().After(deadline) {
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
		if err != nil {
			logf("workspace unreachable at boot: broken", "workspace", w.ID, "error", err.Error())
			p.mu.Lock()
			w.broken = true
			p.mu.Unlock()
			continue
		}
		r, err := client.call(map[string]any{"cmd": "reset"})
		client.Close()
		clean := err == nil && r["ok"] == true && r["state"] == "free" && cleanReport(r["report"])
		p.mu.Lock()
		w.broken = !clean
		p.mu.Unlock()
		if !clean {
			logf("workspace failed its boot reset: broken", "workspace", w.ID, "reply", fmt.Sprint(r), "error", fmt.Sprint(err))
			continue
		}
		ok++
	}
	return ok
}

// Lease takes a free, non-broken workspace and tells its supervisor `lease <nonce>`.
func (p *Pool) Lease() (*Lease, error) {
	p.mu.Lock()
	var ws *Workspace
	for _, w := range p.ws {
		if !w.broken && w.lease == nil {
			ws = w
			break
		}
	}
	if ws == nil {
		p.mu.Unlock()
		return nil, ErrExhausted
	}
	l := &Lease{Nonce: newNonce(), WS: ws, pool: p}
	ws.lease = l // reserve before dialing so two callers cannot race for one slot
	p.mu.Unlock()

	client, err := dialWorkspace(ws.ctlSock())
	if err != nil {
		p.mu.Lock()
		ws.lease = nil
		p.mu.Unlock()
		return nil, err
	}
	if err := okReply(client.call(map[string]any{"cmd": "lease", "nonce": l.Nonce})); err != nil {
		client.Close()
		p.mu.Lock()
		ws.lease = nil
		ws.broken = true // a workspace that refuses a lease from free is not trusted again
		p.mu.Unlock()
		return nil, ErrBroken
	}
	l.client = client
	l.Records = client.Records
	return l, nil
}

// cleanReport applies the §4 predicate to the supervisor's reset report: every boolean field
// true and the two counters zero; a missing or unknown field is a failure.
func cleanReport(v any) bool {
	rep, ok := v.(map[string]any)
	if !ok {
		return false
	}
	bools := []string{"profile_wiped", "home_wiped", "tmp_wiped", "shm_wiped", "run_aos_wiped", "clipboard_cleared", "openbox_restarted", "capture_idle", "egress_denied"}
	counters := []string{"browser_procs", "foreign_files"}
	if len(rep) != len(bools)+len(counters) {
		return false
	}
	for _, k := range bools {
		if rep[k] != true {
			return false
		}
	}
	for _, k := range counters {
		if f, ok := rep[k].(float64); !ok || f != 0 {
			return false
		}
	}
	return true
}

// IDs lists the configured workspace ids.
func (p *Pool) IDs() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]string, 0, len(p.ws))
	for _, w := range p.ws {
		out = append(out, w.ID)
	}
	return out
}

// Status counts for /desktop/healthz.
func (p *Pool) Status() (free, leased, broken int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, w := range p.ws {
		switch {
		case w.broken:
			broken++
		case w.lease != nil:
			leased++
		default:
			free++
		}
	}
	return
}

func newNonce() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b))[:26]
}

func itoa(i int) string { return strconv.Itoa(i) }
