// Package live carries a view's two-way message stream inside MCP tool calls, so the picture and the
// person's input travel through the chat like any other app call: no socket, no address of its own.
// The view keeps one poll open; it answers as soon as there is something to show, or after Hold.
// Input goes in calls of its own. Messages are never logged.
package live

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	// Hold is how long a poll waits for something to show.
	Hold = 15 * time.Second
	// Idle is how long a stream lives without a poll: the view was closed, or the phone locked.
	Idle     = Hold + 30*time.Second
	maxQueue = 1 << 20

	// CodeReplaced tells a view that another one took its place; it must not come back by itself.
	CodeReplaced = 4001
)

var ErrClosed = errors.New("the view is closed")

// Stream is what a relay needs from a view; *Conn and *websocket.Conn both are one. Kinds are the
// WebSocket ones: websocket.TextMessage and websocket.BinaryMessage.
type Stream interface {
	ReadMessage() (kind int, data []byte, err error)
	WriteMessage(kind int, data []byte) error
	Close() error
}

type Message struct {
	Kind int
	Data []byte
}

// Conn is one view's stream. It outlives its calls, and ends with Close or without a poll for Idle.
type Conn struct {
	ID string

	latest bool // a new binary message replaces a waiting one: only the newest picture counts
	timer  *time.Timer

	mu      sync.Mutex
	changed chan struct{} // closed and replaced on every change
	in, out []Message
	inSize  int
	outSize int
	sent    []Message // the last answer, kept until the view confirms it
	seq     uint64    // number of the last answer
	lastIn  uint64    // number of the last input batch
	polls   uint64
	code    int // close code; 0 = open
}

func (c *Conn) bump() {
	close(c.changed)
	c.changed = make(chan struct{})
}

func size(msgs []Message) (n int) {
	for _, m := range msgs {
		n += len(m.Data)
	}
	return n
}

// WriteMessage queues a message for the view. It waits while the view is behind.
func (c *Conn) WriteMessage(kind int, data []byte) error {
	m := Message{kind, append([]byte(nil), data...)}
	for {
		c.mu.Lock()
		if c.code != 0 {
			c.mu.Unlock()
			return ErrClosed
		}
		if c.latest && kind == websocket.BinaryMessage {
			kept := c.out[:0]
			for _, o := range c.out {
				if o.Kind != kind {
					kept = append(kept, o)
				}
			}
			c.out = kept
			c.outSize = size(kept)
		}
		if c.latest || c.outSize < maxQueue {
			c.out = append(c.out, m)
			c.outSize += len(m.Data)
			c.bump()
			c.mu.Unlock()
			return nil
		}
		wait := c.changed
		c.mu.Unlock()
		<-wait
	}
}

// ReadMessage returns the person's next message.
func (c *Conn) ReadMessage() (int, []byte, error) {
	for {
		c.mu.Lock()
		if c.code != 0 {
			c.mu.Unlock()
			return 0, nil, ErrClosed
		}
		if len(c.in) > 0 {
			m := c.in[0]
			c.in = c.in[1:]
			c.inSize -= len(m.Data)
			c.mu.Unlock()
			return m.Kind, m.Data, nil
		}
		wait := c.changed
		c.mu.Unlock()
		<-wait
	}
}

func (c *Conn) Close() error { c.CloseWith(websocket.CloseAbnormalClosure); return nil }

// CloseWith ends the stream. The view still gets the code from its next poll.
func (c *Conn) CloseWith(code int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.code == 0 {
		c.code = code
		c.bump()
	}
}

// Send takes input batch n from the view. A repeated batch, after a lost answer, is not taken twice.
func (c *Conn) Send(n uint64, msgs []Message) error {
	c.timer.Reset(Idle)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.code != 0 {
		return ErrClosed
	}
	if n <= c.lastIn {
		return nil
	}
	if c.inSize+size(msgs) > maxQueue {
		return errors.New("too much input")
	}
	c.lastIn = n
	c.in = append(c.in, msgs...)
	c.inSize += size(msgs)
	c.bump()
	return nil
}

// Poll returns the messages after answer got, waiting for one up to hold. An answer the view did not
// confirm is given again. code is not 0 when the stream has ended. A newer poll ends an older one.
func (c *Conn) Poll(ctx context.Context, got uint64, hold time.Duration) (seq uint64, msgs []Message, code int) {
	c.timer.Reset(Idle)
	end := time.NewTimer(hold)
	defer end.Stop()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.polls++
	me := c.polls
	c.bump()
	if got < c.seq {
		return c.seq, c.sent, c.code
	}
	c.sent = nil
	for len(c.out) == 0 && c.code == 0 {
		wait := c.changed
		c.mu.Unlock()
		over := false
		select {
		case <-wait:
		case <-end.C:
			over = true
		case <-ctx.Done():
			over = true
		}
		c.mu.Lock()
		if over || c.polls != me {
			return c.seq, nil, 0
		}
	}
	if len(c.out) > 0 {
		c.seq++
		c.sent, c.out, c.outSize = c.out, nil, 0
		c.bump() // a waiting writer goes on
	}
	return c.seq, c.sent, c.code
}

// Set holds the open streams.
type Set struct {
	mu sync.Mutex
	m  map[string]*Conn
}

func NewSet() *Set { return &Set{m: map[string]*Conn{}} }

// Open starts a stream for one view of handle. latest is for a stream of whole pictures.
func (s *Set) Open(handle string, latest bool) *Conn {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // never fails (crypto/rand aborts the process instead)
	c := &Conn{ID: hex.EncodeToString(b), latest: latest, changed: make(chan struct{})}
	key := handle + c.ID
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[key] = c
	c.timer = time.AfterFunc(Idle, func() {
		_ = c.Close()
		s.mu.Lock()
		delete(s.m, key)
		s.mu.Unlock()
	})
	return c
}

// Get returns the stream with this id, only together with the handle it was opened for.
func (s *Set) Get(handle, id string) *Conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m[handle+id]
}
