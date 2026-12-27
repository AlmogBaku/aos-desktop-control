package recording

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"

	"github.com/AlmogBaku/aos-desktop/recorder/internal/config"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/rfb"
)

// RecState is the recording lifecycle state.
type RecState string

const (
	// StateIdle means no recording is in progress.
	StateIdle RecState = "idle"
	// StateRecording means a session is actively capturing.
	StateRecording RecState = "recording"
	// StatePaused means a session exists but capture is suspended.
	StatePaused RecState = "paused"
)

const recorderVersion = "1.0"

// meta is the on-disk meta.json (API.md §5).
type meta struct {
	SchemaVersion int      `json:"schema_version"`
	SessionID     string   `json:"session"`
	Ref           string   `json:"ref"`
	AgentID       string   `json:"agentId"`
	Conn          string   `json:"conn"`
	StartedAt     string   `json:"started_at"`
	EndedAt       string   `json:"ended_at,omitempty"`
	Geometry      [2]int   `json:"geometry"`
	ClockOffsetMs int64    `json:"clock_offset_ms"`
	Layers        []string `json:"layers"`
	CapsHit       []string `json:"caps_hit"`
	Name          string   `json:"name,omitempty"`
	Notes         string   `json:"notes,omitempty"`
	// open is an internal marker (true while recording is unfinalized).
	Open bool `json:"open,omitempty"`
}

// Recorder owns one recording session at a time (1:1 workspace binding). It is
// the single source of recording: it consumes framer events via the tap, drives
// the text reconstructor, grabs keyframes from the FrameSource, writes
// events.jsonl + meta.json + frames/, and on stop builds the timeline.
//
// Concurrency: all state transitions and event writes go through mu. The tap
// pump (proxy.go) calls Feed from one goroutine; the control plane calls
// Start/Pause/Stop/SetMeta from HTTP handlers; both serialize on mu.
type Recorder struct {
	cfg    config.Config
	frames *FrameSource
	log    *zap.SugaredLogger

	// active is a lock-free mirror of "state == recording", read by the relay's
	// tap on every chunk. Keeping it off r.mu means a slow keyframe grab can
	// never stall the live relay's IsActive() check.
	active atomic.Bool

	mu    sync.Mutex
	state RecState
	sess  *session

	// per-connection identity (set by NewLeaseRecorder); recordings live under RecordingsDir/<ref>/
	ref, connID string
	intakeCount int
	// Exporter runs at stop on the finished directory (steps.jsonl + timeline.md); nil = skip.
	Exporter func(dir string) error
}

// session is the mutable per-recording state.
type session struct {
	id        string
	dir       string
	framesDir string

	meta meta

	eventsFile *os.File
	layerFiles map[string]*os.File // dom, net, nav
	recon      *rfb.Reconstructor

	startMono time.Time
	frameSeq  int

	// pausedAccum is total time spent paused; subtracted so timestamps reflect
	// active recording time. pauseStart marks the current pause's start.
	pausedAccum time.Duration
	pauseStart  time.Time

	// Keyframe grabs run on a dedicated worker goroutine so a slow workspace
	// never blocks r.mu. grabWG tracks in-flight grabs so Stop can wait for them.
	grabWG sync.WaitGroup
}

// NewRecorder builds a recorder. frames may be shared with the /desktop/screenshot
// path. A nil logger is replaced with a no-op.
func NewRecorder(cfg config.Config, frames *FrameSource, logger *zap.SugaredLogger) *Recorder {
	if logger == nil {
		logger = zap.NewNop().Sugar()
	}
	return &Recorder{cfg: cfg, frames: frames, log: logger, state: StateIdle}
}

// --- state queries ---------------------------------------------------------

// Status is the snapshot returned by GET /desktop/record/status.
type Status struct {
	State     RecState `json:"state"`
	SessionID string   `json:"session_id,omitempty"`
	Name      string   `json:"name,omitempty"`
	Notes     string   `json:"notes,omitempty"`
	ElapsedMs int64    `json:"elapsed"`
}

// Status returns a snapshot of the current recording state.
func (r *Recorder) Status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := Status{State: r.state}
	if r.sess != nil {
		s.SessionID = r.sess.id
		s.Name = r.sess.meta.Name
		s.Notes = r.sess.meta.Notes
		s.ElapsedMs = r.elapsedMsLocked()
	}
	return s
}

