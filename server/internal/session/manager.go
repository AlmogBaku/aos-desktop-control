package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/AlmogBaku/aos-desktop-control/server/internal/machine"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/recording"
)

var loginsRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// Options are the manager's fixed settings.
type Options struct {
	Backend    machine.Backend
	Recordings *recording.Store
	Dir        string        // sessions/ and logins/ live here
	Max        int           // containers at once, for everyone together
	Idle       time.Duration // a container nobody uses for this long ends
	Resume     time.Duration // a name nobody uses for this long is forgotten
	Log        *zap.SugaredLogger
}

// Manager holds every session.
type Manager struct {
	Options
	logins loginStore

	mu       sync.Mutex
	sessions map[string]*Session // by name
	running  int
	agents   map[string]int // running, by the agent that owns them; guests' desktops are not in it
}

// New reads the names of earlier sessions and ends the containers an earlier run left.
func New(ctx context.Context, o Options) (*Manager, error) {
	m := &Manager{Options: o, logins: loginStore{dir: filepath.Join(o.Dir, "logins")}, sessions: map[string]*Session{}, agents: map[string]int{}}
	if err := os.RemoveAll(m.moving("")); err != nil {
		return nil, err
	}
	ids, err := o.Backend.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if err := o.Backend.Stop(ctx, id); err != nil {
			return nil, err
		}
	}
	files, err := filepath.Glob(filepath.Join(o.Dir, "sessions", "*.json"))
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		var rec saved
		b, err := os.ReadFile(f)
		if err == nil {
			err = json.Unmarshal(b, &rec)
		}
		if err != nil {
			return nil, fmt.Errorf("session %s: %w", f, err)
		}
		m.add(rec)
	}
	return m, nil
}

// add is called with mu held.
func (m *Manager) add(rec saved) *Session {
	if rec.Files == "" && rec.Ref == "" {
		rec.Files = machine.Random(16)
	}
	s := &Session{
		mgr: m, log: m.Log.With("session", rec.Name, "owner", rec.Owner), gate: make(chan struct{}, 1),
		saved: rec, human: rec.Ref != "",
	}
	m.sessions[rec.Name] = s
	return s
}

// Create makes a new session for an agent. It holds no container until it is opened.
func (m *Manager) Create(owner, logins string) (*Session, error) {
	if logins != "" && !loginsRe.MatchString(logins) {
		return nil, errors.New("logins must be a short name: small letters, digits and dashes")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.add(saved{Name: "m-" + machine.Random(4), Handle: machine.Random(16), Owner: owner, Logins: logins, LastUsed: time.Now()}), nil
}

// Find is an agent's own session.
func (m *Manager) Find(owner, name string) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[name]
	if s == nil || s.saved.Owner != owner || s.saved.Ref != "" {
		return nil, ErrUnknown
	}
	return s, nil
}

// Guest is the session of one guest (ref) of an interviewer; the same guest gets the same one.
func (m *Manager) Guest(owner, ref string) *Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.sessions {
		if s.saved.Owner == owner && s.saved.Ref == ref {
			return s
		}
	}
	return m.add(saved{Name: "g-" + machine.Random(4), Handle: machine.Random(16), Owner: owner, Ref: ref, LastUsed: time.Now()})
}

// Forget removes a session that never opened.
func (m *Manager) Forget(s *Session) {
	m.mu.Lock()
	delete(m.sessions, s.saved.Name)
	m.mu.Unlock()
}

// ByHandle finds the session of a person's view.
func (m *Manager) ByHandle(handle string) *Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.sessions {
		if s.saved.Handle == handle {
			return s
		}
	}
	return nil
}

// ByFiles finds the session whose folder has this key.
func (m *Manager) ByFiles(key string) *Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.sessions {
		if key != "" && s.saved.Files == key {
			return s
		}
	}
	return nil
}

