// Package machine starts and stops the containers that hold a browser, and talks to what runs in
// them: the page helper (machine/service.py) and Selkies. It knows nothing about who uses one.
package machine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
)

// Mode is how a machine runs its browser.
type Mode string

const (
	Headless Mode = "headless"
	Screen   Mode = "screen"
)

// Machine is a running container. Its secret opens both of its ports.
type Machine struct {
	ID     string
	Secret string
	Helper string // host:port of the page helper
	Screen string // host:port of Selkies; nothing answers there in headless mode
}

// Backend runs machines. It answers with network addresses only, so that a cluster can be one too.
type Backend interface {
	Start(ctx context.Context, name string, mode Mode) (*Machine, error)
	Stop(ctx context.Context, id string) error
	List(ctx context.Context) ([]string, error)
}

// Random is n random bytes in hex.
func Random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b) // never fails: crypto/rand ends the process instead
	return hex.EncodeToString(b)
}