// IsActive reports whether a recording is currently capturing (recording state,
// not paused). Lock-free atomic read — a slow keyframe grab holding r.mu must
// never stall the live relay.
func (r *Recorder) IsActive() bool {
	return r.active.Load()
}

// --- lifecycle -------------------------------------------------------------

// Start begins a new recording with an optional name. Returns the session id.
func (r *Recorder) start(name string) (string, string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state != StateIdle {
		return "", "", fmt.Errorf("already recording (state=%s)", r.state)
	}

	now := time.Now()
	base := r.cfg.RecordingsDir
	if r.ref != "" {
		base = filepath.Join(base, r.ref)
	}
	if err := os.MkdirAll(base, 0o750); err != nil {
		return "", "", fmt.Errorf("mkdir ref: %w", err)
	}
	// The session id is second-granular and pinned by the archiver wall; a stop/start inside one
	// second (or two connections of one ref) must not share a directory: Mkdir fails on an existing
	// one and the id moves to the next second (API.md §6).
	var id, dir string
	for i := 0; ; i++ {
		id = "session-" + now.Add(time.Duration(i)*time.Second).UTC().Format("20060102-150405")
		dir = filepath.Join(base, id)
		err := os.Mkdir(dir, 0o750)
		if err == nil {
			break
		}
		if !os.IsExist(err) || i >= 5 {
			return "", "", fmt.Errorf("mkdir session: %w", err)
		}
	}
	framesDir := filepath.Join(dir, "frames")
	// 0750 dirs, 0640 files (API.md §8: recordings are recorder:aos-desktop owned).
	if err := os.MkdirAll(framesDir, 0o750); err != nil {
		return "", "", fmt.Errorf("mkdir session: %w", err)
	}

	if name == "" {
		name = id
	}

	w, h := r.frameGeometry()
	sess := &session{
		id:        id,
		dir:       dir,
		framesDir: framesDir,
		startMono: now,
		meta: meta{
			SchemaVersion: 1,
			SessionID:     id,
			Ref:           r.ref,
			Conn:          r.connID,
			StartedAt:     now.UTC().Format(time.RFC3339Nano),
			Geometry:      [2]int{w, h},
			Layers:        []string{"input", "dom", "net", "nav"},
			CapsHit:       []string{},
			Name:          name,
			Open:          true,
		},
		layerFiles: map[string]*os.File{},
	}
	for _, layer := range []string{"dom", "net", "nav"} {
		f, err := os.OpenFile(filepath.Join(dir, layer+".jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
		if err != nil {
			return "", "", fmt.Errorf("open %s.jsonl: %w", layer, err)
		}
		sess.layerFiles[layer] = f
	}

	ef, err := os.OpenFile(filepath.Join(dir, "events.jsonl"),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
	if err != nil {
		return "", "", fmt.Errorf("open events.jsonl: %w", err)
	}
	sess.eventsFile = ef
	sess.recon = rfb.NewReconstructor(func(reason string) string {
		return r.grabKeyframeLocked(sess, reason)
	})

	r.sess = sess
	r.state = StateRecording
	r.active.Store(true)
	if err := r.writeMetaLocked(); err != nil {
		return "", "", err
	}

	// Initial "start" keyframe (bracketing screenshot). Capture runs async.
	r.grabKeyframeLocked(sess, "start")

	return id, name, nil
}

// Pause / Resume toggle the paused state. While paused, Feed drops events and
// no frames are grabbed; the timer freezes (elapsed excludes paused time).
func (r *Recorder) Pause() (RecState, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch r.state {
	case StateRecording:
		r.state = StatePaused
		r.active.Store(false)
		r.sess.pauseStart = time.Now()
	case StatePaused:
		r.state = StateRecording
		r.active.Store(true)
		r.sess.pausedAccum += time.Since(r.sess.pauseStart)
		r.sess.pauseStart = time.Time{}
	default:
		return r.state, errors.New("not recording")
	}
	return r.state, nil
}

// Stop finalizes the recording: flushes the open burst, grabs a stop keyframe,
// closes files, builds the timeline. Returns the timeline path.
func (r *Recorder) stop() (string, error) {
	r.mu.Lock()
	if r.state == StateIdle || r.sess == nil {
		r.mu.Unlock()
		return "", errors.New("not recording")
	}
	sess := r.sess
	// If paused, settle the accumulator.
	if r.state == StatePaused && !sess.pauseStart.IsZero() {
		sess.pausedAccum += time.Since(sess.pauseStart)
		sess.pauseStart = time.Time{}
	}

	r.active.Store(false)
	now := r.elapsedMsLocked()
	for _, e := range sess.recon.Finalize(now) {
		r.writeEventLocked(sess, e)
	}
	r.grabKeyframeLocked(sess, "stop")

	sess.meta.Open = false
	sess.meta.EndedAt = time.Now().UTC().Format(time.RFC3339Nano)
	_ = r.writeMetaLocked()
	dir := sess.dir
	r.state = StateIdle
	r.sess = nil
	r.mu.Unlock()

	// Wait for any in-flight async keyframe grabs to finish writing their PNGs
	// and events BEFORE closing the events file and building the timeline.
	sess.grabWG.Wait()

	r.mu.Lock()
	if sess.eventsFile != nil {
		_ = sess.eventsFile.Close()
	}
	for _, f := range sess.layerFiles {
		_ = f.Close()
	}
	r.mu.Unlock()

	// Export (steps.jsonl + timeline.md) — outside the lock; the exporter is contract code (§6).
	if r.Exporter != nil {
		if err := r.Exporter(dir); err != nil {
			r.log.Warnw("export failed", "error", err)
		}
	}
	return dir, nil
}

// SetMeta updates name and/or notes on the active session.
func (r *Recorder) SetMeta(name, notes *string) (string, string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sess == nil {
		return "", "", errors.New("no active recording")
	}
	if name != nil {
		n := *name
		if n == "" {
			n = r.sess.id
		}
		r.sess.meta.Name = n
	}
	if notes != nil {
		r.sess.meta.Notes = *notes
	}
	if err := r.writeMetaLocked(); err != nil {
		return "", "", err
	}
	return r.sess.meta.Name, r.sess.meta.Notes, nil
}

// --- the tap feed ----------------------------------------------------------

// Feed consumes framer events from the proxy tap. No-op unless actively recording.
func (r *Recorder) Feed(events []rfb.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state != StateRecording || r.sess == nil {
		return
	}
	now := r.elapsedMsLocked()
	for _, ev := range events {
		for _, out := range r.sess.recon.Push(ev, now) {
			r.writeEventLocked(r.sess, out)
		}
	}
}

// TickIdle flushes idle typing bursts; called from a periodic timer.
func (r *Recorder) TickIdle() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state != StateRecording || r.sess == nil {
		return
	}
	now := r.elapsedMsLocked()
	for _, out := range r.sess.recon.TickIdle(now) {
		r.writeEventLocked(r.sess, out)
	}
}

// --- internals (lock held) -------------------------------------------------

// elapsedMsLocked returns active-recording milliseconds, excluding paused time.
func (r *Recorder) elapsedMsLocked() int64 {
	if r.sess == nil {
		return 0
	}
	d := time.Since(r.sess.startMono) - r.sess.pausedAccum
	if r.state == StatePaused && !r.sess.pauseStart.IsZero() {
		d -= time.Since(r.sess.pauseStart)
	}
	if d < 0 {
		d = 0
	}
	return d.Milliseconds()
}

// inputKeys is the §5 allowlist for `key` records; printable keysyms only ever aggregate into typed.len.
var inputKeys = map[string]bool{"Enter": true, "Tab": true, "Escape": true, "Shift": true, "Control": true, "Alt": true, "Meta": true,
	"Backspace": true, "Delete": true, "ArrowUp": true, "ArrowDown": true, "ArrowLeft": true, "ArrowRight": true, "Home": true, "End": true, "PageUp": true, "PageDown": true,
	"F1": true, "F2": true, "F3": true, "F4": true, "F5": true, "F6": true, "F7": true, "F8": true, "F9": true, "F10": true, "F11": true, "F12": true}

// redactInput applies D9 at write time: typed text and clipboard become lengths; keys outside the
// allowlist are dropped (nil); nothing else changes shape.
func redactInput(e rfb.OutEvent) map[string]any {
	out := map[string]any{"v": 1, "t": e.T}
	switch e.Type {
	case "text":
		out["type"] = "typed"
		out["len"] = len([]rune(e.Text))
		if e.EndedBy != "" {
			out["ended_by"] = e.EndedBy
		}
		if e.Frame != "" {
			out["frame"] = e.Frame
		}
	case "clipboard":
		out["type"] = "clipboard"
		out["len"] = len([]rune(e.Text)) + len([]rune(e.Value)) // Selection is the buffer label, not content
	case "key":
		name := e.Key
		if name == "Return" || name == "KP_Enter" { // X keysym names → the §5 vocabulary
			name = "Enter"
		}
		if !inputKeys[name] {
			return nil
		}
		out["type"] = "key"
		out["key"] = name
	case "click":
		out["type"] = "click"
		out["button"], out["x"], out["y"] = e.Button, e.X, e.Y
		if e.Frame != "" {
			out["frame"] = e.Frame
		}
	case "screenshot", "screenshot_error":
		out["type"] = e.Type
		if e.Frame != "" {
			out["frame"] = e.Frame
		}
	default:
		return nil
	}
	return out
}

func (r *Recorder) writeEventLocked(s *session, e rfb.OutEvent) {
	red := redactInput(e)
	if red == nil {
		return
	}
	b, err := json.Marshal(red)
	if err != nil {
		return
	}
	if _, werr := s.eventsFile.Write(append(b, '\n')); werr != nil {
		r.log.Warnw("write event failed", "error", werr)
	}
}

// grabKeyframeLocked allocates a keyframe filename + emits the screenshot event
// synchronously, then captures + encodes the PNG asynchronously.
// Must be called with r.mu held.
func (r *Recorder) grabKeyframeLocked(s *session, reason string) string {
	name := fmt.Sprintf("%06d.png", s.frameSeq)
	s.frameSeq++
	r.writeRawEventLocked(s, map[string]any{
		"t": r.elapsedMsLocked(), "type": "screenshot", "frame": name, "reason": reason,
	})

	path := filepath.Join(s.framesDir, name)
	s.grabWG.Go(func() {
		img, err := r.frames.Capture()
		if err == nil {
			err = writePNG(path, img)
		}
		if err != nil {
			r.mu.Lock()
			r.writeRawEventLocked(s, map[string]any{
				"t": r.elapsedMsLocked(), "type": "screenshot_error",
				"frame": name, "error": err.Error(),
			})
			r.mu.Unlock()
			r.log.Warnw("keyframe capture failed", "frame", name, "reason", reason, "error", err)
		}
	})
	return name
}

// writePNG encodes img to path as lossless PNG with 0640 mode.
func writePNG(path string, img image.Image) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return err
	}
	enc := png.Encoder{CompressionLevel: png.DefaultCompression}
	if encErr := enc.Encode(f, img); encErr != nil {
		_ = f.Close()
		return encErr
	}
	return f.Close()
}

