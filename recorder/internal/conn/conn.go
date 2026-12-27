// Package conn is the connection object (D7, M3): the only boundary between a verified MCP caller
// and everything the recorder does for one subject. A Connection is created by open_desktop for
// (agentId, ref), owns one lease, at most one WebSocket and its recording state, and is reached
// afterwards only by its random handle.
package conn

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/AlmogBaku/aos-desktop/recorder/internal/pool"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/rfb"
)

var (
	ErrExhausted = pool.ErrExhausted
	ErrClosed    = errors.New("connection closed")
)

// Key is the lease key: one workspace per live (agentId, ref).
type Key struct{ AgentID, Ref string }

// Recording is what the connection needs from the per-connection recorder (implemented by
// recording.Recorder). Kept as an interface so this package has no I/O.
type Recording interface {
	Start(agentID, ref string) (session string, err error)
	Stop(offsetMs int64, capsHit []string) (session string, err error)
	Open() (session string, open bool)
	Intake(rec pool.Record) // nonce-stripped layer record from the workspace
	// Tap sink (proxy.Recorder): the relay feeds RFB events here while a recording is open.
	IsActive() bool
	Feed(events []rfb.Event)
	// StartedAt is the open recording's start (zero when none); Close releases the frame source.
	StartedAt() time.Time
	Close()
}

type Connection struct {
	ID     string
	Key    Key
	handle string // 128-bit random; the only way an app tool reaches this connection

	mu         sync.Mutex
	lease      *pool.Lease
	rec        Recording
	wsClose    func() // closes the live WebSocket, if any
	wsGen      uint64 // bumps per installed closer, so a finished relay clears only its own
	lastSeen   time.Time
	closed     bool
	stopIntake chan struct{}
}

// Handle is returned once by open_desktop (structuredContent) and never logged.
func (c *Connection) Handle() string { return c.handle }

// Lease is nil once the connection is closed (the workspace may already belong to someone else).
func (c *Connection) Lease() *pool.Lease {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	return c.lease
}
func (c *Connection) Recording() Recording { return c.rec }

func (c *Connection) Touch() { c.mu.Lock(); c.lastSeen = time.Now(); c.mu.Unlock() }

// SetWSCloser installs the live socket's closer, replacing (and closing) a previous one, and
// returns its generation for WSDone. It refuses once the connection is closed so a racing
// upgrade cannot attach to a released lease.
func (c *Connection) SetWSCloser(f func()) (uint64, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return 0, ErrClosed
	}
	old := c.wsClose
	c.wsClose = f
	c.wsGen++
	gen := c.wsGen
	c.mu.Unlock()
	if old != nil {
		old()
	}
	return gen, nil
}

// WSDone forgets the closer of a relay that ended, unless a newer socket replaced it; the
// connection then counts as idle for Sweep.
func (c *Connection) WSDone(gen uint64) {
	c.mu.Lock()
	if c.wsGen == gen {
		c.wsClose = nil
	}
	c.lastSeen = time.Now()
	c.mu.Unlock()
}
func (c *Connection) CloseWS() {
	c.mu.Lock()
	f := c.wsClose
	c.wsClose = nil
	c.mu.Unlock()
	if f != nil {
		f()
	}
}

// RecordStart opens a recording on the lease and starts the intake goroutine.
func (c *Connection) RecordStart() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.lease == nil {
		return "", ErrClosed
	}
	if _, open := c.rec.Open(); open {
		return "", errors.New("recording already open")
	}
	session, err := c.rec.Start(c.Key.AgentID, c.Key.Ref)
	if err != nil {
		return "", err
	}
	if _, err := c.lease.RecordStart(time.Now()); err != nil {
		_, _ = c.rec.Stop(0, []string{"workspace_refused_start"})
		return "", err
	}
	stop := make(chan struct{})
	c.stopIntake = stop
	go c.intake(c.lease.Records, stop)
	return session, nil
}

func (c *Connection) intake(records <-chan pool.Record, stop chan struct{}) {
	for {
		select {
		case <-stop:
			return
		case r, ok := <-records:
			if !ok {
				return
			}
			c.rec.Intake(r)
		}
	}
}

// RecordStop closes capture on the workspace first (so no record arrives after the export
// starts), then finalizes the recording.
func (c *Connection) RecordStop() (string, error) {
	c.mu.Lock()
	lease := c.lease
	c.mu.Unlock()
	return c.recordStopWith(lease)
}

func (c *Connection) recordStopWith(lease *pool.Lease) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, open := c.rec.Open(); !open {
		return "", errors.New("no open recording")
	}
	if lease == nil {
		return c.rec.Stop(0, []string{"lease_gone"})
	}
	off, caps, err := lease.RecordStop()
	if err != nil {
		caps = append(caps, "workspace_stop_failed")
	}
	if c.stopIntake != nil {
		close(c.stopIntake)
		c.stopIntake = nil
	}
	// drain what the supervisor already forwarded before acknowledging stop
	for {
		select {
		case r, ok := <-lease.Records:
			if !ok {
				goto done
			}
			c.rec.Intake(r)
		default:
			goto done
		}
	}
