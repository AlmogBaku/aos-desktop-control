package supervisor

import (
	"bufio"
	"encoding/json"
	"errors"
	"log"
	"net"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Server owns the two sockets (API.md §4/§8): workspace.sock (recorder ↔ supervisor: commands,
// replies and the forwarded capture stream) and shim.sock (browser-side shim → supervisor).
// Identity boundary = SO_PEERCRED uid + schema/caps here, never the extension id.
// Browser is what the server needs from the browser lifecycle (BrowserCtl in production).
type Browser interface {
	Start() error
	Reset(captureIdle bool) ResetReport
}

type Server struct {
	M             *Machine
	Browser       Browser
	WorkspaceSock string
	ShimSock      string
	RecorderUID   uint32
	BrowserUID    uint32
	SockGID       int // aos-desktop gid for workspace.sock
	BrowserGID    int // gid for shim.sock
	Log           *log.Logger
	Now           func() time.Time

	mu       sync.Mutex
	recorder net.Conn // at most one live recorder connection
	shims    map[net.Conn]bool
	// capture accounting per recording
	recCount    int
	recBytes    int
	secStart    time.Time
	secCount    int
	capsHit     map[string]bool
	offsetMs    *int64 // measured at ctl ack:start
	dropped     int
	dropReasons map[string]int
	seen        int
}

func NewServer(m *Machine, b Browser) *Server {
	return &Server{M: m, Browser: b, shims: map[net.Conn]bool{}, capsHit: map[string]bool{}, Now: time.Now, Log: log.Default()}
}

// ListenAndServe runs both listeners until ctx-less shutdown (process exit).
func (s *Server) ListenAndServe() error {
	ws, err := listenUnix(s.WorkspaceSock, 0o660, -1, s.SockGID)
	if err != nil {
		return err
	}
	sh, err := listenUnix(s.ShimSock, 0o660, -1, s.BrowserGID)
	if err != nil {
		return err
	}
	go s.acceptLoop(sh, s.BrowserUID, s.serveShim)
	s.acceptLoop(ws, s.RecorderUID, s.serveRecorder)
	return nil
}

func listenUnix(path string, mode os.FileMode, uid, gid int) (*net.UnixListener, error) {
	_ = os.Remove(path)
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, mode); err != nil {
		return nil, err
	}
	if err := os.Chown(path, uid, gid); err != nil && !errors.Is(err, syscall.EPERM) {
		return nil, err
	}
	return l, nil
}

func (s *Server) acceptLoop(l *net.UnixListener, wantUID uint32, handle func(net.Conn)) {
	for {
		c, err := l.AcceptUnix()
		if err != nil {
			return
		}
		uid, ok := peerUID(c)
		if !ok || uid != wantUID {
			s.Log.Printf("peer uid rejected on %s", l.Addr())
			c.Close()
			continue
		}
		s.Log.Printf("peer accepted on %s (uid %d)", l.Addr(), uid)
		go handle(c)
	}
}

// peerUID reads SO_PEERCRED.
func peerUID(c *net.UnixConn) (uint32, bool) {
	raw, err := c.SyscallConn()
	if err != nil {
		return 0, false
	}
	var cred *syscall.Ucred
	var cerr error
	if err := raw.Control(func(fd uintptr) {
		cred, cerr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil || cerr != nil || cred == nil {
		return 0, false
	}
	return cred.Uid, true
}

// --- recorder side --------------------------------------------------------------------------

type reply map[string]any

func (s *Server) serveRecorder(c net.Conn) {
	s.mu.Lock()
	if s.recorder != nil {
		s.recorder.Close() // one recorder connection at a time; the newer wins
	}
	s.recorder = c
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if s.recorder == c {
			s.recorder = nil
		}
		s.mu.Unlock()
		c.Close()
	}()
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 0, 4096), MaxLineBytes+1)
	for sc.Scan() {
		line := sc.Bytes()
		cmd, err := ParseCommand(line)
		if err != nil {
			s.send(c, reply{"ok": false, "error": "grammar"})
			continue
		}
		s.send(c, s.handle(cmd))
	}
}

