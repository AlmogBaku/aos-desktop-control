package pool

import (
	"bufio"

	"encoding/json"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/pool/pooltest"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fakeSupervisor speaks the API.md §4 grammar: lease/reset/status/record start|stop, and can
// inject records. Good enough to test the driver; the real supervisor has its own tests.
func fakeSupervisor(t *testing.T, dir string, refuseLease bool) (inject func(map[string]any)) {
	l, err := net.Listen("unix", filepath.Join(dir, "workspace.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	conns := make(chan net.Conn, 1)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			conns <- c
			go func(c net.Conn) {
				sc := bufio.NewScanner(c)
				for sc.Scan() {
					var cmd map[string]any
					_ = json.Unmarshal(sc.Bytes(), &cmd)
					var r map[string]any
					switch cmd["cmd"] {
					case "lease":
						if refuseLease {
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
							r = map[string]any{"ok": true, "offset_ms": 42, "caps_hit": []string{"records_per_sec"}}
						}
					default:
						r = map[string]any{"ok": false, "error": "grammar"}
					}
					b, _ := json.Marshal(r)
					c.Write(append(b, '\n'))
				}
			}(c)
		}
	}()
	var current net.Conn
	return func(rec map[string]any) {
		if current == nil {
			select {
			case current = <-conns:
			case <-time.After(2 * time.Second):
				t.Fatal("no supervisor connection")
			}
		}
		b, _ := json.Marshal(rec)
		current.Write(append(b, '\n'))
	}
}

func shortTemp(t *testing.T) string {
	d, err := os.MkdirTemp("/tmp", "pool")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

func TestLeaseRecordReleaseAndExhaustion(t *testing.T) {
	d1, d2 := shortTemp(t), shortTemp(t)
	inject := fakeSupervisor(t, d1, false)
	fakeSupervisor(t, d2, false)
	p := New([]string{d1, d2})

	l1, err := p.Lease()
	if err != nil {
		t.Fatal(err)
	}
	if l1.RFBSock() != filepath.Join(d1, "rfb.sock") {
		t.Fatalf("rfb sock %s", l1.RFBSock())
	}
	nonce, err := l1.RecordStart(time.Now())
	if err != nil || len(nonce) != 26 {
		t.Fatalf("record start: %v %q", err, nonce)
	}
	inject(map[string]any{"v": 1, "layer": "dom", "action": "click"})
	select {
	case rec := <-l1.Records:
		if rec.Layer != "dom" || rec.Body["action"] != "click" {
			t.Fatalf("record %v", rec)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("record not delivered")
	}
	off, caps, err := l1.RecordStop()
	if err != nil || off != 42 || len(caps) != 1 {
		t.Fatalf("stop: %v %d %v", err, off, caps)
	}
	l2, err := p.Lease()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Lease(); err != ErrExhausted {
		t.Fatalf("third lease: %v", err)
	}
	free, leased, broken := p.Status()
	if free != 0 || leased != 2 || broken != 0 {
		t.Fatalf("status %d %d %d", free, leased, broken)
	}
	l1.Release()
	l1.Release() // idempotent
	if free, _, _ := p.Status(); free != 1 {
		t.Fatal("release did not free the slot")
	}
	l2.Release()
}

func TestRefusedLeaseMarksBroken(t *testing.T) {
	d := shortTemp(t)
	fakeSupervisor(t, d, true)
	p := New([]string{d})
	if _, err := p.Lease(); err != ErrBroken {
		t.Fatalf("expected broken: %v", err)
	}
	if _, _, broken := p.Status(); broken != 1 {
		t.Fatal("not marked broken")
	}
	if _, err := p.Lease(); err != ErrExhausted {
		t.Fatalf("broken slot re-leased: %v", err)
	}
	// missing socket → dial error, slot stays free (transient)
	p2 := New([]string{shortTemp(t)})
	if _, err := p2.Lease(); err == nil || err == ErrExhausted || err == ErrBroken {
		t.Fatalf("dial error expected: %v", err)
	}
	if free, _, _ := p2.Status(); free != 1 {
		t.Fatal("dial failure must not consume the slot")
	}
}

func TestPrimeResetsEveryWorkspaceBeforeOffering(t *testing.T) {
	f1, f2 := pooltest.Start(t, false), pooltest.Start(t, false)
	p := New([]string{f1.Dir, f2.Dir})
	if n := p.Prime(2*time.Second, nil); n != 2 {
		t.Fatalf("prime left %d workspaces, want 2", n)
	}
	for i, f := range []*pooltest.Fake{f1, f2} {
		if names := f.CmdNames(); len(names) != 1 || names[0] != "reset" {
			t.Fatalf("workspace %d: boot commands %v, want [reset]", i+1, names)
		}
	}
	free, leased, broken := p.Status()
	if free != 2 || leased != 0 || broken != 0 {
		t.Fatalf("after prime: free=%d leased=%d broken=%d", free, leased, broken)
	}
}

func TestPrimeUnreachableWorkspaceIsBroken(t *testing.T) {
	f1, d2 := pooltest.Start(t, false), shortTemp(t) // d2 has no supervisor listening
	p := New([]string{f1.Dir, d2})
	if n := p.Prime(700*time.Millisecond, nil); n != 1 {
		t.Fatalf("prime left %d workspaces, want 1", n)
	}
	free, _, broken := p.Status()
	if free != 1 || broken != 1 {
		t.Fatalf("free=%d broken=%d", free, broken)
	}
	if _, err := p.Lease(); err != nil {
		t.Fatalf("lease on the surviving workspace: %v", err)
	}
	if _, err := p.Lease(); err != ErrExhausted {
		t.Fatalf("broken workspace must not be leased: %v", err)
	}
}