done:
	return c.rec.Stop(off, caps)
}

// Close ends everything: auto-stops an open recording, closes the WS, releases the lease.
func (c *Connection) Close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	f := c.wsClose
	c.wsClose = nil
	lease := c.lease
	c.mu.Unlock()
	if f != nil {
		f()
	}
	if _, open := c.rec.Open(); open {
		_, _ = c.recordStopWith(lease)
	}
	if lease != nil {
		lease.Release()
	}
	c.rec.Close()
	c.mu.Lock()
	c.lease = nil
	c.mu.Unlock()
}

// Registry maps (agentId, ref) → connection, resolves handles and runs the idle sweeper.
type Registry struct {
	Pool         *pool.Pool
	NewRecording func(ref, connID string) Recording
	// BindFrames lets the recording point its screenshot source at the lease's RFB socket.
	BindFrames  func(rec Recording, rfbSock string)
	IdleTimeout time.Duration
	Now         func() time.Time

	mu    sync.Mutex
	conns map[Key]*Connection
}

func NewRegistry(p *pool.Pool, newRec func(ref, connID string) Recording, idle time.Duration) *Registry {
	return &Registry{Pool: p, NewRecording: newRec, IdleTimeout: idle, Now: time.Now, conns: map[Key]*Connection{}}
}

// Open returns the live connection for (agentId, ref), leasing a workspace on first sight. When
// the pool is full it frees one lease of the same agentId that is not recording (the interviewer
// moved on to another subject); another interviewer's lease is never taken. Returns
// pool.ErrExhausted when nothing can be freed.
func (r *Registry) Open(agentID, ref string) (*Connection, error) {
	key := Key{AgentID: agentID, Ref: ref}
	r.mu.Lock()
	if c, ok := r.conns[key]; ok {
		r.mu.Unlock()
		c.Touch()
		return c, nil
	}
	r.mu.Unlock()

	lease, err := r.Pool.Lease()
	if errors.Is(err, pool.ErrExhausted) && r.evictOwn(agentID) {
		lease, err = r.Pool.Lease()
	}
	if err != nil {
		return nil, err
	}
	id := newID(8)
	rec := r.NewRecording(ref, id)
	if r.BindFrames != nil {
		r.BindFrames(rec, lease.RFBSock())
	}
	c := &Connection{ID: id, Key: key, handle: newID(16), lease: lease, rec: rec, lastSeen: r.Now()}

	r.mu.Lock()
	if existing, ok := r.conns[key]; ok { // lost a race: give the slot back
		r.mu.Unlock()
		c.Close()
		existing.Touch()
		return existing, nil
	}
	r.conns[key] = c
	r.mu.Unlock()
	return c, nil
}

// evictOwn closes the least recently seen connection of agentID that has no open recording.
func (r *Registry) evictOwn(agentID string) bool {
	r.mu.Lock()
	var victim *Connection
	var victimSeen time.Time
	for k, c := range r.conns {
		if k.AgentID != agentID {
			continue
		}
		if _, open := c.rec.Open(); open {
			continue
		}
		c.mu.Lock()
		seen := c.lastSeen
		c.mu.Unlock()
		if victim == nil || seen.Before(victimSeen) {
			victim, victimSeen = c, seen
		}
	}
	if victim != nil {
		delete(r.conns, victim.Key)
	}
	r.mu.Unlock()
	if victim == nil {
		return false
	}
	victim.Close()
	return true
}

// ByHandle resolves an app tool's handle (constant-time over the live handles).
func (r *Registry) ByHandle(h string) *Connection {
	r.mu.Lock()
	defer r.mu.Unlock()
	var found *Connection
	for _, c := range r.conns {
		if subtle.ConstantTimeCompare([]byte(c.handle), []byte(h)) == 1 {
			found = c
		}
	}
	return found
}

// ByID returns the live connection with this id (ticket redemption).
func (r *Registry) ByID(id string) *Connection {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.conns {
		if c.ID == id {
			return c
		}
	}
	return nil
}

// Sweep closes idle connections: no WS and no open recording for IdleTimeout (API.md §8).
func (r *Registry) Sweep() {
	now := r.Now()
	r.mu.Lock()
	var toClose []*Connection
	for k, c := range r.conns {
		_, recOpen := c.rec.Open()
		c.mu.Lock()
		idle := now.Sub(c.lastSeen) > r.IdleTimeout && c.wsClose == nil && !recOpen
		c.mu.Unlock()
		if idle {
			toClose = append(toClose, c)
			delete(r.conns, k)
		}
	}
	r.mu.Unlock()
	for _, c := range toClose {
		c.Close()
	}
}

func (r *Registry) Count() int { r.mu.Lock(); defer r.mu.Unlock(); return len(r.conns) }

func newID(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
