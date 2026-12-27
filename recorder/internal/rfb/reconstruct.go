package rfb

// Reconstructor turns the framer's raw key/pointer/cuttext Events into the
// recording's higher-level events ("text", "key", "click", "clipboard"),
// matching the schema the Go timeline builder consumes. It is the single,
// canonical text-reconstruction implementation (the old Python recorder is gone).
//
// Key insight (verified against noVNC core/input/util.js getKeysym): noVNC
// derives each KeyEvent's keysym from the DOM `evt.key` value, which is ALREADY
// the final, shift/caps-resolved character — Shift+2 arrives as the keysym for
// '@', a capital letter as XK_A. So we must NOT re-apply Shift/CapsLock to the
// character; the keysym *is* the character. Modifier tracking exists only to
// detect and skip Ctrl/Alt chords (shortcuts like Ctrl+V are not typed text).
//
// We segment typing bursts on click / Tab / Enter / idle(1.5s) / stop, honoring
// BackSpace. A keyframe is grabbed at each burst start (so the timeline shows
// which field was focused) via an injected grab callback, keeping this type free
// of any RFB/network/frame dependency.
//
// Reconstructor is single-goroutine: drive it from one place (the tap pump).

import "fmt"

// X11 keysym constants we special-case.
const (
	xkBackSpace  = 0xff08
	xkTab        = 0xff09
	xkReturn     = 0xff0d
	xkKPEnter    = 0xff8d
	xkDelete     = 0xffff
	xkShiftL     = 0xffe1
	xkShiftR     = 0xffe2
	xkControlL   = 0xffe3
	xkControlR   = 0xffe4
	xkCapsLock   = 0xffe5
	xkAltL       = 0xffe9
	xkAltR       = 0xffea
	xkMetaL      = 0xffe7
	xkMetaR      = 0xffe8
	xkSuperL     = 0xffeb
	xkSuperR     = 0xffec
	xkISOLeftTab = 0xfe20 // Shift+Tab
)

// IdleFlushMs is how long (in ms) a typing burst waits in keystroke silence
// before it is flushed.
const IdleFlushMs = 1500

// OutEvent is a reconstructed recording event, serialized to events.jsonl. Field
// tags match the existing schema so the timeline builder consumes it unchanged.
// Fields are emitted conditionally (omitempty) per event type.
type OutEvent struct {
	T    int64  `json:"t"`
	Type string `json:"type"`

	// text
	Text    string `json:"text,omitempty"`
	EndedBy string `json:"ended_by,omitempty"`

	// key (raw fidelity log)
	Key string `json:"key,omitempty"`

	// click
	Button int `json:"button,omitempty"`
	X      int `json:"x,omitempty"`
	Y      int `json:"y,omitempty"`

	// clipboard
	Selection string `json:"selection,omitempty"`
	Value     string `json:"value,omitempty"`

	// text + click: associated keyframe filename
	Frame string `json:"frame,omitempty"`
}

// GrabFunc grabs a keyframe for the given reason ("burst-start", "click", ...)
// and returns the frame filename (e.g. "000003.png"), or "" on failure. It is
// injected so the reconstructor stays free of RFB/frame concerns; tests pass a
// stub. The callback runs synchronously on the tap-pump goroutine, which is
// already decoupled from the relay hot path.
type GrabFunc func(reason string) string

// Reconstructor holds typing-burst + modifier state.
type Reconstructor struct {
	grab GrabFunc

	buf        []rune
	burstOpen  bool
	burstFrame string // keyframe grabbed at this burst's start

	ctrl bool
	alt  bool

	prevBtn uint8 // last pointer button-mask (low 3 bits) for press-edge detection

	lastKeyMs int64
	hasKey    bool
}

// NewReconstructor returns a fresh reconstructor. grab may be nil (no frames).
func NewReconstructor(grab GrabFunc) *Reconstructor {
	if grab == nil {
		grab = func(string) string { return "" }
	}
	return &Reconstructor{grab: grab}
}

// Push feeds one framer Event at time now (ms since recording start) and returns
// any completed OutEvents (with frames already attached), in order.
func (r *Reconstructor) Push(ev Event, now int64) []OutEvent {
	switch ev.Type {
	case "key":
		return r.onKey(ev, now)
	case "pointer":
		return r.onPointer(ev, now)
	case "cuttext":
		return r.onCutText(ev, now)
	}
	return nil
}

