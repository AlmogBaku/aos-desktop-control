// Package session gives a chat its browser. A session has a name that outlives its container: the
// container ends when nobody uses it, and the next use opens another one at the same address.
// Either the agent or a person has control, never both.
package session

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/AlmogBaku/aos-desktop-control/server/internal/machine"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/recording"
)

var (
	// ErrHuman is the one answer an agent gets while a person has control.
	ErrHuman = errors.New("a person has control of the browser: end your turn now, they will send a message when they hand it back")
	// ErrUnknown is also the answer for another agent's session.
	ErrUnknown  = errors.New("unknown name: desktop_list shows yours, and browser_open without a name opens a new one")
	ErrFull     = errors.New("every browser is in use: try again in a few minutes")
	ErrOwnFull  = fmt.Errorf("you have %d browsers open, the most for one agent: give the name of one you no longer need to open the next page in it, or close it with browser_close; desktop_list shows them", maxPerAgent)
	ErrNoScreen = errors.New("no screen is open: this browser runs without one, and browser_show opens it on a screen")
	ErrClosed   = errors.New("the browser is closed")
	errStopped  = errors.New("the browser stopped by itself: call again to open it at the last address")
)

// saved is what stays on disk when the container ends.
type saved struct {
	Name     string    `json:"name"`            // what the agent calls it
	Handle   string    `json:"handle"`          // what a person's view calls it; the agent's tools do not take it
	Files    string    `json:"files,omitempty"` // the key in the address of its folder; a guest's has none
	Owner    string    `json:"owner"`
	Ref      string    `json:"ref,omitempty"` // a guest's; then no agent tool reaches the session
	Logins   string    `json:"logins,omitempty"`
	URL      string    `json:"url,omitempty"`
	Shown    int       `json:"shown,omitempty"` // how many chat messages opened it for a person
	Teach    bool      `json:"teach,omitempty"` // the person wants to show how it is done
	LastUsed time.Time `json:"last_used"`
}

// Session is one name and, while it is in use, one container.
type Session struct {
	mgr *Manager
	log *zap.SugaredLogger

	gate chan struct{} // held by whoever changes the container or acts in it

	mu       sync.Mutex
	saved    saved
	m        *machine.Machine
	mode     machine.Mode
	starting bool
	human    bool
	taking   bool // a person waits for the agent's action to end
	reason   string
	rec      *recording.Recorder

	// Both belong to the holder of the gate.
	carry *machine.State // what the next container starts with, when a switch was cut short
	base  machine.State  // the saved logins as this session last read or wrote them
}

// Status is what a person's view shows.
type Status struct {
	Name     string
	Guest    bool
	Mode     machine.Mode // empty while no container runs
	Starting bool
	Human    bool
	Reason   string
	Teach    bool
	Recorder *recording.Recorder
	URL      string
	Logins   string
	Shown    int
	LastUsed time.Time
}

func (s *Session) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := Status{
		Name: s.saved.Name, Guest: s.saved.Ref != "", Starting: s.starting, Human: s.human, Reason: s.reason, Teach: s.saved.Teach,
		Recorder: s.rec, URL: s.saved.URL, Logins: s.saved.Logins, Shown: s.saved.Shown, LastUsed: s.saved.LastUsed,
	}
	if s.m != nil {
		st.Mode = s.mode
	}
	return st
}

// Name is what the agent calls the session; Handle is what a person's view calls it.
func (s *Session) Name() string   { return s.saved.Name }
func (s *Session) Handle() string { return s.saved.Handle }

// Show counts the chat messages that open the session for a person, and answers with this one's number.
func (s *Session) Show() int {
	s.mu.Lock()
	s.saved.Shown++
	n := s.saved.Shown
	s.mu.Unlock()
	s.keep()
	return n
}

// FilesKey is the secret part of the address of the browser's folder.
func (s *Session) FilesKey() string { return s.saved.Files }

// Folder is the running container, for a file that the agent puts in or takes out. It counts as use.
func (s *Session) Folder() (*machine.Machine, error) {
	if s.Wanted() {
		return nil, ErrHuman
	}
	m := s.current()
	if m == nil {
		return nil, ErrClosed
	}
	s.Touch()
	return m, nil
}

// Touch counts as use: the idle time starts again.
func (s *Session) Touch() {
	s.mu.Lock()
	s.saved.LastUsed = time.Now()
	s.mu.Unlock()
}

// Screen is the running container when it has a screen.
func (s *Session) Screen() *machine.Machine {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil || s.mode != machine.Screen {
		return nil
	}
	return s.m
}

