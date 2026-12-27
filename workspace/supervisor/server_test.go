package supervisor

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeBrowser struct{ started, resets int }

func (f *fakeBrowser) Start() error { f.started++; return nil }
func (f *fakeBrowser) Reset(idle bool) ResetReport {
	f.resets++
	r := cleanReport()
	r.CaptureIdle = idle
	return r
}

func startServer(t *testing.T) (*Server, string, string) {
	dir := t.TempDir()
	if len(dir) > 60 { // unix socket path limit
		dir, _ = os.MkdirTemp("/tmp", "sup")
		t.Cleanup(func() { os.RemoveAll(dir) })
	}
	s := NewServer(NewMachine(), &fakeBrowser{})
	s.WorkspaceSock = filepath.Join(dir, "w.sock")
	s.ShimSock = filepath.Join(dir, "s.sock")
	me := uint32(os.Getuid())
	s.RecorderUID, s.BrowserUID = me, me
	s.SockGID, s.BrowserGID = os.Getgid(), os.Getgid()
	go func() { _ = s.ListenAndServe() }()
	for i := 0; i < 50; i++ {
		if _, err := os.Stat(s.ShimSock); err == nil {
			if _, err := os.Stat(s.WorkspaceSock); err == nil {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	return s, s.WorkspaceSock, s.ShimSock
}

func dial(t *testing.T, p string) (net.Conn, *bufio.Scanner) {
	c, err := net.Dial("unix", p)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 0, 4096), MaxLineBytes+1)
	return c, sc
}

func sendLine(t *testing.T, c net.Conn, v any) {
	b, _ := json.Marshal(v)
	if _, err := c.Write(append(b, '\n')); err != nil {
		t.Fatal(err)
	}
}

func readLine(t *testing.T, sc *bufio.Scanner) map[string]any {
	if !sc.Scan() {
		t.Fatal("no line")
	}
	var m map[string]any
	if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestEndToEndCaptureGate(t *testing.T) {
	_, wsock, ssock := startServer(t)
	rec, rsc := dial(t, wsock)
	shim, shsc := dial(t, ssock)
	_ = shim.SetReadDeadline(time.Now().Add(3 * time.Second))
	_ = rec.SetReadDeadline(time.Now().Add(3 * time.Second))

	// record start before lease → refused
	sendLine(t, rec, map[string]any{"cmd": "record", "action": "start", "nonce": n2, "t0": 1700000000000})
	if r := readLine(t, rsc); r["ok"] != false {
		t.Fatalf("start before lease accepted: %v", r)
	}
	sendLine(t, rec, map[string]any{"cmd": "lease", "nonce": n1})
	if r := readLine(t, rsc); r["ok"] != true {
		t.Fatalf("lease: %v", r)
	}
	// a record while idle is dropped silently (nothing reaches the recorder); the two connections
	// are independent goroutines, so give the shim line time to be processed as idle first
	sendLine(t, shim, json.RawMessage(dom(nil)))
	time.Sleep(50 * time.Millisecond)
	sendLine(t, rec, map[string]any{"cmd": "record", "action": "start", "nonce": n2, "t0": 1700000000000})
	if r := readLine(t, rsc); r["ok"] != true {
		t.Fatalf("record start: %v", r)
	}
	// shim receives the start command
	if m := readLine(t, shsc); m["cmd"] != "record start" || m["nonce"] != n2 {
		t.Fatalf("shim did not get record start: %v", m)
	}
	// ctl ack → offset measured
	sendLine(t, shim, map[string]any{"v": 1, "layer": "ctl", "ack": "start", "nonce": n2, "t_browser": time.Now().UnixMilli() - 40})
	// foreign nonce → dropped; correct nonce → forwarded, nonce stripped
	sendLine(t, shim, json.RawMessage(dom(func(m map[string]any) { m["nonce"] = n1 })))
	sendLine(t, shim, json.RawMessage(dom(nil)))
	fwd := readLine(t, rsc)
	if fwd["layer"] != "dom" {
		t.Fatalf("forwarded: %v", fwd)
	}
	if _, present := fwd["nonce"]; present {
		t.Fatal("nonce forwarded")
	}
	// 15 KiB text inside the line cap → schema drop (never forwarded)
	sendLine(t, shim, json.RawMessage(dom(func(m map[string]any) { m["el"].(map[string]any)["text"] = strings.Repeat("x", 15*1024) })))
	// a following valid record proves the oversize one was processed (same connection, in order) before we stop
	sendLine(t, shim, json.RawMessage(dom(nil)))
	if fwd2 := readLine(t, rsc); fwd2["layer"] != "dom" {
		t.Fatalf("second forward: %v", fwd2)
	}
	// stop → ack carries offset and dropped count; then a record after stop is dropped
	sendLine(t, rec, map[string]any{"cmd": "record", "action": "stop"})
	stop := readLine(t, rsc)
	if stop["ok"] != true || stop["offset_ms"] == nil {
		t.Fatalf("stop: %v", stop)
	}
	if d, _ := stop["dropped"].(float64); d < 2 { // foreign nonce + oversize text (the idle record predates record start; accounting resets there)
		t.Fatalf("dropped count %v", d)
	}
	if m := readLine(t, shsc); m["cmd"] != "record stop" {
		t.Fatalf("shim did not get stop: %v", m)
	}
	sendLine(t, shim, json.RawMessage(dom(nil)))
	sendLine(t, rec, map[string]any{"cmd": "status"})
	st := readLine(t, rsc)
	if st["state"] != "leased" || st["capture"] != "idle" {
		t.Fatalf("status after stop: %v (a post-stop record must not have been forwarded before it)", st)
	}
	// reset → free with the clean report
	sendLine(t, rec, map[string]any{"cmd": "reset"})
	rs := readLine(t, rsc)
	if rs["ok"] != true || rs["state"] != "free" {
		t.Fatalf("reset: %v", rs)
	}
	// grammar violation → error reply, connection stays up
	_, _ = rec.Write([]byte(`{"cmd":"exec","sh":"id"}` + "\n"))
	if r := readLine(t, rsc); r["error"] != "grammar" {
		t.Fatalf("grammar: %v", r)
	}
}
