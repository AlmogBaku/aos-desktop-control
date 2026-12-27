package rfb

import (
	"strings"
	"testing"
)

// driver feeds a sequence of framer Events to a reconstructor and collects all
// emitted OutEvents. now advances by 10ms per event unless overridden.
type rcStep struct {
	ev Event
	at int64 // ms; if 0, auto-advances
}

func runRecon(steps []rcStep, grab GrabFunc) []OutEvent {
	r := NewReconstructor(grab)
	var out []OutEvent
	var clock int64
	for _, s := range steps {
		clock += 10
		now := clock
		if s.at != 0 {
			now = s.at
			clock = s.at
		}
		out = append(out, r.Push(s.ev, now)...)
	}
	out = append(out, r.Finalize(clock+1)...)
	return out
}

func keys(syms ...uint32) []rcStep {
	var s []rcStep
	for _, sym := range syms {
		s = append(s, rcStep{ev: Event{Type: "key", Down: true, Sym: sym}})
	}
	return s
}

// textEvents returns only the "text" OutEvents (drops the raw "key" log).
func textEvents(evs []OutEvent) []OutEvent {
	var out []OutEvent
	for _, e := range evs {
		if e.Type == "text" {
			out = append(out, e)
		}
	}
	return out
}

func TestSimpleTypingFlushedByStop(t *testing.T) {
	// "hi" then stop.
	out := runRecon(keys('h', 'i'), nil)
	texts := textEvents(out)
	if len(texts) != 1 || texts[0].Text != "hi" || texts[0].EndedBy != "stop" {
		t.Fatalf("got %+v, want one text 'hi' ended_by stop", texts)
	}
}

func TestShiftedKeysymsAreLiteral(t *testing.T) {
	// noVNC sends the resolved character. '@' (0x40) and capital 'A' (0x41)
	// arrive directly — we must NOT re-apply shift.
	out := runRecon(keys('A', '@', 'b'), nil)
	texts := textEvents(out)
	if len(texts) != 1 || texts[0].Text != "A@b" {
		t.Fatalf("got %+v, want 'A@b'", texts)
	}
}

func TestTabSegmentsBursts(t *testing.T) {
	steps := append(keys('a', 'b'), rcStep{ev: Event{Type: "key", Down: true, Sym: xkTab}})
	steps = append(steps, keys('c', 'd')...)
	out := runRecon(steps, nil)
	texts := textEvents(out)
	if len(texts) != 2 {
		t.Fatalf("want 2 bursts, got %d: %+v", len(texts), texts)
	}
	if texts[0].Text != "ab" || texts[0].EndedBy != "Tab" {
		t.Fatalf("burst 0 = %+v, want 'ab'/Tab", texts[0])
	}
	if texts[1].Text != "cd" || texts[1].EndedBy != "stop" {
		t.Fatalf("burst 1 = %+v, want 'cd'/stop", texts[1])
	}
}

func TestReturnSegments(t *testing.T) {
	steps := append(keys('x'), rcStep{ev: Event{Type: "key", Down: true, Sym: xkReturn}})
	out := runRecon(steps, nil)
	texts := textEvents(out)
	if len(texts) != 1 || texts[0].EndedBy != "Return" {
		t.Fatalf("got %+v, want ended_by Return", texts)
	}
}

func TestBackSpaceDeletesLastChar(t *testing.T) {
	steps := append(keys('c', 'a', 't'),
		rcStep{ev: Event{Type: "key", Down: true, Sym: xkBackSpace}})
	steps = append(steps, keys('b')...)
	out := runRecon(steps, nil)
	texts := textEvents(out)
	if len(texts) != 1 || texts[0].Text != "cab" {
		t.Fatalf("got %+v, want 'cab'", texts)
	}
}

func TestCtrlChordNotTyped(t *testing.T) {
	// Ctrl down, 'v' (paste), Ctrl up — 'v' must not enter the burst.
	steps := []rcStep{
		{ev: Event{Type: "key", Down: true, Sym: xkControlL}},
		{ev: Event{Type: "key", Down: true, Sym: 'v'}},
		{ev: Event{Type: "key", Down: false, Sym: xkControlL}},
		{ev: Event{Type: "key", Down: true, Sym: 'k'}},
	}
	out := runRecon(steps, nil)
	texts := textEvents(out)
	if len(texts) != 1 || texts[0].Text != "k" {
		t.Fatalf("got %+v, want only 'k'", texts)
	}
}