func (s *Server) handle(cmd Command) reply {
	switch cmd.Cmd {
	case "status":
		st, cap, lease := s.M.Snapshot()
		r := reply{"state": st, "capture": cap}
		if lease != "" {
			r["lease"] = lease
		}
		return r
	case "lease":
		if err := s.M.Lease(cmd.Nonce); err != nil {
			st, _, _ := s.M.Snapshot()
			return reply{"ok": false, "state": st}
		}
		if err := s.Browser.Start(); err != nil {
			s.Log.Printf("browser start failed: %v", err)
			_, _ = s.M.BeginReset()
			s.M.FinishReset(s.Browser.Reset(true))
			st, _, _ := s.M.Snapshot()
			return reply{"ok": false, "state": st}
		}
		return reply{"ok": true, "state": Leased}
	case "reset":
		stopped, err := s.M.BeginReset()
		if err != nil {
			st, _, _ := s.M.Snapshot()
			return reply{"ok": false, "state": st}
		}
		if stopped {
			s.broadcastShims(map[string]any{"cmd": "record stop"})
		}
		s.resetAccounting()
		report := s.Browser.Reset(true)
		st := s.M.FinishReset(report)
		return reply{"ok": st == Free, "state": st, "report": report}
	case "record":
		if cmd.Action == "start" {
			if err := s.M.RecordStart(cmd.Nonce, cmd.T0); err != nil {
				st, cap, _ := s.M.Snapshot()
				return reply{"ok": false, "state": st, "capture": cap}
			}
			s.resetAccounting()
			s.broadcastShims(map[string]any{"cmd": "record start", "nonce": cmd.Nonce, "t0": cmd.T0})
			return reply{"ok": true}
		}
		s.M.RecordStop()
		s.broadcastShims(map[string]any{"cmd": "record stop"})
		s.mu.Lock()
		r := reply{"ok": true}
		if s.offsetMs != nil {
			r["offset_ms"] = *s.offsetMs
		}
		if len(s.capsHit) > 0 {
			keys := make([]string, 0, len(s.capsHit))
			for k := range s.capsHit {
				keys = append(keys, k)
			}
			r["caps_hit"] = keys
		}
		r["dropped"] = s.dropped
		r["seen"] = s.seen
		if len(s.dropReasons) > 0 {
			r["drop_reasons"] = s.dropReasons
		}
		s.Log.Printf("record stop: seen=%d dropped=%d reasons=%v offset_known=%v", s.seen, s.dropped, s.dropReasons, s.offsetMs != nil)
		s.mu.Unlock()
		return r
	}
	return reply{"ok": false, "error": "grammar"}
}

func (s *Server) resetAccounting() {
	s.mu.Lock()
	s.recCount, s.recBytes, s.secCount, s.dropped, s.seen = 0, 0, 0, 0, 0
	s.secStart = s.Now()
	s.capsHit = map[string]bool{}
	s.dropReasons = map[string]int{}
	s.offsetMs = nil
	s.mu.Unlock()
}

func (s *Server) send(c net.Conn, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	_ = c.SetWriteDeadline(s.Now().Add(5 * time.Second))
	_, _ = c.Write(append(b, '\n'))
}

// --- shim side ------------------------------------------------------------------------------

const maxShimConns = 4

