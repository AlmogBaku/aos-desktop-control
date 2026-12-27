// Package conntest holds a fake conn.Recording for tests of the packages above conn.
package conntest

import (
	"sync"
	"time"

	"github.com/AlmogBaku/aos-desktop/recorder/internal/pool"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/rfb"
)

const Session = "session-20260922-120000"

type Rec struct {
	mu      sync.Mutex
	open    bool
	Agent   string
	Intakes []pool.Record
	Stops   int
	Offset  int64
	Fed     int
	Closed  bool
}

func (f *Rec) Start(agentID, ref string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.open, f.Agent = true, agentID
	return Session, nil
}
func (f *Rec) Stop(off int64, caps []string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.open, f.Stops, f.Offset = false, f.Stops+1, off
	return Session, nil
}
func (f *Rec) Open() (string, bool)    { f.mu.Lock(); defer f.mu.Unlock(); return Session, f.open }
func (f *Rec) Intake(r pool.Record)    { f.mu.Lock(); f.Intakes = append(f.Intakes, r); f.mu.Unlock() }
func (f *Rec) IntakeCount() int        { f.mu.Lock(); defer f.mu.Unlock(); return len(f.Intakes) }
func (f *Rec) IsActive() bool          { f.mu.Lock(); defer f.mu.Unlock(); return f.open }
func (f *Rec) Feed(events []rfb.Event) { f.mu.Lock(); f.Fed += len(events); f.mu.Unlock() }
func (f *Rec) StartedAt() time.Time    { return time.Time{} }
func (f *Rec) Close()                  { f.mu.Lock(); f.Closed = true; f.mu.Unlock() }
