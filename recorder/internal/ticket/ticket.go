// Package ticket holds the WebSocket tickets (M3/M4): one-time, ≤ 60 s, bound to one connection,
// ≤ 3 outstanding per connection, taken under one mutex. The ticket is the only credential on the
// public WebSocket (the MCP App's sandbox sends Origin: null). Callers never log a ticket.
package ticket

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"time"
)

const (
	TTL        = 60 * time.Second
	MaxPerConn = 3
	bytesLen   = 32
)

var (
	ErrTicket  = errors.New("ticket rejected")
	ErrTooMany = errors.New("too many outstanding tickets")
)

// BrowserSubject is what a ticket for an agent's browser is bound to: that browser and one viewer.
func BrowserSubject(browserID, viewer string) string { return "browser:" + browserID + ":" + viewer }

// CutBrowser reads a BrowserSubject back; ok is false for a desktop connection id.
func CutBrowser(subject string) (browserID, viewer string, ok bool) {
	rest, ok := strings.CutPrefix(subject, "browser:")
	if !ok {
		return "", "", false
	}
	return strings.Cut(rest, ":")
}

type entry struct {
	connID string
	exp    time.Time
}

type Tickets struct {
	Now func() time.Time
	mu  sync.Mutex
	m   map[string]entry
}

func New() *Tickets { return &Tickets{Now: time.Now, m: map[string]entry{}} }

// Issue mints a ticket for a connection. Fails when it already has MaxPerConn outstanding.
func (t *Tickets) Issue(connID string) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.Now()
	outstanding := 0
	for k, v := range t.m {
		if !now.Before(v.exp) {
			delete(t.m, k)
			continue
		}
		if v.connID == connID {
			outstanding++
		}
	}
	if outstanding >= MaxPerConn {
		return "", ErrTooMany
	}
	raw := make([]byte, bytesLen)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	id := base64.RawURLEncoding.EncodeToString(raw)
	t.m[id] = entry{connID: connID, exp: now.Add(TTL)}
	return id, nil
}

// Take consumes a ticket exactly once and returns its connection id; constant-time comparison
// over the stored ids.
func (t *Tickets) Take(id string) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.Now()
	for k, v := range t.m {
		if subtle.ConstantTimeCompare([]byte(k), []byte(id)) == 1 {
			delete(t.m, k)
			if now.After(v.exp) {
				return "", ErrTicket
			}
			return v.connID, nil
		}
	}
	return "", ErrTicket
}