func (s *Server) serveShim(c net.Conn) {
	s.mu.Lock()
	if len(s.shims) >= maxShimConns { // close the oldest so a misbehaving browser cannot pile up connections
		for old := range s.shims {
			old.Close()
			delete(s.shims, old)
			break
		}
	}
	s.shims[c] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.shims, c)
		s.mu.Unlock()
		c.Close()
	}()
	// A shim that connects mid-recording (browser restart, late startup) is told the recording is
	// open so it starts capturing; it is the same lease, so the same capture nonce applies.
	if st, cap, _ := s.M.Snapshot(); st == Leased && cap == Recording {
		if nonce, t0 := s.M.CaptureNonce(); nonce != "" {
			b, _ := json.Marshal(map[string]any{"cmd": "record start", "nonce": nonce, "t0": t0})
			_ = c.SetWriteDeadline(s.Now().Add(2 * time.Second))
			_, _ = c.Write(append(b, '\n'))
		}
	}
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 0, 4096), MaxLineBytes+1)
	for sc.Scan() {
		line := sc.Bytes()
		s.mu.Lock()
		s.seen++
		s.mu.Unlock()
		if len(line) > MaxLineBytes {
			s.drop("line")
			continue
		}
		rec, err := ValidateRecord(line)
		if err != nil {
			s.drop("schema:" + firstWord(err.Error()))
			continue
		}
		if rec.Layer == "ctl" {
			s.handleCtl(rec)
			continue
		}
		if !s.M.AcceptRecord(rec.Nonce) {
			s.drop("nonce")
			continue
		}
		s.forward(rec)
	}
}

func (s *Server) handleCtl(rec Record) {
	if ack, _ := rec.Body["ack"].(string); ack == "start" && s.M.AcceptRecord(rec.Nonce) {
		if tb, ok := rec.Body["t_browser"].(float64); ok {
			off := s.Now().UnixMilli() - int64(tb)
			s.mu.Lock()
			s.offsetMs = &off
			s.mu.Unlock()
		}
	}
}

// forward applies the per-recording caps and writes the nonce-stripped record to the recorder.
func (s *Server) forward(rec Record) {
	b, err := json.Marshal(rec.Body)
	if err != nil {
		s.drop("marshal")
		return
	}
	s.mu.Lock()
	now := s.Now()
	if now.Sub(s.secStart) >= time.Second {
		s.secStart, s.secCount = now, 0
	}
	s.secCount++
	s.recCount++
	s.recBytes += len(b) + 1
	over := ""
	switch {
	case s.secCount > MaxRecordsPerSec:
		over = "records_per_sec"
	case s.recCount > MaxRecordsPerRun:
		over = "records_per_recording"
	case s.recBytes > MaxBytesPerRun:
		over = "bytes_per_recording"
	}
	if over != "" {
		s.capsHit[over] = true
		s.dropped++
		s.mu.Unlock()
		return
	}
	c := s.recorder
	s.mu.Unlock()
	if c == nil {
		s.drop("no-recorder")
		return
	}
	_ = c.SetWriteDeadline(now.Add(5 * time.Second))
	if _, err := c.Write(append(b, '\n')); err != nil {
		s.drop("write")
	}
}

func (s *Server) drop(reason string) {
	s.mu.Lock()
	s.dropped++
	if s.dropReasons == nil {
		s.dropReasons = map[string]int{}
	}
	// reasons are fixed categories, never record content; the map is bounded all the same
	if _, known := s.dropReasons[reason]; !known && len(s.dropReasons) >= 32 {
		reason = "other"
	}
	s.dropReasons[reason]++
	s.mu.Unlock()
}

// firstWord keeps only the reason category of a validation error (never record content).
func firstWord(msg string) string {
	if i := strings.Index(msg, ":"); i >= 0 {
		msg = msg[i+1:]
	}
	f := strings.Fields(msg)
	if len(f) == 0 {
		return "unknown"
	}
	return strings.Trim(f[0], "\"")
}

func (s *Server) broadcastShims(msg map[string]any) {
	b, _ := json.Marshal(msg)
	s.mu.Lock()
	s.Log.Printf("broadcast %v to %d shim connection(s)", msg["cmd"], len(s.shims))
	conns := make([]net.Conn, 0, len(s.shims))
	for c := range s.shims {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	for _, c := range conns {
		_ = c.SetWriteDeadline(s.Now().Add(2 * time.Second))
		_, _ = c.Write(append(b, '\n'))
	}
}
