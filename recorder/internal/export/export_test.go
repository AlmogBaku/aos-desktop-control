package export_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AlmogBaku/aos-desktop/recorder/internal/export"
)

// loadFixture reads the testdata/<name> directory and stitches its layers.
func loadFixture(t *testing.T, name string) (export.Inputs, export.Steps) {
	t.Helper()
	dir := filepath.Join("testdata", name)
	in, err := export.LoadInputs(dir)
	if err != nil {
		t.Fatalf("LoadInputs(%s): %v", name, err)
	}
	steps, err := export.Stitch(in)
	if err != nil {
		t.Fatalf("Stitch(%s): %v", name, err)
	}
	return in, steps
}

// ---- §6 step schema allowlist -----------------------------------------------

// stepAllowedKeys are the only keys permitted at the top level of a step object.
var stepAllowedKeys = map[string]bool{
	"v": true, "i": true, "t": true, "action": true,
	"x": true, "y": true, "button": true, "key": true, "len": true,
	"dom": true, "net": true, "frames": true, "narration": true,
}

// domAllowedKeys are the only keys permitted inside a dom object (matched or miss).
var domAllowedKeys = map[string]bool{
	"action": true, "page": true, "el": true,
	"x": true, "y": true, "button": true, "value_len": true,
	"kind": true, "option_index": true, "option_count": true,
	"checked": true, "key": true,
	"reason": true, // present only for miss steps
}

