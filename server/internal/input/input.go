// Package input reads what a person does from the messages that Selkies' page sends, and turns it
// into the events a recording keeps. Typed text is counted and forgotten at once.
package input

import (
	"encoding/base64"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Event is one line of a recording's events.jsonl. T is in milliseconds from its start.
type Event struct {
	V       int    `json:"v"`
	T       int64  `json:"t"`
	Type    string `json:"type"` // click, key, typed, clipboard, upload, download, screenshot
	Button  int    `json:"button,omitempty"`
	X       int    `json:"x,omitempty"`
	Y       int    `json:"y,omitempty"`
	Key     string `json:"key,omitempty"`
	Len     int    `json:"len,omitempty"`
	EndedBy string `json:"ended_by,omitempty"`
	Frame   string `json:"frame,omitempty"`
}

// idleMs is how long nobody types before the typing counts as one finished step.
const idleMs = 1500

const (
	symBackspace = 0xff08
	symTab       = 0xff09
	symBackTab   = 0xfe20
	symEnter     = 0xff0d
	symPadEnter  = 0xff8d
)

// keys are the only keys a recording names.
var keys = map[uint32]string{
	symBackspace: "Backspace", symTab: "Tab", symBackTab: "Tab", symEnter: "Enter", symPadEnter: "Enter",
	0xff1b: "Escape", 0xffff: "Delete", 0xff50: "Home", 0xff57: "End", 0xff55: "PageUp", 0xff56: "PageDown",
	0xff51: "ArrowLeft", 0xff52: "ArrowUp", 0xff53: "ArrowRight", 0xff54: "ArrowDown",
	0xffbe: "F1", 0xffbf: "F2", 0xffc0: "F3", 0xffc1: "F4", 0xffc2: "F5", 0xffc3: "F6",
	0xffc4: "F7", 0xffc5: "F8", 0xffc6: "F9", 0xffc7: "F10", 0xffc8: "F11", 0xffc9: "F12",
}

// Ctrl, Alt, Meta and Super: a letter typed with one of them is a shortcut, not text.
var shortcutKeys = map[uint32]bool{
	0xffe3: true, 0xffe4: true, 0xffe7: true, 0xffe8: true, 0xffe9: true, 0xffea: true, 0xffeb: true, 0xffec: true,
}

// Tracker follows one person's input. Grab takes a screenshot and returns its file name.
type Tracker struct {
	Grab func(reason string) string

	held    map[uint32]bool
	typed   int
	frame   string
	typing  bool
	lastKey int64
	buttons int
	x, y    int
}

// Message takes one text message from Selkies' page and returns the events it completes.
func (t *Tracker) Message(msg string, now int64) []Event {
	verb, rest, _ := strings.Cut(msg, ",")
	switch verb {
	case "kd", "ku":
		sym, err := strconv.ParseUint(strings.TrimSpace(rest), 10, 32)
		if err != nil {
			return nil
		}
		return t.key(uint32(sym), verb == "kd", now)
	case "kr": // the window lost the keyboard: every key is up
		clear(t.held)
	case "co":
		if text, ok := strings.CutPrefix(rest, "end,"); ok {
			return t.text(utf8.RuneCountInString(text), now)
		}
	case "m", "m2":
		return t.pointer(verb == "m", strings.Split(rest, ","), now)
	case "cw":
		return []Event{{T: now, Type: "clipboard", Len: base64.StdEncoding.DecodedLen(len(rest))}}
	case "cb":
		_, data, _ := strings.Cut(rest, ",")
		return []Event{{T: now, Type: "clipboard", Len: base64.StdEncoding.DecodedLen(len(data))}}
	case "cws", "cbs": // the start of a long one says its size last
		size, err := strconv.Atoi(rest[strings.LastIndex(rest, ",")+1:])
		if err == nil {
			return []Event{{T: now, Type: "clipboard", Len: size}}
		}
	}
	return nil
}

// Idle ends the typing when nobody has typed for a moment.
func (t *Tracker) Idle(now int64) []Event {
	if now-t.lastKey > idleMs {
		return t.flush("idle", now)
	}
	return nil
}

// Stop ends the typing because the recording ends.
func (t *Tracker) Stop(now int64) []Event { return t.flush("stop", now) }

func (t *Tracker) key(sym uint32, down bool, now int64) []Event {
	if shortcutKeys[sym] {
		if t.held == nil {
			t.held = map[uint32]bool{}
		}
		if t.held[sym] = down; !down {
			delete(t.held, sym)
		}
		return nil
	}
	if !down {
		return nil
	}
	name, named := keys[sym]
	if !named {
		if len(t.held) > 0 || !printable(sym) {
			return nil
		}
		return t.text(1, now)
	}
	out := t.Idle(now)
	switch name {
	case "Tab", "Enter":
		out = append(out, t.flush(name, now)...)
	case "Backspace":
		t.lastKey = now
		if t.typed > 0 {
			t.typed--
		}
	}
	return append(out, Event{T: now, Type: "key", Key: name})
}

func (t *Tracker) text(n int, now int64) []Event {
	out := t.Idle(now)
	t.lastKey = now
	if n > 0 && !t.typing {
		t.typing, t.frame = true, t.grab("typing")
	}
	t.typed += n
	return out
}

func (t *Tracker) flush(why string, now int64) []Event {
	n, frame := t.typed, t.frame
	t.typed, t.frame, t.typing = 0, "", false
	if n == 0 {
		return nil
	}
	return []Event{{T: now, Type: "typed", Len: n, EndedBy: why, Frame: frame}}
}

func (t *Tracker) pointer(absolute bool, f []string, now int64) []Event {
	if len(f) < 3 {
		return nil
	}
	x, errX := strconv.Atoi(f[0])
	y, errY := strconv.Atoi(f[1])
	mask, errMask := strconv.Atoi(f[2])
	if errX != nil || errY != nil || errMask != nil {
		return nil
	}
	if absolute {
		t.x, t.y = x, y
	}
	pressed := mask & 7 // left, middle, right; the rest is the wheel
	started := pressed &^ t.buttons
	t.buttons = pressed
	if started == 0 {
		return nil
	}
	button := 1
	for started&1 == 0 {
		started >>= 1
		button++
	}
	return append(t.flush("click", now), Event{T: now, Type: "click", Button: button, X: t.x, Y: t.y, Frame: t.grab("click")})
}

func (t *Tracker) grab(reason string) string {
	if t.Grab == nil {
		return ""
	}
	return t.Grab(reason)
}

// printable: X key symbols for Latin-1 equal their code points; the rest are 0x01000000 + code point.
func printable(sym uint32) bool {
	return sym >= 0x20 && sym <= 0x7e || sym >= 0xa0 && sym <= 0xff || sym >= 0x01000000 && sym <= 0x0110ffff
}