func TestIdleFlush(t *testing.T) {
	// Type 'a' at t=100, 'b' at t=2000 (gap > 1500ms) → 'a' flushes by idle.
	steps := []rcStep{
		{ev: Event{Type: "key", Down: true, Sym: 'a'}, at: 100},
		{ev: Event{Type: "key", Down: true, Sym: 'b'}, at: 2000},
	}
	out := runRecon(steps, nil)
	texts := textEvents(out)
	if len(texts) != 2 {
		t.Fatalf("want 2 bursts (idle split), got %d: %+v", len(texts), texts)
	}
	if texts[0].Text != "a" || texts[0].EndedBy != "idle" {
		t.Fatalf("burst 0 = %+v, want 'a'/idle", texts[0])
	}
	if texts[1].Text != "b" {
		t.Fatalf("burst 1 = %+v, want 'b'", texts[1])
	}
}

func TestClickFlushesBurstAndGrabsFrame(t *testing.T) {
	var grabbed []string
	grab := func(reason string) string {
		grabbed = append(grabbed, reason)
		return reason + ".png"
	}
	steps := append(keys('h', 'i'),
		rcStep{ev: Event{Type: "pointer", Mask: 0x01, X: 50, Y: 60}})
	out := runRecon(steps, grab)

	var text, click *OutEvent
	for i := range out {
		switch out[i].Type {
		case "text":
			text = &out[i]
		case "click":
			click = &out[i]
		}
	}
	if text == nil || text.Text != "hi" || text.EndedBy != "click" {
		t.Fatalf("text = %+v, want 'hi'/click", text)
	}
	if text.Frame != "burst-start.png" {
		t.Fatalf("text.Frame = %q, want burst-start.png", text.Frame)
	}
	if click == nil || click.Button != 1 || click.X != 50 || click.Y != 60 {
		t.Fatalf("click = %+v", click)
	}
	if click.Frame != "click.png" {
		t.Fatalf("click.Frame = %q, want click.png", click.Frame)
	}
}

func TestPointerMoveAndReleaseAreNotClicks(t *testing.T) {
	steps := []rcStep{
		{ev: Event{Type: "pointer", Mask: 0x00, X: 1, Y: 1}}, // move
		{ev: Event{Type: "pointer", Mask: 0x01, X: 1, Y: 1}}, // press → click
		{ev: Event{Type: "pointer", Mask: 0x01, X: 1, Y: 1}}, // still held → no new click
		{ev: Event{Type: "pointer", Mask: 0x00, X: 1, Y: 1}}, // release → no click
	}
	out := runRecon(steps, nil)
	clicks := 0
	for _, e := range out {
		if e.Type == "click" {
			clicks++
		}
	}
	if clicks != 1 {
		t.Fatalf("want exactly 1 click, got %d", clicks)
	}
}

func TestClipboardEvent(t *testing.T) {
	out := runRecon([]rcStep{
		{ev: Event{Type: "cuttext", Text: "secret-token"}},
	}, nil)
	if len(out) != 1 || out[0].Type != "clipboard" || out[0].Value != "secret-token" {
		t.Fatalf("got %+v, want clipboard secret-token", out)
	}
}

func TestRawKeyLogEmitted(t *testing.T) {
	out := runRecon(keys('a'), nil)
	var sawKey bool
	for _, e := range out {
		if e.Type == "key" && e.Key == "a" {
			sawKey = true
		}
	}
	if !sawKey {
		t.Fatalf("raw key log for 'a' missing: %+v", out)
	}
}

func TestUnicodeKeysym(t *testing.T) {
	// Unicode keysym for 'é' = 0x01000000 + 0xe9.
	out := runRecon(keys(0x010000e9), nil)
	texts := textEvents(out)
	if len(texts) != 1 || texts[0].Text != "é" {
		t.Fatalf("got %+v, want 'é'", texts)
	}
}

func TestKeysymName(t *testing.T) {
	cases := map[uint32]string{
		xkReturn:    "Return",
		xkBackSpace: "BackSpace",
		'a':         "a",
		'Z':         "Z",
		'2':         "2",
		' ':         "space",
		// ASCII punctuation uses X11 keysym names (matches the old recorder).
		'.': "period",
		',': "comma",
		'/': "slash",
		'@': "at",
		'_': "underscore",
	}
	for sym, want := range cases {
		if got := keysymName(sym); got != want {
			t.Errorf("keysymName(%#x) = %q, want %q", sym, got, want)
		}
	}
	if !strings.HasPrefix(keysymName(0xff52), "0x") {
		t.Errorf("unknown keysym should render as hex")
	}
}