func (r *Recorder) writeRawEventLocked(s *session, ev map[string]any) {
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	if _, werr := s.eventsFile.Write(append(b, '\n')); werr != nil {
		r.log.Warnw("write raw event failed", "error", werr)
	}
}

func (r *Recorder) writeMetaLocked() error {
	b, err := json.MarshalIndent(r.sess.meta, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(r.sess.dir, "meta.json"), b, 0o640)
}

func (r *Recorder) frameGeometry() (int, int) {
	if r.frames != nil {
		if img, err := r.frames.Capture(); err == nil {
			b := img.Bounds()
			return b.Dx(), b.Dy()
		}
	}
	return r.cfg.FallbackWidth, r.cfg.FallbackHeight
}

// RecoverOrphans finalizes any sessions left open by a crash.
func (r *Recorder) RecoverOrphans() (int, error) {
	refs, err := os.ReadDir(r.cfg.RecordingsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	recovered := 0
	var dirs []string
	for _, ref := range refs {
		if !ref.IsDir() {
			continue
		}
		sessions, err := os.ReadDir(filepath.Join(r.cfg.RecordingsDir, ref.Name()))
		if err != nil {
			continue
		}
		for _, s := range sessions {
			if s.IsDir() {
				dirs = append(dirs, filepath.Join(r.cfg.RecordingsDir, ref.Name(), s.Name()))
			}
		}
	}
	for _, dir := range dirs {
		metaPath := filepath.Join(dir, "meta.json")
		b, err := os.ReadFile(metaPath)
		if err != nil {
			continue
		}
		var m meta
		if json.Unmarshal(b, &m) != nil || !m.Open {
			continue
		}
		m.Open = false
		m.EndedAt = time.Now().UTC().Format(time.RFC3339Nano)
		if nb, err := json.MarshalIndent(m, "", "  "); err == nil {
			_ = os.WriteFile(metaPath, nb, 0o640)
		}
		if r.Exporter != nil {
			_ = r.Exporter(dir)
		}
		recovered++
	}
	return recovered, nil
}
