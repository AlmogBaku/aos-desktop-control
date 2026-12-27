package recording

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AlmogBaku/aos-desktop/recorder/internal/config"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/rfb"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/rfbtest"
)

// testConfig returns dev-default config with the given recordings dir and
// workspace address.
func testConfig(recDir, workspaceAddr string) config.Config {
	cfg := config.Defaults()
	cfg.RecordingsDir = recDir
	cfg.WorkspaceAddr = workspaceAddr
	return cfg
}

// newTestRecorder wires a recorder against a fake RFB server (for keyframes) and
// a recordings dir under t.TempDir().
func newTestRecorder(t *testing.T) (*Recorder, *rfbtest.FakeRFBServer, string) {
	t.Helper()
	srv := rfbtest.New(t, 1366, 768, [3]byte{40, 50, 60})
	t.Cleanup(srv.Close)
	recDir := t.TempDir()
	fs := NewFrameSource(srv.Addr())
	t.Cleanup(fs.Close)
	return NewRecorder(testConfig(recDir, srv.Addr()), fs, nil), srv, recDir
}

func readEvents(t *testing.T, dir string) []map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		t.Fatalf("read events: %v", err)
	}
	var out []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(string(b)), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("bad event line %q: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}

// typeText builds framer Events for a literal string (keysyms == characters).
func typeText(s string) []rfb.Event {
	var evs []rfb.Event
	for _, ch := range s {
		evs = append(evs, rfb.Event{Type: "key", Down: true, Sym: uint32(ch)})
	}
	return evs
}

func TestRecorderFullLifecycle(t *testing.T) {
	rec, _, recDir := newTestRecorder(t)

	id, name, err := rec.start("My Session")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if name != "My Session" {
		t.Fatalf("name = %q", name)
	}
	if !rec.IsActive() {
		t.Fatal("recorder should be active after Start")
	}

	// Type an email, then a tab (segments), then a click.
	rec.Feed(typeText("ada@example.com"))
	rec.Feed([]rfb.Event{{Type: "key", Down: true, Sym: 0xff09}}) // Tab
	rec.Feed([]rfb.Event{{Type: "pointer", Mask: 0x01, X: 100, Y: 200}})

	path, err := rec.stop()
	if err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if !strings.Contains(path, "session-") {
		t.Fatalf("stop should return the session dir, got %q", path)
	}

	dir := filepath.Join(recDir, id)
	// meta.json has the name and is no longer open.
	var m meta
	mb, _ := os.ReadFile(filepath.Join(dir, "meta.json"))
	json.Unmarshal(mb, &m)
	if m.Name != "My Session" {
		t.Errorf("meta.Name = %q", m.Name)
	}
	if m.Open {
		t.Errorf("meta.Open should be false after Stop")
	}
	if m.Geometry != [2]int{1366, 768} {
		t.Errorf("geometry = %v, want [1366 768]", m.Geometry)
	}

	// The typed email is recoverable from a text event despite on-screen dots.
	events := readEvents(t, dir)
	// D9: the typed address is recorded as a length only — never the text.
	if countTyped(events) != 1 || typedLen(events, 0) != len("ada@example.com") {
		t.Errorf("typed burst length missing: %+v", events)
	}
	for _, e := range events {
		if _, has := e["text"]; has {
			t.Errorf("typed text leaked: %+v", e)
		}
	}
	// A click event with a frame is present.
	if !hasClickWithFrame(events) {
		t.Errorf("click with keyframe missing")
	}
	// Keyframes exist on disk.
	frames, _ := os.ReadDir(filepath.Join(dir, "frames"))
	if len(frames) == 0 {
		t.Errorf("no keyframes written")
	}
	// meta.json carries the §5 fields.
	var mm meta
	mb2, _ := os.ReadFile(filepath.Join(dir, "meta.json"))
	if json.Unmarshal(mb2, &mm) != nil || mm.SchemaVersion != 1 || mm.Open || mm.EndedAt == "" || len(mm.Layers) != 4 {
		t.Errorf("meta.json shape: %+v", mm)
	}
	for _, layer := range []string{"dom", "net", "nav"} {
		if _, err := os.Stat(filepath.Join(dir, layer+".jsonl")); err != nil {
			t.Errorf("layer file %s missing", layer)
		}
	}
}

func TestRecorderPauseDropsEvents(t *testing.T) {
	rec, _, recDir := newTestRecorder(t)
	id, _, _ := rec.start("")

	rec.Feed(typeText("before"))
	rec.Feed([]rfb.Event{{Type: "key", Down: true, Sym: 0xff09}}) // Tab → flush "before"

	if _, err := rec.Pause(); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if rec.IsActive() {
		t.Fatal("paused recorder must not be active")
	}
	// These events are dropped while paused.
	rec.Feed(typeText("SECRET"))
	rec.Feed([]rfb.Event{{Type: "pointer", Mask: 0x01, X: 5, Y: 5}})

	if _, err := rec.Pause(); err != nil { // resume
		t.Fatalf("Resume: %v", err)
	}
	rec.Feed(typeText("after"))
	rec.stop()

	events := readEvents(t, filepath.Join(recDir, id))
	// D9: typed text is recorded as length only; a paused burst must not appear at all.
	if countTyped(events) != 2 {
		t.Errorf("expected exactly two typed bursts (before/after), got %d: %+v", countTyped(events), events)
	}
	for _, e := range events {
		if _, has := e["text"]; has {
			t.Errorf("typed text leaked into events.jsonl: %+v", e)
		}
	}
}

func TestRecorderDoubleStartRejected(t *testing.T) {
	rec, _, _ := newTestRecorder(t)
	if _, _, err := rec.start(""); err != nil {
		t.Fatalf("first Start: %v", err)
	}
	if _, _, err := rec.start(""); err == nil {
		t.Fatal("second Start should fail while recording")
	}
	rec.stop()
}

func TestRecorderMetaUpdate(t *testing.T) {
	rec, _, recDir := newTestRecorder(t)
	id, _, _ := rec.start("orig")
	notes := "patient lookup demo"
	newName := "renamed"
	gotName, gotNotes, err := rec.SetMeta(&newName, &notes)
	if err != nil {
		t.Fatalf("SetMeta: %v", err)
	}
	if gotName != "renamed" || gotNotes != notes {
		t.Errorf("SetMeta returned %q/%q", gotName, gotNotes)
	}
	rec.stop()

	var m meta
	mb, _ := os.ReadFile(filepath.Join(recDir, id, "meta.json"))
	json.Unmarshal(mb, &m)
	if m.Name != "renamed" || m.Notes != notes {
		t.Errorf("persisted meta = %q/%q", m.Name, m.Notes)
	}
}

// TestRecorderKeyframeFailureDoesNotBlockOrCorrupt drives the async-grab error
// path: the frame source points at a dead address so every Capture fails. The
// recording must still complete (Start/Feed/Stop all return), Stop must wait for
// the in-flight grab goroutines and close the events file without racing them
// (run under -race), and no keyframe PNGs are produced. This locks in the most
// delicate part of the lock-free/async rework.
func TestRecorderKeyframeFailureDoesNotBlockOrCorrupt(t *testing.T) {
	recDir := t.TempDir()
	// A frame source that can never connect (nothing listening on this port).
	fs := NewFrameSource("127.0.0.1:1") // port 1: connection refused
	t.Cleanup(fs.Close)
	rec := NewRecorder(testConfig(recDir, "127.0.0.1:1"), fs, nil)

	id, _, err := rec.start("fail")
	if err != nil {
		t.Fatalf("Start should succeed even if the start keyframe fails: %v", err)
	}
	rec.Feed(typeText("hello"))
	rec.Feed([]rfb.Event{{Type: "pointer", Mask: 0x01, X: 1, Y: 1}}) // click → grab attempt
	if _, err := rec.stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	// Recording artifacts exist; text is still captured despite failed frames.
	events := readEvents(t, filepath.Join(recDir, id))
	if countTyped(events) != 1 || typedLen(events, 0) != 5 {
		t.Errorf("typed burst (len 5) lost when keyframes failed: %+v", events)
	}
	// At least one screenshot_error was recorded.
	sawErr := false
	for _, e := range events {
		if e["type"] == "screenshot_error" {
			sawErr = true
		}
	}
	if !sawErr {
		t.Errorf("expected a screenshot_error event when capture fails")
	}
	// No PNGs were written (every capture failed).
	frames, _ := os.ReadDir(filepath.Join(recDir, id, "frames"))
	if len(frames) != 0 {
		t.Errorf("expected no keyframes, got %d", len(frames))
	}
}

// TestCrashRecovery writes an orphaned (open=true) session by hand, then asserts
// RecoverOrphans finalizes it: builds timeline.md and clears the marker.
func TestCrashRecovery(t *testing.T) {
	recDir := t.TempDir()
	id := filepath.Join("s-abcd2345", "session-crashed") // <ref>/<session> layout (D7)
	dir := filepath.Join(recDir, id, "frames")
	os.MkdirAll(dir, 0o750)
	mustWrite(t, filepath.Join(recDir, id, "meta.json"),
		`{"session_id":"`+id+`","geometry":[1366,768],"open":true}`)
	mustWrite(t, filepath.Join(recDir, id, "events.jsonl"),
		`{"type":"text","text":"recovered","ended_by":"idle","t":500}`+"\n")

	cfg := config.Defaults()
	cfg.RecordingsDir = recDir
	rec := NewRecorder(cfg, nil, nil)
	n, err := rec.RecoverOrphans()
	if err != nil {
		t.Fatalf("RecoverOrphans: %v", err)
	}
	if n != 1 {
		t.Fatalf("recovered %d, want 1", n)
	}
	// Marker cleared.
	var m meta
	mb, _ := os.ReadFile(filepath.Join(recDir, id, "meta.json"))
	json.Unmarshal(mb, &m)
	if m.Open {
		t.Error("open marker not cleared")
	}
	if m.EndedAt == "" {
		t.Error("ended_at not set on recovery")
	}
}

// --- helpers ---------------------------------------------------------------

func hasTextEvent(events []map[string]any, text string) bool {
	for _, e := range events {
		if e["type"] == "text" && e["text"] == text {
			return true
		}
	}
	return false
}

func hasClickWithFrame(events []map[string]any) bool {
	for _, e := range events {
		if e["type"] == "click" {
			if f, ok := e["frame"].(string); ok && f != "" {
				return true
			}
		}
	}
	return false
}

func countTyped(events []map[string]any) int {
	n := 0
	for _, e := range events {
		if e["type"] == "typed" {
			n++
		}
	}
	return n
}

func typedLen(events []map[string]any, i int) int {
	n := 0
	for _, e := range events {
		if e["type"] == "typed" {
			if n == i {
				l, _ := e["len"].(float64)
				return int(l)
			}
			n++
		}
	}
	return -1
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o640); err != nil {
		t.Fatal(err)
	}
}

func TestRecorderSessionsNeverShareADirectoryWithinOneSecond(t *testing.T) {
	rec, _, recDir := newTestRecorder(t)
	id1, _, err := rec.start("")
	if err != nil {
		t.Fatal(err)
	}
	rec.stop()
	id2, _, err := rec.start("")
	if err != nil {
		t.Fatal(err)
	}
	rec.stop()
	if id1 == id2 {
		t.Fatalf("two recordings share a session id: %s", id1)
	}
	for _, id := range []string{id1, id2} {
		if !strings.HasPrefix(id, "session-") {
			t.Fatalf("session id format: %s", id)
		}
		if _, err := os.Stat(filepath.Join(recDir, id, "meta.json")); err != nil {
			t.Fatalf("session %s has no meta.json: %v", id, err)
		}
	}
}
