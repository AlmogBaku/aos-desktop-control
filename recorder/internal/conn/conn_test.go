package conn_test

import (
	"testing"
	"time"

	"github.com/AlmogBaku/aos-desktop/recorder/internal/conn"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/conn/conntest"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/pool"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/pool/pooltest"
)

func newReg(t *testing.T, slots int) (*conn.Registry, []*pooltest.Fake, map[string]*conntest.Rec) {
	var dirs []string
	var fakes []*pooltest.Fake
	for i := 0; i < slots; i++ {
		f := pooltest.Start(t, false)
		fakes = append(fakes, f)
		dirs = append(dirs, f.Dir)
	}
	recs := map[string]*conntest.Rec{}
	reg := conn.NewRegistry(pool.New(dirs), func(ref, id string) conn.Recording {
		r := &conntest.Rec{}
		recs[id] = r
		return r
	}, time.Hour)
	return reg, fakes, recs
}

func leases(fakes []*pooltest.Fake) int {
	n := 0
	for _, f := range fakes {
		for _, c := range f.CmdNames() {
			if c == "lease" {
				n++
			}
		}
	}
	return n
}

func TestOpenOncePerKeyAndExclusivity(t *testing.T) {
	reg, fakes, _ := newReg(t, 2)
	a1, err := reg.Open("int-a", "s-aaaa2222")
	if err != nil {
		t.Fatal(err)
	}
	a2, err := reg.Open("int-a", "s-aaaa2222")
	if err != nil || a2 != a1 || a2.Handle() != a1.Handle() {
		t.Fatal("same (agentId, ref) must return the same connection")
	}
	if leases(fakes) != 1 {
		t.Fatalf("expected one lease, saw %d", leases(fakes))
	}
	// the same ref under another interviewer is a different key → its own workspace
	b, err := reg.Open("int-b", "s-aaaa2222")
	if err != nil || b == a1 || b.Handle() == a1.Handle() || b.Lease() == a1.Lease() {
		t.Fatal("(agentId, ref) exclusivity broken")
	}
	if len(a1.Handle()) != 32 || a1.ID == "" {
		t.Fatalf("handle %q", a1.Handle())
	}
	if reg.ByHandle(a1.Handle()) != a1 || reg.ByHandle(b.Handle()) != b || reg.ByHandle("0123") != nil {
		t.Fatal("ByHandle")
	}
	if reg.ByID(a1.ID) != a1 || reg.ByID("nope") != nil {
		t.Fatal("ByID")
	}
}

func TestPoolFullEvictsOnlyOwnIdleLease(t *testing.T) {
	reg, _, _ := newReg(t, 1)
	a, err := reg.Open("int-a", "s-aaaa2222")
	if err != nil {
		t.Fatal(err)
	}
	// another interviewer never takes it
	if _, err := reg.Open("int-b", "s-bbbb3333"); err != pool.ErrExhausted {
		t.Fatalf("other agent evicted a lease: %v", err)
	}
	// recording → not evicted even for the same agent
	if _, err := a.RecordStart(); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Open("int-a", "s-cccc4444"); err != pool.ErrExhausted {
		t.Fatalf("recording lease evicted: %v", err)
	}
	if _, err := a.RecordStop(); err != nil {
		t.Fatal(err)
	}
	// idle, same agent, new ref → the old lease is freed and reused
	c, err := reg.Open("int-a", "s-cccc4444")
	if err != nil {
		t.Fatalf("same-agent eviction: %v", err)
	}
	if reg.ByHandle(a.Handle()) != nil || a.Lease() != nil || reg.Count() != 1 || c.Key.Ref != "s-cccc4444" {
		t.Fatal("evicted connection still reachable")
	}
}

func TestRecordIntakeAndStop(t *testing.T) {
	reg, fakes, recs := newReg(t, 1)
	c, _ := reg.Open("int-a", "s-aaaa2222")
	if _, err := c.RecordStart(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.RecordStart(); err == nil {
		t.Fatal("double start accepted")
	}
	fakes[0].Inject(t, map[string]any{"v": 1, "layer": "dom", "action": "click"})
	rec := recs[c.ID]
	deadline := time.Now().Add(2 * time.Second)
	for rec.IntakeCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if rec.IntakeCount() != 1 || rec.Agent != "int-a" {
		t.Fatal("intake did not deliver")
	}
	if _, err := c.RecordStop(); err != nil {
		t.Fatal(err)
	}
	if rec.Offset != 42 || rec.Stops != 1 {
		t.Fatalf("stop bookkeeping %d %d", rec.Offset, rec.Stops)
	}
	if _, err := c.RecordStop(); err == nil {
		t.Fatal("double stop accepted")
	}
}

func TestSweepClosesOnlyIdle(t *testing.T) {
	reg, fakes, recs := newReg(t, 1)
	base := time.Now()
	reg.Now = func() time.Time { return base }
	c, _ := reg.Open("int-a", "s-aaaa2222")
	later := func() { reg.Now = func() time.Time { return base.Add(2 * time.Hour) } }

	// live WS → kept
	closed := false
	gen, err := c.SetWSCloser(func() { closed = true })
	if err != nil {
		t.Fatal(err)
	}
	later()
	reg.Sweep()
	if reg.Count() != 1 {
		t.Fatal("connection with a live WS swept")
	}
	// a finished relay of an older socket must not detach the newer one
	gen2, _ := c.SetWSCloser(func() {})
	if !closed {
		t.Fatal("replaced WS not closed")
	}
	c.WSDone(gen)
	reg.Sweep()
	if reg.Count() != 1 {
		t.Fatal("stale WSDone detached the live socket")
	}
	c.WSDone(gen2)
	// open recording → kept
	if _, err := c.RecordStart(); err != nil {
		t.Fatal(err)
	}
	reg.Now = func() time.Time { return base }
	c.Touch()
	later()
	reg.Sweep()
	if reg.Count() != 1 {
		t.Fatal("recording connection swept")
	}
	_, _ = c.RecordStop()
	reg.Now = func() time.Time { return base.Add(5 * time.Hour) }
	reg.Sweep()
	if reg.Count() != 0 || !recs[c.ID].Closed {
		t.Fatal("idle connection not closed")
	}
	names := fakes[0].CmdNames()
	if names[len(names)-1] != "reset" {
		t.Fatalf("lease not released: %v", names)
	}
	if _, err := c.SetWSCloser(func() {}); err != conn.ErrClosed {
		t.Fatal("closed connection accepted a WS")
	}
}

func TestCloseAutoStopsRecording(t *testing.T) {
	reg, _, recs := newReg(t, 1)
	c, _ := reg.Open("int-a", "s-aaaa2222")
	if _, err := c.RecordStart(); err != nil {
		t.Fatal(err)
	}
	c.Close()
	if recs[c.ID].Stops != 1 || c.Lease() != nil {
		t.Fatal("close did not stop the recording and drop the lease")
	}
}