func (r *Reconstructor) onKey(ev Event, now int64) []OutEvent {
	// Track modifiers from down/up; they gate chord-skipping only.
	switch ev.Sym {
	case xkControlL, xkControlR:
		r.ctrl = ev.Down
		return nil
	case xkShiftL, xkShiftR, xkCapsLock:
		return nil // shift/caps already baked into printable keysyms
	case xkAltL, xkAltR, xkMetaL, xkMetaR, xkSuperL, xkSuperR:
		r.alt = ev.Down
		return nil
	}

	if !ev.Down {
		return nil // we act on key-down only (matches the old recorder)
	}

	var out []OutEvent
	// Raw fidelity log (omitted from the human timeline, kept in events.jsonl).
	out = append(out, OutEvent{T: now, Type: "key", Key: keysymName(ev.Sym)})

	// Idle-gap flush before processing this key.
	if r.hasKey && now-r.lastKeyMs > IdleFlushMs {
		if e, ok := r.flush("idle", now); ok {
			out = append(out, e)
		}
	}
	r.lastKeyMs = now
	r.hasKey = true

	switch ev.Sym {
	case xkTab, xkISOLeftTab:
		if e, ok := r.flush("Tab", now); ok {
			out = append(out, e)
		}
		return out
	case xkReturn, xkKPEnter:
		if e, ok := r.flush("Return", now); ok {
			out = append(out, e)
		}
		return out
	case xkBackSpace:
		if len(r.buf) > 0 {
			r.buf = r.buf[:len(r.buf)-1]
		}
		return out
	case xkDelete:
		return out // forward-delete: ignore for reconstruction
	}

	// Ctrl/Alt chords are shortcuts, not typed text. The raw key was logged above.
	if r.ctrl || r.alt {
		return out
	}

	if ch, ok := keysymToRune(ev.Sym); ok {
		r.addChar(ch)
	}
	return out
}

func (r *Reconstructor) onPointer(ev Event, now int64) []OutEvent {
	// We record a click on the press of button 1/2/3 (a non-zero low-3-bit mask
	// edge). To keep state minimal and match the old recorder's "ButtonPress"
	// semantics, emit on any mask with a real button bit set that wasn't set
	// before. We track the previous mask to detect the press edge.
	pressed := ev.Mask & 0x07 // buttons 1-3
	newly := pressed &^ r.prevButtons()
	r.setPrevButtons(pressed)
	if newly == 0 {
		return nil // move or release; not a click-down
	}

	var out []OutEvent
	// A click ends the current typing burst.
	if e, ok := r.flush("click", now); ok {
		out = append(out, e)
	}
	frame := r.grab("click")
	out = append(out, OutEvent{
		T: now, Type: "click", Button: buttonNumber(newly),
		X: int(ev.X), Y: int(ev.Y), Frame: frame,
	})
	return out
}

func (r *Reconstructor) onCutText(ev Event, now int64) []OutEvent {
	if ev.Text == "" {
		return nil // empty or opaque extended-clipboard blob
	}
	return []OutEvent{{
		T: now, Type: "clipboard", Selection: "CLIPBOARD", Value: ev.Text,
	}}
}

// TickIdle flushes the open burst if it has been idle past the threshold. Call
// it periodically from the record loop's timer.
func (r *Reconstructor) TickIdle(now int64) []OutEvent {
	if r.burstOpen && r.hasKey && now-r.lastKeyMs > IdleFlushMs {
		if e, ok := r.flush("idle", now); ok {
			return []OutEvent{e}
		}
	}
	return nil
}

// Finalize flushes any open burst with ended_by="stop". Call once at stop.
func (r *Reconstructor) Finalize(now int64) []OutEvent {
	if e, ok := r.flush("stop", now); ok {
		return []OutEvent{e}
	}
	return nil
}

// addChar appends to the current burst, opening one (and grabbing a burst-start
// keyframe) if none is open.
func (r *Reconstructor) addChar(ch rune) {
	if !r.burstOpen {
		r.burstOpen = true
		r.burstFrame = r.grab("burst-start")
	}
	r.buf = append(r.buf, ch)
}

// flush emits the current burst as a "text" event (if non-empty) and resets it.
func (r *Reconstructor) flush(why string, now int64) (OutEvent, bool) {
	if !r.burstOpen || len(r.buf) == 0 {
		// Reset even an empty open burst so state stays clean.
		r.resetBurst()
		return OutEvent{}, false
	}
	e := OutEvent{
		T: now, Type: "text", Text: string(r.buf),
		EndedBy: why, Frame: r.burstFrame,
	}
	r.resetBurst()
	return e, true
}

