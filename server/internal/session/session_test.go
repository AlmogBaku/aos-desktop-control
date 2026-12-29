package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/AlmogBaku/aos-desktop-control/server/internal/machine"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/machine/machinetest"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/recording"
)

var ctx = context.Background()

func manager(t *testing.T, b *machinetest.Backend, dir string, limit int) *Manager {
	t.Helper()
	log := zap.NewNop().Sugar()
	m, err := New(ctx, Options{
		Backend: b, Recordings: &recording.Store{Dir: filepath.Join(dir, "rec"), Log: log}, Dir: dir,
		Max: limit, Idle: 15 * time.Minute, Resume: 7 * 24 * time.Hour, Log: log,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close(ctx) })
	return m
}

func open(t *testing.T, m *Manager, owner, logins, url string) *Session {
	t.Helper()
	s, err := m.Create(owner, logins)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Open(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if url != "" {
		visit := func(ctx context.Context, m *machine.Machine) (map[string]any, error) {
			return m.Act(ctx, map[string]any{"action": "open", "url": url})
		}
		if _, _, err := s.Act(ctx, false, visit); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func read(ctx context.Context, m *machine.Machine) (map[string]any, error) {
	return m.Act(ctx, map[string]any{"action": "read"})
}

func TestOneLimitForEveryone(t *testing.T) {
	b := &machinetest.Backend{}
	m := manager(t, b, t.TempDir(), 2)
	open(t, m, "a", "", "https://one.test/")
	if _, err := m.Guest("i", "s-aaaaaaaa").Open(ctx, machine.Screen); err != nil {
		t.Fatal(err)
	}
	third, _ := m.Create("b", "")
	if _, err := third.Open(ctx, ""); !errors.Is(err, ErrFull) {
		t.Fatalf("third: %v, want ErrFull", err)
	}
	m.Sweep(ctx, time.Now().Add(16*time.Minute))
	if b.Count() != 0 {
		t.Fatalf("%d containers after the idle time, want 0", b.Count())
	}
	if _, err := third.Open(ctx, ""); err != nil {
		t.Fatalf("after the others ended: %v", err)
	}
}

func TestABrowserThatStoppedByItselfCanOpenAgain(t *testing.T) {
	b := &machinetest.Backend{}
	m := manager(t, b, t.TempDir(), 1)
	s := open(t, m, "a", "", "https://form.test/")
	if err := s.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Take(ctx); err != nil {
		t.Fatal(err)
	}
	m.Sweep(ctx, time.Now())
	if s.Screen() == nil {
		t.Fatal("a sweep closed a browser that runs")
	}
	if err := b.Stop(ctx, s.Screen().ID); err != nil {
		t.Fatal(err)
	}
	m.Sweep(ctx, time.Now())
	if st := s.Status(); st.Mode != "" || st.Human {
		t.Fatalf("after it stopped: %+v, want closed", st)
	}
	if err := s.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	if got := b.Last().Started().URL; got != "https://form.test/" {
		t.Fatalf("it opened again at %q", got)
	}
}

func TestABrowserWaitsLongerForAPerson(t *testing.T) {
	b := &machinetest.Backend{}
	m := manager(t, b, t.TempDir(), 3)
	s := open(t, m, "a", "", "https://form.test/")
	if _, err := s.Open(ctx, machine.Screen); err != nil {
		t.Fatal(err)
	}
	after := func(d time.Duration, want int, when string) {
		t.Helper()
		m.Sweep(ctx, time.Now().Add(d))
		if b.Count() != want {
			t.Fatalf("%s, after %v: %d containers, want %d", when, d, b.Count(), want)
		}
	}
	s.Ask(ctx, "sign the form", false)
	after(3*time.Hour, 1, "asked")
	if err := s.Take(ctx); err != nil {
		t.Fatal(err)
	}
	after(3*time.Hour, 1, "in control")
	if err := s.HandBack(ctx); err != nil {
		t.Fatal(err)
	}
	after(16*time.Minute, 0, "handed back")

	if _, err := s.Open(ctx, machine.Screen); err != nil {
		t.Fatal(err)
	}
	s.Ask(ctx, "sign the form", false)
	after(5*time.Hour, 0, "asked")
}

func TestOneAgentCannotTakeEveryPlace(t *testing.T) {
	m := manager(t, &machinetest.Backend{}, t.TempDir(), 10)
	mine := make([]*Session, maxPerAgent+2)
	for i := range mine {
		mine[i], _ = m.Create("a", "")
	}
	errs := make(chan error)
	for _, s := range mine { // an agent sends its calls together
		go func() { _, err := s.Open(ctx, ""); errs <- err }()
	}
	refused := 0
	for range mine {
		if err := <-errs; errors.Is(err, ErrOwnFull) {
			refused++
		} else if err != nil {
			t.Fatal(err)
		}
	}
	if refused != 2 {
		t.Fatalf("%d refused, want 2", refused)
	}
	open(t, m, "b", "", "") // another agent still gets one

	var shut, running *Session
	for _, s := range mine {
		if s.Status().Mode == "" {
			shut = s
		} else {
			running = s
		}
	}
	if err := running.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := shut.Open(ctx, ""); err != nil {
		t.Fatalf("after one was closed: %v", err)
	}
	if err := running.Watch(ctx); err != nil {
		t.Fatalf("a person is held back by the agent's limit: %v", err)
	}
	if err := running.Take(ctx); err != nil {
		t.Fatal(err)
	}
	if err := running.Close(ctx); !errors.Is(err, ErrHuman) {
		t.Fatalf("closed under a person: %v", err)
	}
}

func TestNameOutlivesContainerAndServer(t *testing.T) {
	b, dir := &machinetest.Backend{}, t.TempDir()
	s := open(t, manager(t, b, dir, 2), "a", "", "https://one.test/page")
	left := b.Last().ID // the server ends without closing it
	m := manager(t, b, dir, 2)
	if ids, _ := b.List(ctx); len(ids) != 0 {
		t.Fatalf("container %s of the earlier run still runs", left)
	}
	again, err := m.Find("a", s.Name())
	if err != nil {
		t.Fatal(err)
	}
	out, restarted, err := again.Act(ctx, true, read)
	if err != nil || !restarted || out != nil {
		t.Fatalf("an action on the lost page: out=%v restarted=%v err=%v", out, restarted, err)
	}
	if got := b.Last().Started().URL; got != "https://one.test/page" {
		t.Errorf("opened again at %q", got)
	}
	if out, restarted, err = again.Act(ctx, true, read); err != nil || restarted || out == nil {
		t.Errorf("the next action: out=%v restarted=%v err=%v", out, restarted, err)
	}
	m.Sweep(ctx, time.Now().Add(time.Hour))
	m.Sweep(ctx, time.Now().Add(8*24*time.Hour))
	if _, err := m.Find("a", s.Name()); !errors.Is(err, ErrUnknown) {
		t.Errorf("after 8 days: %v, want ErrUnknown", err)
	}
}

func TestOnlyTheOwnerUsesAName(t *testing.T) {
	m := manager(t, &machinetest.Backend{}, t.TempDir(), 2)
	s := open(t, m, "a", "", "")
	guest := m.Guest("i", "s-aaaaaaaa")
	for _, x := range [][2]string{{"b", s.Name()}, {"a", "m-00000000"}, {"i", guest.Name()}, {"a", s.Handle()}} {
		if _, err := m.Find(x[0], x[1]); !errors.Is(err, ErrUnknown) {
			t.Errorf("%s asks for %s: %v, want ErrUnknown", x[0], x[1], err)
		}
	}
	if len(m.List("b")) != 0 || len(m.List("i")) != 0 {
		t.Error("another agent's or a guest's session is listed")
	}
}

func TestLoginsStayUnderTheirName(t *testing.T) {
	b, dir := &machinetest.Backend{}, t.TempDir()
	m := manager(t, b, dir, 4)
	cookie := func(name, value string) string {
		return `{"cookies":[{"name":"` + name + `","domain":"x.test","path":"/","value":"` + value + `"}],"origins":[]}`
	}
	open(t, m, "a", "", "")
	b.Last().LogIn(cookie("none", "1"))
	one := open(t, m, "a", "shopping", "")
	b.Last().LogIn(cookie("first", "1"))
	open(t, m, "a", "shopping", "")
	b.Last().LogIn(cookie("second", "1"))
	if _, err := one.Open(ctx, machine.Screen); err != nil {
		t.Fatal(err)
	}
	if got := string(b.Last().Started().Storage); !strings.Contains(got, "first") {
		t.Errorf("the screen started without the login: %s", got)
	}
	m.Sweep(ctx, time.Now().Add(time.Hour))

	for _, x := range []struct{ owner, logins, want string }{{"a", "shopping", "first second"}, {"a", "work", ""}, {"a", "", ""}, {"b", "shopping", ""}} {
		s := open(t, m, x.owner, x.logins, "")
		got := string(b.Last().Started().Storage)
		for _, c := range []string{"none", "first", "second"} {
			if strings.Contains(got, c) != strings.Contains(x.want, c) {
				t.Errorf("%s/%q starts with %s, want %q", x.owner, x.logins, got, x.want)
			}
		}
		s.Touch()
		m.Sweep(ctx, time.Now().Add(time.Hour))
	}
	files, _ := filepath.Glob(filepath.Join(dir, "logins", "*", "*"))
	for _, f := range files {
		if st, _ := os.Stat(f); st.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %v", f, st.Mode())
		}
	}
	if _, err := m.Create("a", "../b/shopping"); err == nil {
		t.Error("a path is taken as a name for logins")
	}
}

func TestPersonOrAgentNeverBoth(t *testing.T) {
	b := &machinetest.Backend{}
	m := manager(t, b, t.TempDir(), 2)
	s := open(t, m, "a", "", "https://one.test/")
	if err := s.Take(ctx); !errors.Is(err, ErrClosed) {
		t.Errorf("take without a screen: %v, want ErrClosed", err)
	}
	if _, err := s.Open(ctx, machine.Screen); err != nil {
		t.Fatal(err)
	}
	free := b.Last().Block()
	acted, taken := make(chan error, 1), make(chan error, 1)
	go func() { _, _, err := s.Act(ctx, false, read); acted <- err }()
	for len(b.Last().Acts()) == 0 {
		time.Sleep(time.Millisecond)
	}
	headless := make(chan error, 1)
	go func() { taken <- s.Take(ctx) }()
	for !s.Wanted() {
		time.Sleep(time.Millisecond)
	}
	go func() { _, err := s.Open(ctx, machine.Headless); headless <- err }()
	select {
	case <-taken:
		t.Fatal("the person got control while the agent's action still ran")
	case <-time.After(20 * time.Millisecond):
	}
	if s.Status().Human {
		t.Error("the person's input passes while the agent's action still runs")
	}
	free()
	if err := <-acted; !errors.Is(err, ErrHuman) {
		t.Errorf("the action that was running: %v, want ErrHuman", err)
	}
	if err := <-taken; err != nil {
		t.Error(err)
	}
	if err := <-headless; !errors.Is(err, ErrHuman) || s.Screen() == nil {
		t.Errorf("the agent closed the person's screen: %v", err)
	}
	if _, _, err := s.Act(ctx, false, read); !errors.Is(err, ErrHuman) {
		t.Errorf("an action while a person has control: %v, want ErrHuman", err)
	}
	if err := s.HandBack(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Act(ctx, false, read); err != nil {
		t.Errorf("an action after hand back: %v", err)
	}
}

func TestToolbarOnlyToTeach(t *testing.T) {
	b, dir := &machinetest.Backend{}, t.TempDir()
	s := open(t, manager(t, b, dir, 2), "a", "", "https://one.test/page")
	show := func(s *Session) bool {
		if _, err := s.Open(ctx, machine.Screen); err != nil {
			t.Fatal(err)
		}
		return b.Last().Toolbar()
	}
	s.Ask(ctx, "Solve the CAPTCHA", false)
	if show(s) {
		t.Error("a takeover shows more than the page")
	}
	s.Ask(ctx, "Show me how", true)
	if !b.Last().Toolbar() {
		t.Error("the person who teaches has no toolbar")
	}
	again, err := manager(t, b, dir, 2).Find("a", s.Name())
	if err != nil {
		t.Fatal(err)
	}
	if !show(again) {
		t.Error("a new server forgot that the person teaches")
	}
}

func TestFilesMoveToTheScreenAndBack(t *testing.T) {
	m := manager(t, &machinetest.Backend{}, t.TempDir(), 1)
	s := open(t, m, "a", "", "https://a.test/")
	folder, err := s.Folder()
	if err != nil {
		t.Fatal(err)
	}
	if err := folder.PutFile(ctx, "a b.pdf", strings.NewReader("bytes"), 5); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []machine.Mode{machine.Screen, machine.Headless} {
		if _, err := s.Open(ctx, mode); err != nil {
			t.Fatal(err)
		}
	}
	if folder, err = s.Folder(); err != nil {
		t.Fatal(err)
	}
	list, err := folder.Files(ctx)
	if err != nil || len(list) != 1 || list[0] != (machine.File{Name: "a b.pdf", Size: 5}) {
		t.Errorf("the folder has %v, %v", list, err)
	}
	if left, _ := filepath.Glob(filepath.Join(m.Dir, "moving", "*")); len(left) != 0 {
		t.Errorf("copies stay behind: %v", left)
	}
}
