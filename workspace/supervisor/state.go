// Package supervisor is the per-workspace program that owns the browser lifecycle and the
// capture gate (plan D7/D8, API.md §4). The recorder is authoritative for lease state; this
// mirror exists so the workspace refuses anything outside its state on its own too.
package supervisor

import (
	"errors"
	"regexp"
	"sync"
)

// WorkspaceState mirrors API.md §4: free → leased → resetting → free, or → broken.
type WorkspaceState string

const (
	Free      WorkspaceState = "free"
	Leased    WorkspaceState = "leased"
	Resetting WorkspaceState = "resetting"
	Broken    WorkspaceState = "broken"
)

// CaptureState is the capture gate: records are forwarded only while Recording.
type CaptureState string

const (
	Idle      CaptureState = "idle"
	Recording CaptureState = "recording"
)

var nonceRe = regexp.MustCompile(`^[a-z2-7]{26}$`)

// ResetReport is what the reset routine measured. API.md §4 fixes the predicate for `free`:
// every boolean true AND BrowserProcs == 0 AND ForeignFiles == 0.
type ResetReport struct {
	BrowserProcs     int  `json:"browser_procs"`
	ProfileWiped     bool `json:"profile_wiped"`
	HomeWiped        bool `json:"home_wiped"`
	TmpWiped         bool `json:"tmp_wiped"`
	ShmWiped         bool `json:"shm_wiped"`
	RunAosWiped      bool `json:"run_aos_wiped"`
	ClipboardCleared bool `json:"clipboard_cleared"`
	OpenboxRestarted bool `json:"openbox_restarted"`
	CaptureIdle      bool `json:"capture_idle"`
	ForeignFiles     int  `json:"foreign_files"`
	// EgressDenied: the workspace could reach neither the link-local metadata address nor its
	// default gateway (API.md §4/§8): the DOCKER-USER filter is in force. False → broken.
	EgressDenied bool `json:"egress_denied"`
}

// Clean is the §4 predicate. A report that fails it means broken, never free.
func (r ResetReport) Clean() bool {
	return r.BrowserProcs == 0 && r.ForeignFiles == 0 &&
		r.ProfileWiped && r.HomeWiped && r.TmpWiped && r.ShmWiped && r.RunAosWiped &&
		r.ClipboardCleared && r.OpenboxRestarted && r.CaptureIdle && r.EgressDenied
}

var (
	ErrState = errors.New("wrong state")
	ErrNonce = errors.New("bad nonce")
)

// Machine holds the workspace + capture state under one lock. It knows nothing about ref,
// session or the subject — only the lease nonce and the capture nonce (API.md §4).
type Machine struct {
	mu           sync.Mutex
	state        WorkspaceState
	capture      CaptureState
	leaseNonce   string
	captureNonce string
	t0           int64
}

func NewMachine() *Machine { return &Machine{state: Free, capture: Idle} }

func (m *Machine) Snapshot() (WorkspaceState, CaptureState, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state, m.capture, m.leaseNonce
}

// Lease is granted only from free.
func (m *Machine) Lease(nonce string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !nonceRe.MatchString(nonce) {
		return ErrNonce
	}
	if m.state != Free {
		return ErrState
	}
	m.state, m.leaseNonce = Leased, nonce
	return nil
}

// BeginReset moves to resetting from leased or broken-recovery attempts; capture is forced idle
// (API.md §4: reset implies record stop). Returns whether capture had to be stopped.
func (m *Machine) BeginReset() (stoppedCapture bool, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state != Leased && m.state != Free {
		return false, ErrState
	}
	stoppedCapture = m.capture == Recording
	m.capture, m.captureNonce, m.t0 = Idle, "", 0
	m.state = Resetting
	return stoppedCapture, nil
}

// FinishReset applies the §4 predicate: clean → free (lease cleared), otherwise broken.
func (m *Machine) FinishReset(report ResetReport) WorkspaceState {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state != Resetting {
		return m.state
	}
	m.leaseNonce = ""
	if report.Clean() {
		m.state = Free
	} else {
		m.state = Broken
	}
	return m.state
}

// RecordStart is accepted only when leased and idle, and only for the current lease's nonce
// space (the recorder issues a fresh capture nonce per recording; it must be well-formed).
func (m *Machine) RecordStart(nonce string, t0 int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !nonceRe.MatchString(nonce) || t0 <= 0 {
		return ErrNonce
	}
	if m.state != Leased || m.capture != Idle {
		return ErrState
	}
	m.capture, m.captureNonce, m.t0 = Recording, nonce, t0
	return nil
}

// RecordStop is idempotent; it never fails on a leased workspace.
func (m *Machine) RecordStop() (wasRecording bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	wasRecording = m.capture == Recording
	m.capture, m.captureNonce, m.t0 = Idle, "", 0
	return wasRecording
}

// AcceptRecord decides whether a record from the shim may be forwarded: only while recording
// and only with the active capture nonce (API.md §4). The nonce is stripped by the caller.
func (m *Machine) AcceptRecord(nonce string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.capture == Recording && nonce != "" && nonce == m.captureNonce
}

// CaptureNonce returns the active capture nonce and t0 (empty when idle).
func (m *Machine) CaptureNonce() (string, int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.capture != Recording {
		return "", 0
	}
	return m.captureNonce, m.t0
}

// T0 is the recording start (unix ms) the clock offset is measured against.
func (m *Machine) T0() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.t0
}