func TestStepSchemaAllowlist(t *testing.T) {
	_, steps := loadFixture(t, "happy")

	for _, s := range steps.Steps {
		b, err := json.Marshal(s)
		if err != nil {
			t.Fatalf("marshal step %d: %v", s.I, err)
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(b, &raw); err != nil {
			t.Fatalf("unmarshal step %d: %v", s.I, err)
		}
		for k := range raw {
			if !stepAllowedKeys[k] {
				t.Errorf("step %d has unexpected key %q", s.I, k)
			}
		}

		// Check dom keys.
		if domRaw, ok := raw["dom"]; ok && string(domRaw) != "null" {
			var domMap map[string]json.RawMessage
			if err := json.Unmarshal(domRaw, &domMap); err == nil {
				for k := range domMap {
					if !domAllowedKeys[k] {
						t.Errorf("step %d dom has unexpected key %q", s.I, k)
					}
				}
			}
		}
	}
}

// ---- Happy path tests -------------------------------------------------------

func TestHappyPath(t *testing.T) {
	in, steps := loadFixture(t, "happy")
	_ = in

	if len(steps.Steps) != 3 {
		t.Fatalf("want 3 steps, got %d", len(steps.Steps))
	}

	// Step 0: click, matched dom
	s0 := steps.Steps[0]
	if s0.Action != "click" {
		t.Errorf("step0.Action = %q, want click", s0.Action)
	}
	if s0.DOM == nil || s0.DOM.Reason != "" {
		t.Errorf("step0: expected matched dom, got %+v", s0.DOM)
	}
	if s0.DOM.El == nil || s0.DOM.El.Name != "Save order" {
		t.Errorf("step0.DOM.El.Name = %q, want Save order", s0.DOM.El.Name)
	}
	if len(s0.Net) != 1 {
		t.Errorf("step0.Net len = %d, want 1", len(s0.Net))
	}
	if len(s0.Narration) != 1 || s0.Narration[0].Text != "User clicked save" {
		t.Errorf("step0.Narration = %+v, want [{User clicked save}]", s0.Narration)
	}

	// Step 1: typed, matched dom (type record at t=2500 in burst window [1000,3000])
	s1 := steps.Steps[1]
	if s1.Action != "typed" {
		t.Errorf("step1.Action = %q, want typed", s1.Action)
	}
	if s1.DOM == nil || s1.DOM.Reason != "" {
		t.Errorf("step1: expected matched dom, got %+v", s1.DOM)
	}
	if s1.DOM.El == nil || s1.DOM.El.Name != "Customer name" {
		t.Errorf("step1.DOM.El.Name = %q, want Customer name", s1.DOM.El.Name)
	}

	// Step 2: key Enter, matched dom
	s2 := steps.Steps[2]
	if s2.Action != "key" {
		t.Errorf("step2.Action = %q, want key", s2.Action)
	}
	if s2.DOM == nil || s2.DOM.Reason != "" {
		t.Errorf("step2: expected matched dom, got %+v", s2.DOM)
	}
	if len(s2.Narration) != 1 || s2.Narration[0].Text != "User confirmed with Enter" {
		t.Errorf("step2.Narration = %+v", s2.Narration)
	}

	// Frames
	if s0.Frames.Before != "000000.png" {
		t.Errorf("step0.Frames.Before = %q, want 000000.png", s0.Frames.Before)
	}
	if s0.Frames.After != "000001.png" {
		t.Errorf("step0.Frames.After = %q, want 000001.png", s0.Frames.After)
	}

	// No unattributed
	if len(steps.Unattributed) != 0 {
		t.Errorf("want 0 unattributed, got %d", len(steps.Unattributed))
	}
}

// ---- DOM miss reason tests --------------------------------------------------

func TestOutsideBrowser(t *testing.T) {
	_, steps := loadFixture(t, "outside_browser")

	if len(steps.Steps) != 1 {
		t.Fatalf("want 1 step, got %d", len(steps.Steps))
	}
	s := steps.Steps[0]
	if s.DOM == nil || s.DOM.Reason != "outside-browser" {
		t.Errorf("want outside-browser, got %+v", s.DOM)
	}
}

func TestLatePairing(t *testing.T) {
	_, steps := loadFixture(t, "late")

	if len(steps.Steps) != 1 {
		t.Fatalf("want 1 step, got %d", len(steps.Steps))
	}
	s := steps.Steps[0]
	if s.DOM == nil || s.DOM.Reason != "late" {
		t.Errorf("want late, got %+v", s.DOM)
	}
}

// ---- No double pairing ------------------------------------------------------

func TestNoDOMPairTwice(t *testing.T) {
	_, steps := loadFixture(t, "no_double_pair")

	if len(steps.Steps) != 2 {
		t.Fatalf("want 2 steps, got %d", len(steps.Steps))
	}
	// Step 0 (t=1000) is nearest (|1020-1000|=20 < |1020-1050|=30) → gets the dom record.
	s0 := steps.Steps[0]
	if s0.DOM == nil || s0.DOM.Reason != "" {
		t.Errorf("step0 should have matched dom")
	}
	// Step 1 (t=1050) has no dom record left → miss.
	s1 := steps.Steps[1]
	if s1.DOM == nil || s1.DOM.Reason == "" {
		t.Errorf("step1 should have missed dom")
	}
}

// ---- Unattributed net -------------------------------------------------------

func TestUnattributedNet(t *testing.T) {
	_, steps := loadFixture(t, "unattr_net")

	// Two unattributed: one before the first step, one far after the last (> netTailWindow).
	if len(steps.Unattributed) != 2 {
		t.Errorf("want 2 unattributed, got %d", len(steps.Unattributed))
	}
	// The request fired within the tail window after the last step attaches to that step.
	last := steps.Steps[len(steps.Steps)-1]
	if len(last.Net) != 1 || last.Net[0].Req != "req-tail" {
		t.Errorf("tail request not attached to the last step: %+v", last.Net)
	}
	for _, s := range steps.Steps[:len(steps.Steps)-1] {
		if len(s.Net) != 0 {
			t.Errorf("step %d has unexpected net records", s.I)
		}
	}
}

// ---- Fence with backticks in name -------------------------------------------

func TestBacktickFence(t *testing.T) {
	in, steps := loadFixture(t, "backtick_fence")

	tl := export.RenderTimeline(in.Meta, steps, in.Transcript)

	// The name "Copy ``` code" has a run of 3 backticks, so the inline span must use a
	// computed fence of ≥ 4 backticks (D9): the raw run may appear only inside that span.
	if !strings.Contains(tl, "````Copy ``` code````") {
		t.Errorf("element name not wrapped in a 4-backtick span:\n%s", tl)
	}
	if strings.Contains(tl, "`Copy ``` code`") && !strings.Contains(tl, "````Copy ``` code````") {
		t.Errorf("element name wrapped in a single-backtick span")
	}
	for _, line := range strings.Split(tl, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") && strings.Contains(line, "Copy") {
			t.Errorf("element name opened a block fence: %q", line)
		}
	}

	// Ensure the timeline markdown has balanced fences: every fence opener has a closer.
	assertBalancedFences(t, tl)
}

