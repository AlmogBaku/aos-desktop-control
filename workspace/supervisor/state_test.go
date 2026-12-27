package supervisor

import "testing"

const n1 = "abcdefghijklmnopqrstuvwxyz"
const n2 = "zyxwvutsrqponmlkjihgfedcba"

func cleanReport() ResetReport {
	return ResetReport{ProfileWiped: true, HomeWiped: true, TmpWiped: true, ShmWiped: true, RunAosWiped: true,
		ClipboardCleared: true, OpenboxRestarted: true, CaptureIdle: true, EgressDenied: true}
}

func TestLeaseOnlyFromFree(t *testing.T) {
	m := NewMachine()
	if err := m.Lease(n1); err != nil {
		t.Fatal(err)
	}
	if err := m.Lease(n2); err != ErrState {
		t.Fatalf("second lease: %v", err)
	}
	if err := NewMachine().Lease("bad nonce"); err != ErrNonce {
		t.Fatalf("bad nonce: %v", err)
	}
}

func TestRecordStartRequiresLeasedAndIdle(t *testing.T) {
	m := NewMachine()
	if err := m.RecordStart(n1, 1000); err != ErrState {
		t.Fatalf("free: %v", err)
	}
	_ = m.Lease(n1)
	if err := m.RecordStart(n2, 1000); err != nil {
		t.Fatal(err)
	}
	if err := m.RecordStart(n2, 1000); err != ErrState {
		t.Fatalf("double start: %v", err)
	}
	if !m.AcceptRecord(n2) || m.AcceptRecord(n1) || m.AcceptRecord("") {
		t.Fatal("nonce gate")
	}
	if !m.RecordStop() || m.RecordStop() {
		t.Fatal("stop idempotency")
	}
	if m.AcceptRecord(n2) {
		t.Fatal("records accepted while idle")
	}
}

func TestResetForcesCaptureIdleAndAppliesPredicate(t *testing.T) {
	m := NewMachine()
	_ = m.Lease(n1)
	_ = m.RecordStart(n2, 1000)
	stopped, err := m.BeginReset()
	if err != nil || !stopped {
		t.Fatalf("begin reset: %v %v", stopped, err)
	}
	if m.AcceptRecord(n2) {
		t.Fatal("capture must be idle during reset")
	}
	if got := m.FinishReset(cleanReport()); got != Free {
		t.Fatalf("clean report → %s", got)
	}
	// Lease after a failed reset → broken → refused (API.md §9 test).
	_ = m.Lease(n1)
	_, _ = m.BeginReset()
	dirty := cleanReport()
	dirty.ForeignFiles = 1
	if got := m.FinishReset(dirty); got != Broken {
		t.Fatalf("dirty report → %s", got)
	}
	if err := m.Lease(n2); err != ErrState {
		t.Fatalf("lease on broken: %v", err)
	}
	if err := m.RecordStart(n2, 1000); err != ErrState {
		t.Fatalf("record start on broken: %v", err)
	}
	bad := cleanReport()
	bad.BrowserProcs = 1
	if bad.Clean() {
		t.Fatal("browser_procs must be 0")
	}
}