func (s *Session) lock(ctx context.Context) (unlock func(), err error) {
	select {
	case s.gate <- struct{}{}:
		return func() { <-s.gate }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Wanted reports whether a person has control, or waits for the agent's action to end to get it.
func (s *Session) Wanted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.human || s.taking
}

// Open makes sure that a container runs in this mode, or in any mode when it is empty, on the page
// where the last one was. It reports whether the session had one before and lost it, and with it any typed text.
func (s *Session) Open(ctx context.Context, mode machine.Mode) (restarted bool, err error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return false, err
	}
	defer unlock()
	// Whoever hangs up does not leave a container half started.
	return s.run(context.WithoutCancel(ctx), mode, false)
}

// Watch opens the screen for a person, who is not held back by the agent's own limit.
func (s *Session) Watch(ctx context.Context) error {
	unlock, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	_, err = s.run(context.WithoutCancel(ctx), machine.Screen, true)
	return err
}

// Close ends the agent's browser now; its name opens it again at the same page.
func (s *Session) Close(ctx context.Context) error {
	unlock, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	if s.Wanted() {
		return ErrHuman
	}
	s.close(context.WithoutCancel(ctx))
	return nil
}

// run is called with the gate held.
func (s *Session) run(ctx context.Context, mode machine.Mode, person bool) (restarted bool, err error) {
	s.Touch()
	s.mu.Lock()
	old, oldMode, lost := s.m, s.mode, s.saved.URL != ""
	s.mu.Unlock()
	if old != nil && (mode == "" || mode == oldMode) {
		return false, nil
	}
	if old != nil && s.Wanted() { // the screen is theirs
		return false, ErrHuman
	}
	if mode == "" {
		mode = machine.Headless
	}
	if old == nil {
		if err := s.mgr.reserve(s, person); err != nil {
			return false, err
		}
	} else { // the new container takes the old one's place, with everything but the typed text
		if err := s.takeFiles(ctx, old); err != nil {
			s.log.Warnw("files were not copied", "error", err)
			return false, errors.New("the browser's files could not be moved to the new one, so it stays as it is: try again")
		}
		state, err := old.State(ctx)
		if err != nil {
			s.drop(ctx)
			return false, errStopped
		}
		s.carry, lost = &state, false
	}
	s.mu.Lock()
	s.starting = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.starting = false
		s.mu.Unlock()
	}()
	if old != nil {
		s.stop(ctx, old)
	}
	state, err := s.startState()
	if err != nil {
		s.mgr.release(s)
		return false, err
	}
	m, err := s.mgr.Backend.Start(ctx, s.saved.Name, mode)
	if err == nil {
		if err = m.Open(ctx, mode, state); err != nil {
			err = errors.Join(err, s.mgr.Backend.Stop(ctx, m.ID))
		}
	}
	if err != nil {
		s.mgr.release(s)
		s.log.Warnw("a browser did not start", "mode", mode, "error", err)
		return false, errors.New("the browser did not start: try again")
	}
	s.carry = nil
	s.giveFiles(ctx, m)
	s.mu.Lock()
	s.m, s.mode, s.saved.URL, s.saved.LastUsed = m, mode, state.URL, time.Now()
	s.mu.Unlock()
	s.keep()
	s.toolbar(ctx)
	s.log.Infow("browser started", "mode", mode, "restarted", lost)
	return lost, nil
}

func (s *Session) startState() (machine.State, error) {
	if s.carry != nil {
		return *s.carry, nil
	}
	var state machine.State
	if s.saved.Logins != "" {
		var err error
		if state, err = s.mgr.logins.load(s.saved.Owner, s.saved.Logins); err != nil {
			return state, err
		}
		s.base = state
	}
	s.mu.Lock()
	state.URL = s.saved.URL
	s.mu.Unlock()
	return state, nil
}

// Act runs one agent action. A session without a container gets one first; restarted then says that
// the typed text is lost, and an action that names something on the old page is not run.
func (s *Session) Act(ctx context.Context, needsPage bool, do func(context.Context, *machine.Machine) (map[string]any, error)) (out map[string]any, restarted bool, err error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return nil, false, err
	}
	defer unlock()
	if s.Wanted() {
		return nil, false, ErrHuman
	}
	// A caller that hangs up does not stop the browser, so the action keeps the gate until it ends.
	ctx = context.WithoutCancel(ctx)
	if restarted, err = s.run(ctx, "", false); err != nil || restarted && needsPage {
		return nil, restarted, err
	}
	out, err = do(ctx, s.m)
	if errors.Is(err, machine.ErrGone) {
		s.drop(ctx)
		return nil, false, errStopped
	}
	s.Touch()
	if s.Wanted() { // a person took over meanwhile: this result is not the agent's any more
		return nil, false, ErrHuman
	}
	if url, ok := out["url"].(string); ok && url != "" {
		s.mu.Lock()
		moved := s.saved.URL != url
		s.saved.URL = url
		s.mu.Unlock()
		if moved {
			s.keep()
		}
	}
	return out, restarted, err
}