// assertBalancedFences checks that every backtick-fence run (≥3 `s) that opens
// a block also closes. We use a simple line-scan approach.
func assertBalancedFences(t *testing.T, md string) {
	t.Helper()
	var openFence string
	for _, line := range strings.Split(md, "\n") {
		trimmed := strings.TrimSpace(line)
		if openFence == "" {
			// Check if this line starts a fence.
			if strings.HasPrefix(trimmed, "```") {
				// Count leading backticks.
				n := 0
				for _, c := range trimmed {
					if c == '`' {
						n++
					} else {
						break
					}
				}
				openFence = strings.Repeat("`", n)
			}
		} else {
			if trimmed == openFence {
				openFence = ""
			}
		}
	}
	if openFence != "" {
		t.Errorf("unclosed block fence %q in markdown", openFence)
	}
}

// ---- Narration heading stripping --------------------------------------------

func TestNarrationHeadingStripped(t *testing.T) {
	in, steps := loadFixture(t, "narr_heading")

	tl := export.RenderTimeline(in.Meta, steps, in.Transcript)

	if !strings.Contains(tl, "Heading line that should lose its hash") {
		t.Errorf("narration heading text not present")
	}
	// The leading "# " should be gone.
	if strings.Contains(tl, "# Heading line") {
		t.Errorf("narration heading '# ' was not stripped")
	}
	if strings.Contains(tl, "Normal line without hash") {
		// It should be present untouched.
	}
}

// ---- Empty inputs -----------------------------------------------------------

func TestEmptyInputs(t *testing.T) {
	in, steps := loadFixture(t, "empty")

	tl := export.RenderTimeline(in.Meta, steps, in.Transcript)

	if !strings.HasPrefix(tl, "# Recording") {
		t.Errorf("timeline should start with # Recording header, got: %q", tl[:min(50, len(tl))])
	}
	if len(steps.Steps) != 0 {
		t.Errorf("want 0 steps, got %d", len(steps.Steps))
	}
}

// ---- Timeline rendering tests -----------------------------------------------

func TestTimelineHappyRender(t *testing.T) {
	in, steps := loadFixture(t, "happy")

	tl := export.RenderTimeline(in.Meta, steps, in.Transcript)

	// Header
	if !strings.Contains(tl, "# Recording session-20260101-120000") {
		t.Errorf("missing header in timeline:\n%s", tl)
	}
	// Step 0: click line
	if !strings.Contains(tl, "click") {
		t.Errorf("missing click in timeline")
	}
	// Step 1: type line with char count
	if !strings.Contains(tl, "type 12 chars") {
		t.Errorf("missing type line in timeline")
	}
	// Step 2: key line
	if !strings.Contains(tl, "key") {
		t.Errorf("missing key in timeline")
	}
	// Net entry: POST method should appear somewhere
	if !strings.Contains(tl, "POST") {
		t.Errorf("missing POST in timeline")
	}
	// Narration section
	if !strings.Contains(tl, "## Narration") {
		t.Errorf("missing Narration section")
	}
}

func TestTimelineUnattributedSection(t *testing.T) {
	in, steps := loadFixture(t, "unattr_net")

	tl := export.RenderTimeline(in.Meta, steps, in.Transcript)

	if !strings.Contains(tl, "## Unattributed requests") {
		t.Errorf("missing Unattributed requests section")
	}
}

// ---- Steps.jsonl serialisation test ----------------------------------------