func (r *Reconstructor) resetBurst() {
	r.buf = r.buf[:0]
	r.burstOpen = false
	r.burstFrame = ""
}

// prevButtons / setPrevButtons track the last pointer button-mask to detect the
// press edge. Stored in a field via a small accessor pair to keep onPointer tidy.
func (r *Reconstructor) prevButtons() uint8     { return r.prevBtn }
func (r *Reconstructor) setPrevButtons(b uint8) { r.prevBtn = b }

// keysymToRune extracts the Unicode rune a printable keysym represents.
//   - Latin-1: keysyms 0x20–0x7e and 0xa0–0xff map 1:1 to U+0020..U+00FF.
//   - Unicode keysyms: 0x01000000 + codepoint.
//
// Returns ok=false for non-printable keys (function/modifier/keypad control).
func keysymToRune(sym uint32) (rune, bool) {
	if (sym >= 0x20 && sym <= 0x7e) || (sym >= 0xa0 && sym <= 0xff) {
		return rune(sym), true
	}
	if sym >= 0x01000000 && sym <= 0x0110ffff {
		return rune(sym - 0x01000000), true
	}
	return 0, false
}

// buttonNumber maps a single button-bit mask to its 1-based button number.
func buttonNumber(bit uint8) int {
	switch {
	case bit&0x01 != 0:
		return 1
	case bit&0x02 != 0:
		return 2
	case bit&0x04 != 0:
		return 3
	}
	return 0
}

// keysymName returns the X11 keysym name for the raw "key" fidelity log, matching
// the convention the old Python recorder used (letters/digits as the literal
// character, ASCII punctuation as its X11 name — "period", "at", "slash", …).
//
// Note: exact byte-parity with the old recorder is not achievable — it logged
// the *unshifted physical* key (keycode→keysym level 0), whereas RFB delivers
// the *resolved* character, so e.g. Shift+2 logs as "at" here vs "2" there. The
// reconstructed `text`/`click`/`clipboard`/`screenshot` events (the consumed
// contract) are unaffected; this only governs the optional raw `key` line.
func keysymName(sym uint32) string {
	if n, ok := namedKeysyms[sym]; ok {
		return n
	}
	if n, ok := asciiKeysymNames[sym]; ok {
		return n
	}
	if ch, ok := keysymToRune(sym); ok {
		// Letters and digits log as the literal character (matches X11 XK_a etc).
		return string(ch)
	}
	return fmt.Sprintf("0x%x", sym)
}

// asciiKeysymNames maps printable-ASCII keysyms that are NOT alphanumerics to
// their X11 keysymdef names (the names the old recorder emitted). Letters and
// digits are intentionally absent — they log as their literal character.
var asciiKeysymNames = map[uint32]string{
	0x20: "space", 0x21: "exclam", 0x22: "quotedbl", 0x23: "numbersign",
	0x24: "dollar", 0x25: "percent", 0x26: "ampersand", 0x27: "apostrophe",
	0x28: "parenleft", 0x29: "parenright", 0x2a: "asterisk", 0x2b: "plus",
	0x2c: "comma", 0x2d: "minus", 0x2e: "period", 0x2f: "slash",
	0x3a: "colon", 0x3b: "semicolon", 0x3c: "less", 0x3d: "equal",
	0x3e: "greater", 0x3f: "question", 0x40: "at",
	0x5b: "bracketleft", 0x5c: "backslash", 0x5d: "bracketright",
	0x5e: "asciicircum", 0x5f: "underscore", 0x60: "grave",
	0x7b: "braceleft", 0x7c: "bar", 0x7d: "braceright", 0x7e: "asciitilde",
}

var namedKeysyms = map[uint32]string{
	xkBackSpace:  "BackSpace",
	xkTab:        "Tab",
	xkReturn:     "Return",
	xkKPEnter:    "KP_Enter",
	xkDelete:     "Delete",
	xkShiftL:     "Shift_L",
	xkShiftR:     "Shift_R",
	xkControlL:   "Control_L",
	xkControlR:   "Control_R",
	xkCapsLock:   "Caps_Lock",
	xkAltL:       "Alt_L",
	xkAltR:       "Alt_R",
	xkMetaL:      "Meta_L",
	xkMetaR:      "Meta_R",
	xkSuperL:     "Super_L",
	xkSuperR:     "Super_R",
	xkISOLeftTab: "ISO_Left_Tab",
}