// Ask keeps what the agent needs a person for, and whether they show how it is done; their view shows it.
func (s *Session) Ask(ctx context.Context, reason string, teach bool) {
	s.mu.Lock()
	s.reason, s.saved.Teach = reason, teach
	s.mu.Unlock()
	s.keep()
	s.toolbar(ctx)
}

// toolbar gives the browser its tabs and address bar when the person has to find their own way in it.
// Otherwise they see only the page.
func (s *Session) toolbar(ctx context.Context) {
	if m := s.Screen(); m != nil {
		st := s.Status()
		if err := m.Toolbar(ctx, st.Guest || st.Teach); err != nil {
			s.log.Warnw("the toolbar did not change", "error", err)
		}
	}
}

// Take gives control to the person once the agent's running action has ended, so nothing of the
// agent's follows the person's first input.
func (s *Session) Take(ctx context.Context) error {
	s.mu.Lock()
	s.taking = true
	s.mu.Unlock()
	unlock, err := s.lock(ctx)
	if err == nil {
		defer unlock()
		s.Touch()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.taking = false
	if err == nil && (s.m == nil || s.mode != machine.Screen) {
		err = ErrClosed
	}
	s.human = s.human || err == nil
	return err
}

// Back leaves the page for the one before it, for a person whose view shows no back button.
func (s *Session) Back(ctx context.Context) error {
	m := s.Screen()
	if m == nil {
		return ErrClosed
	}
	if !s.Status().Human {
		return errors.New("take control first")
	}
	return m.Back(ctx)
}

// HandBack returns control to the agent, and saves the logins the person may just have made.
func (s *Session) HandBack(ctx context.Context) error {
	if s.saved.Ref != "" {
		return errors.New("this desktop has no agent to hand it to")
	}
	unlock, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	s.mu.Lock()
	s.human, s.reason = false, ""
	m := s.m
	s.mu.Unlock()
	if m == nil {
		return nil
	}
	s.saveLogins(context.WithoutCancel(ctx), m)
	return nil
}

func (s *Session) saveLogins(ctx context.Context, m *machine.Machine) {
	var state machine.State
	var err error
	if s.saved.Logins == "" {
		state.URL, err = m.Address(ctx)
	} else {
		state, err = m.State(ctx)
	}
	if errors.Is(err, machine.ErrGone) {
		s.drop(ctx)
		return
	}
	if err != nil {
		s.log.Warnw("the browser's state was not read", "error", err)
		return
	}
	s.mu.Lock()
	if state.URL != "" {
		s.saved.URL = state.URL
	}
	s.mu.Unlock()
	if s.saved.Logins == "" {
		return
	}
	if err := s.mgr.logins.save(s.saved.Owner, s.saved.Logins, s.base, state); err != nil {
		s.log.Warnw("logins were not saved", "error", err)
		return
	}
	s.base = state
}

// close ends the container and keeps the name. It is called with the gate held.
func (s *Session) close(ctx context.Context) {
	m := s.current()
	if m == nil {
		return
	}
	s.saveLogins(ctx, m)
	if s.current() == nil { // it was gone already
		return
	}
	s.stop(ctx, m)
	s.mgr.release(s)
	s.keep()
	s.log.Infow("browser closed")
}

// drop forgets a container that no longer answers. It is called with the gate held.
func (s *Session) drop(ctx context.Context) {
	m := s.current()
	if m == nil {
		return
	}
	s.log.Warnw("a browser stopped by itself")
	s.stop(ctx, m)
	s.mgr.release(s)
	s.keep()
}

func (s *Session) stop(ctx context.Context, m *machine.Machine) {
	s.StopRecording()
	s.mu.Lock()
	s.m = nil
	s.human, s.reason = s.saved.Ref != "", "" // a guest's desktop is always the guest's
	s.mu.Unlock()
	if err := s.mgr.Backend.Stop(ctx, m.ID); err != nil {
		s.log.Warnw("a container stays", "error", err)
	}
}

func (s *Session) keep() {
	s.mu.Lock()
	rec := s.saved
	s.mu.Unlock()
	s.mgr.write(rec)
}

// Record starts a recording of what the person does.
func (s *Session) Record() (*recording.Recorder, error) {
	m := s.Screen()
	if m == nil {
		return nil, ErrClosed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rec != nil {
		return s.rec, nil
	}
	ref := s.saved.Ref
	if ref == "" {
		ref = s.saved.Name
	}
	rec, err := s.mgr.Recordings.Start(m, s.saved.Owner, ref)
	if err != nil {
		return nil, err
	}
	s.rec = rec
	return rec, nil
}

// StopRecording ends the open recording, if there is one, and returns it.
func (s *Session) StopRecording() *recording.Recorder {
	s.mu.Lock()
	rec := s.rec
	s.rec = nil
	s.mu.Unlock()
	if rec != nil {
		rec.Stop()
	}
	return rec
}

func (s *Session) current() *machine.Machine {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m
}