func TestStepsJSONLSerialization(t *testing.T) {
	_, steps := loadFixture(t, "happy")

	// Serialize each step and re-parse to check no extra fields.
	for _, s := range steps.Steps {
		b, err := json.Marshal(s)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(b, &raw); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		// v must be 1
		var v int
		_ = json.Unmarshal(raw["v"], &v)
		if v != 1 {
			t.Errorf("step v = %d, want 1", v)
		}
		// net must be present and be an array
		netRaw := raw["net"]
		if netRaw == nil {
			t.Errorf("step %d has no net field", s.I)
		}
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// ---- Stitch produces empty net/narration slices (not null) ------------------

func TestNoNullSlices(t *testing.T) {
	_, steps := loadFixture(t, "happy")
	for _, s := range steps.Steps {
		b, _ := json.Marshal(s)
		// net:null would appear as "null" in JSON
		if strings.Contains(string(b), `"net":null`) {
			t.Errorf("step %d has net:null, want []", s.I)
		}
		if strings.Contains(string(b), `"narration":null`) {
			t.Errorf("step %d has narration:null, want []", s.I)
		}
	}
}

// ---- Export integration: read fixture dir, stitch, write steps.jsonl --------

func TestWriteStepsJSONL(t *testing.T) {
	in, steps := loadFixture(t, "happy")
	_ = in

	tmp := t.TempDir()
	outPath := filepath.Join(tmp, "steps.jsonl")
	f, err := os.Create(outPath)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	enc := json.NewEncoder(f)
	for _, s := range steps.Steps {
		if err := enc.Encode(s); err != nil {
			t.Fatalf("encode step %d: %v", s.I, err)
		}
	}
	if len(steps.Unattributed) > 0 {
		unattr := export.Step{
			V:      1,
			I:      -1,
			Action: "unattributed",
			Net:    steps.Unattributed,
		}
		if unattr.Net == nil {
			unattr.Net = []export.NetRecord{}
		}
		if err := enc.Encode(unattr); err != nil {
			t.Fatalf("encode unattributed: %v", err)
		}
	}
	_ = f.Close()

	// Verify the file is valid JSONL.
	content, _ := os.ReadFile(outPath)
	lines := strings.Split(strings.TrimSpace(string(content)), "\n")
	if len(lines) != 3 {
		t.Errorf("want 3 lines in steps.jsonl, got %d", len(lines))
	}
}

func TestTimelineTypedFieldKinds(t *testing.T) {
	n := 18
	steps := export.Steps{Steps: []export.Step{
		{I: 0, T: 1000, Action: "typed", DOM: &export.StepDOM{Action: "type", ValueLen: &n,
			El: &export.DOMEl{Role: "textbox", Name: "Email", Type: "email"}}},
		{I: 1, T: 2000, Action: "typed", DOM: &export.StepDOM{Action: "type",
			El: &export.DOMEl{Role: "textbox", Name: "Password", Type: "password", Sensitive: true}}},
	}}
	tl := export.RenderTimeline(export.Meta{Session: "session-20260101-120000"}, steps, nil)
	for _, want := range []string{
		"type 18 chars into `textbox` `Email` (`email` field)",
		"type into `textbox` `Password` (`password` field, secret, value not recorded)",
	} {
		if !strings.Contains(tl, want) {
			t.Errorf("missing %q in\n%s", want, tl)
		}
	}
	if strings.Contains(tl, "0 chars into `textbox` `Password`") {
		t.Errorf("secret field rendered as a char count:\n%s", tl)
	}
}

func TestSecretFieldKeepsNoLength(t *testing.T) {
	in, steps := loadFixture(t, "secret_field")
	if len(steps.Steps) != 1 || steps.Steps[0].DOM == nil || steps.Steps[0].DOM.El == nil || !steps.Steps[0].DOM.El.Sensitive {
		t.Fatalf("want one step paired with the secret field, got %+v", steps.Steps)
	}
	if steps.Steps[0].Len != nil {
		t.Errorf("secret field step kept the keyboard length %d", *steps.Steps[0].Len)
	}
	tl := export.RenderTimeline(in.Meta, steps, in.Transcript)
	if !strings.Contains(tl, "secret, value not recorded") || strings.Contains(tl, "9 chars") {
		t.Errorf("timeline:\n%s", tl)
	}
}

func TestRunDropsSecretLengthFromEvents(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join("testdata", "secret_field")
	ents, _ := os.ReadDir(src)
	for _, e := range ents {
		b, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, e.Name()), b, 0o640); err != nil {
			t.Fatal(err)
		}
	}
	if err := export.Run(dir); err != nil {
		t.Fatal(err)
	}
	ev, _ := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	st, _ := os.ReadFile(filepath.Join(dir, "steps.jsonl"))
	if strings.Contains(string(ev), `"len"`) || strings.Contains(string(st), `"len"`) {
		t.Errorf("secret length kept:\nevents: %s\nsteps: %s", ev, st)
	}
	if !strings.Contains(string(ev), `"typed"`) {
		t.Errorf("typed event lost: %s", ev)
	}
}