// List is an agent's own sessions, the last used first.
func (m *Manager) List(owner string) []Status {
	m.mu.Lock()
	out := []Status{}
	for _, s := range m.sessions {
		if s.saved.Owner == owner && s.saved.Ref == "" {
			out = append(out, s.Status())
		}
	}
	m.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].LastUsed.After(out[j].LastUsed) })
	return out
}

// maxPerAgent keeps one chat from taking every place.
const maxPerAgent = 4

func (m *Manager) reserve(s *Session, person bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	agent := s.saved.Ref == ""
	if agent && !person && m.agents[s.saved.Owner] >= maxPerAgent {
		return ErrOwnFull
	}
	if m.running >= m.Max {
		return ErrFull
	}
	m.running++
	if agent {
		m.agents[s.saved.Owner]++
	}
	return nil
}

func (m *Manager) release(s *Session) {
	m.mu.Lock()
	m.running--
	if s.saved.Ref == "" {
		m.agents[s.saved.Owner]--
	}
	m.mu.Unlock()
}

func (m *Manager) file(name string) string { return filepath.Join(m.Dir, "sessions", name+".json") }

func (m *Manager) write(rec saved) {
	b, err := json.Marshal(rec)
	if err == nil {
		err = writeFile(m.file(rec.Name), b)
	}
	if err != nil {
		m.Log.Warnw("a session was not saved: its name ends with this run", "session", rec.Name, "error", err)
	}
}

// forPerson is how long a browser waits for a person: one who was asked to sign a form may be at lunch.
const forPerson = 4 * time.Hour

// idle is how long the session's container may be unused.
func (m *Manager) idle(st Status) time.Duration {
	if !st.Guest && (st.Human || st.Reason != "") {
		return max(m.Idle, forPerson)
	}
	return m.Idle
}

// Sweep ends the containers nobody uses, notices those that stopped by themselves, and forgets old names.
func (m *Manager) Sweep(ctx context.Context, now time.Time) {
	m.dropGone(ctx)
	var idle sync.WaitGroup
	for _, s := range m.all() {
		st := s.Status()
		unused := now.Sub(st.LastUsed)
		switch {
		case st.Mode != "" && unused > m.idle(st):
			idle.Go(func() {
				select {
				case s.gate <- struct{}{}:
					s.close(ctx)
					<-s.gate
				default: // busy, so not idle
				}
			})
		case st.Mode == "" && !st.Starting && unused > m.Resume:
			m.mu.Lock()
			delete(m.sessions, st.Name)
			m.mu.Unlock()
			if err := os.Remove(m.file(st.Name)); err != nil && !os.IsNotExist(err) {
				m.Log.Warnw("an old name stays on disk", "session", st.Name, "error", err)
			}
		}
	}
	idle.Wait()
}

// dropGone closes the sessions whose container is no longer there, so that the person's view can open it again.
func (m *Manager) dropGone(ctx context.Context) {
	had := map[*Session]*machine.Machine{} // before the list: a container that starts meanwhile is not in it
	for _, s := range m.all() {
		if c := s.current(); c != nil {
			had[s] = c
		}
	}
	if len(had) == 0 {
		return
	}
	ids, err := m.Backend.List(ctx)
	if err != nil {
		m.Log.Warnw("the containers were not checked", "error", err)
		return
	}
	for s, c := range had {
		if slices.Contains(ids, c.ID) {
			continue
		}
		select {
		case s.gate <- struct{}{}:
			if s.current() == c {
				s.drop(ctx)
			}
			<-s.gate
		default: // busy: the action itself finds out, or the next sweep does
		}
	}
}

// Close ends every container and keeps the names and logins.
func (m *Manager) Close(ctx context.Context) {
	var wg sync.WaitGroup
	for _, s := range m.all() {
		wg.Go(func() {
			unlock, err := s.lock(ctx)
			if err != nil {
				return
			}
			defer unlock()
			s.close(ctx)
		})
	}
	wg.Wait()
}

func (m *Manager) all() []*Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		out = append(out, s)
	}
	return out
}
