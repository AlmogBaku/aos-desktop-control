package export

import (
	"sort"
	"time"
)

// Tie-break contract (contract text per spec requirement):
//
//   click/key DOM pairing: among candidates within ±150 ms that share the
//   most-recent-tab, prefer nearest |Δt|; on equal |Δt|, prefer the candidate
//   with the lower source index (earliest in dom.jsonl).
//
//   typed DOM pairing: the most-recent dom "type" record within the burst window
//   [t_prev_step, t_current_step] (or ±1500 ms when there is no previous step).
//   "Most recent" = largest T; on equal T, the record with the higher source index
//   (latest in dom.jsonl).
//
//   Each dom record is consumed by at most one step (tracked by usedDOM set).

const (
	clickKeyWindow  = int64(150)  // ±ms for click/key dom pairing
	typedWindow     = int64(1500) // fallback half-window for typed burst (no prev step)
	typedFlushGrace = int64(600)  // the extension debounces `type` 400 ms after the last keystroke; the tap
	// flushes the burst on the ending key, so the dom record trails the spine event
	netTailWindow = int64(5000) // a request fired by the LAST step lands after it; attach within this window
	lateWindow    = int64(2000) // ±ms for "late" / "outside-browser" diagnosis
)

// domEntry wraps a DOMRecord with its original source index (for tie-breaking)
// and a used flag to enforce one-to-one pairing.
type domEntry struct {
	rec  DOMRecord
	idx  int
	used bool
}

// Stitch combines all five input layers into an ordered list of steps plus
// unattributed net records, implementing API.md §6.
// normalizeClocks fills the recording-relative `t` of dom/net/nav records from their browser
// timestamps (API.md §6): t = t_browser + clock_offset_ms − t0, where t0 is the recording start
// (meta.started_at) on the recorder's clock. Records that already carry `t` are left alone.
func normalizeClocks(in *Inputs) {
	t0 := int64(0)
	if in.Meta.StartedAt != "" {
		if ts, err := time.Parse(time.RFC3339Nano, in.Meta.StartedAt); err == nil {
			t0 = ts.UnixMilli()
		}
	}
	if t0 == 0 {
		return
	}
	off := in.Meta.ClockOffsetMs
	m := func(tb int64) int64 { return tb + off - t0 }
	for i := range in.DOM {
		if in.DOM[i].T == 0 && in.DOM[i].TBrowser > 0 {
			in.DOM[i].T = m(in.DOM[i].TBrowser)
		}
	}
	for i := range in.Nav {
		if in.Nav[i].T == 0 && in.Nav[i].TBrowser > 0 {
			in.Nav[i].T = m(in.Nav[i].TBrowser)
		}
	}
	for i := range in.Net {
		n := &in.Net[i]
		if n.TStart > 1_000_000_000_000 { // epoch ms from the browser → recording-relative
			n.TStart = m(n.TStart)
			if n.TEnd != nil && *n.TEnd > 1_000_000_000_000 {
				v := m(*n.TEnd)
				n.TEnd = &v
			}
		}
		if n.T == 0 {
			if n.TBrowser > 0 {
				n.T = m(n.TBrowser)
			} else {
				n.T = n.TStart
			}
		}
	}
}

func Stitch(in Inputs) (Steps, error) {
	normalizeClocks(&in)
	// --- 1. Collect spine events (click/key/typed) in t order. ---
	var spineEvents []EventRecord
	var screenshotEvents []EventRecord
	for _, e := range in.Events {
		switch e.Type {
		case "click", "key", "typed":
			spineEvents = append(spineEvents, e)
		case "screenshot":
			screenshotEvents = append(screenshotEvents, e)
		}
	}
	sort.Slice(spineEvents, func(i, j int) bool { return spineEvents[i].T < spineEvents[j].T })
	sort.Slice(screenshotEvents, func(i, j int) bool { return screenshotEvents[i].T < screenshotEvents[j].T })

	// Sort dom/nav/net in t order, preserving original index for tie-breaking.
	domEntries := make([]domEntry, len(in.DOM))
	for i, d := range in.DOM {
		domEntries[i] = domEntry{rec: d, idx: i}
	}
	sort.SliceStable(domEntries, func(i, j int) bool { return domEntries[i].rec.T < domEntries[j].rec.T })

	navSorted := make([]NavRecord, len(in.Nav))
	copy(navSorted, in.Nav)
	sort.Slice(navSorted, func(i, j int) bool { return navSorted[i].T < navSorted[j].T })

	netSorted := make([]NetRecord, len(in.Net))
	copy(netSorted, in.Net)
	sort.Slice(netSorted, func(i, j int) bool { return netSorted[i].TStart < netSorted[j].TStart })

	// --- 2. Build steps from spine events. ---
	steps := make([]Step, len(spineEvents))
	for i, ev := range spineEvents {
		prevT := int64(-1)
		if i > 0 {
			prevT = spineEvents[i-1].T
		}
		dom, used := findDOM(ev, prevT, domEntries)
		if used >= 0 {
			domEntries[used].used = true
		}

		frames := findFrames(ev.T, screenshotEvents)
		narration := collectNarration(ev.T, nextStepT(spineEvents, i), in.Transcript)

		step := Step{
			V:         1,
			I:         i,
			T:         ev.T,
			Action:    ev.Type,
			DOM:       dom,
			Net:       nil, // filled in pass below
			Frames:    frames,
			Narration: narration,
		}
		// Carry raw event coordinates/key/len for degraded timeline rendering.
		if ev.X != 0 {
			x := ev.X
			step.X = &x
		}
		if ev.Y != 0 {
			y := ev.Y
			step.Y = &y
		}
		if ev.Button != 0 {
			b := ev.Button
			step.Button = &b
		}
		if ev.Key != "" {
			step.Key = ev.Key
		}
		// The keyboard layer counts every burst; a burst into a secret field keeps no length.
		if ev.Len != 0 && (dom == nil || dom.El == nil || !dom.El.Sensitive) {
			l := ev.Len
			step.Len = &l
		}
		steps[i] = step
		if steps[i].Net == nil {
			steps[i].Net = []NetRecord{}
		}
		if steps[i].Narration == nil {
			steps[i].Narration = []NarrationEntry{}
		}
	}

	// --- 3. Attribute net records to steps. ---
	var unattr []NetRecord
	for _, nr := range netSorted {
		idx := attributeNet(nr, steps)
		if idx < 0 {
			unattr = append(unattr, nr)
		} else {
			steps[idx].Net = append(steps[idx].Net, nr)
		}
	}

	return Steps{Steps: steps, Unattributed: unattr}, nil
}

// findDOM attempts to pair a spine event with a DOM record.
// Returns (StepDOM, usedIndex). usedIndex is -1 when no record was matched.
func findDOM(ev EventRecord, prevStepT int64, entries []domEntry) (*StepDOM, int) {
	switch ev.Type {
	case "click":
		return findClickDOM(ev, entries)
	case "key":
		return findKeyDOM(ev, entries)
	case "typed":
		return findTypedDOM(ev, prevStepT, entries)
	}
	return &StepDOM{Reason: "no-listener"}, -1
}

// findClickDOM pairs a click event with a dom click record within ±150 ms.
func findClickDOM(ev EventRecord, entries []domEntry) (*StepDOM, int) {
	lo, hi := ev.T-clickKeyWindow, ev.T+clickKeyWindow

	// Find candidates within ±150 ms.
	var candidates []int
	for i, de := range entries {
		if de.used || de.rec.Action != "click" {
			continue
		}
		if de.rec.T >= lo && de.rec.T <= hi {
			candidates = append(candidates, i)
		}
	}
	if len(candidates) == 0 {
		return domMissReason(ev, entries), -1
	}

	// Pick best: nearest |Δt|, then lowest original index.
	best := -1
	for _, i := range candidates {
		if best < 0 {
			best = i
			continue
		}
		db := absDiff(entries[best].rec.T, ev.T)
		di := absDiff(entries[i].rec.T, ev.T)
		if di < db || (di == db && entries[i].idx < entries[best].idx) {
			best = i
		}
	}
	return domHit(&entries[best].rec), best
}

// findKeyDOM pairs a key event with a dom key record within ±150 ms.
func findKeyDOM(ev EventRecord, entries []domEntry) (*StepDOM, int) {
	lo, hi := ev.T-clickKeyWindow, ev.T+clickKeyWindow

	var candidates []int
	for i, de := range entries {
		if de.used || de.rec.Action != "key" {
			continue
		}
		if de.rec.T >= lo && de.rec.T <= hi {
			candidates = append(candidates, i)
		}
	}
	if len(candidates) == 0 {
		return domMissReason(ev, entries), -1
	}

	best := -1
	for _, i := range candidates {
		if best < 0 {
			best = i
			continue
		}
		db := absDiff(entries[best].rec.T, ev.T)
		di := absDiff(entries[i].rec.T, ev.T)
		if di < db || (di == db && entries[i].idx < entries[best].idx) {
			best = i
		}
	}
	return domHit(&entries[best].rec), best
}

// findTypedDOM pairs a typed event with the most-recent dom "type" record in the
// burst window [prevStepT, ev.T] or ±1500 ms when there is no previous step.
func findTypedDOM(ev EventRecord, prevStepT int64, entries []domEntry) (*StepDOM, int) {
	var lo, hi int64
	if prevStepT >= 0 {
		lo, hi = prevStepT, ev.T+typedFlushGrace
	} else {
		lo, hi = ev.T-typedWindow, ev.T+typedWindow
	}

	// Find most-recent (highest T, then highest idx) dom "type" record in window.
	best := -1
	for i, de := range entries {
		if de.used || de.rec.Action != "type" {
			continue
		}
		if de.rec.T < lo || de.rec.T > hi {
			continue
		}
		if best < 0 {
			best = i
			continue
		}
		bt, it := entries[best].rec.T, entries[i].rec.T
		if it > bt || (it == bt && entries[i].idx > entries[best].idx) {
			best = i
		}
	}
	if best < 0 {
		return domMissReason(ev, entries), -1
	}
	return domHit(&entries[best].rec), best
}

// domMissReason diagnoses the reason for a missing DOM match.
func domMissReason(ev EventRecord, entries []domEntry) *StepDOM {
	lo2, hi2 := ev.T-lateWindow, ev.T+lateWindow

	// Determine the action type to look for a "late" match.
	var wantAction string
	switch ev.Type {
	case "click":
		wantAction = "click"
	case "key":
		wantAction = "key"
	case "typed":
		wantAction = "type"
	}

	// Is there an action-matching (but unused) record within ±2s? → late.
	for _, de := range entries {
		if de.used {
			continue
		}
		if de.rec.Action == wantAction && de.rec.T >= lo2 && de.rec.T <= hi2 {
			return &StepDOM{Reason: "late"}
		}
	}

	// Is there any dom record within ±2s at all? → browser-chrome.
	for _, de := range entries {
		if de.rec.T >= lo2 && de.rec.T <= hi2 {
			return &StepDOM{Reason: "browser-chrome"}
		}
	}

	// No dom records within ±2s → outside-browser.
	return &StepDOM{Reason: "outside-browser"}
}

// domHit builds a StepDOM from a matched DOMRecord, copying only the §6 fields.
func domHit(r *DOMRecord) *StepDOM {
	page := r.Page
	el := r.El
	return &StepDOM{
		Action:      r.Action,
		Page:        &page,
		El:          &el,
		X:           r.X,
		Y:           r.Y,
		Button:      r.Button,
		ValueLen:    r.ValueLen,
		Kind:        r.Kind,
		OptionIndex: r.OptionIndex,
		OptionCount: r.OptionCount,
		Checked:     r.Checked,
		Key:         r.Key,
	}
}

// findFrames returns the nearest screenshot event before and after t.
func findFrames(t int64, screenshots []EventRecord) StepFrames {
	var frames StepFrames
	// Screenshots are sorted by T. Binary search for the split point.
	n := len(screenshots)
	// before: last screenshot with T <= t
	for i := n - 1; i >= 0; i-- {
		if screenshots[i].T <= t {
			frames.Before = screenshots[i].Frame
			break
		}
	}
	// after: first screenshot with T > t
	for i := 0; i < n; i++ {
		if screenshots[i].T > t {
			frames.After = screenshots[i].Frame
			break
		}
	}
	return frames
}

// collectNarration returns transcript segments with T in [stepT, nextT).
// When nextT == -1 (last step), the window is [stepT, ∞).
func collectNarration(stepT, nextT int64, segs []Segment) []NarrationEntry {
	var out []NarrationEntry
	for _, s := range segs {
		if s.T < stepT {
			continue
		}
		if nextT >= 0 && s.T >= nextT {
			continue
		}
		out = append(out, NarrationEntry{T: s.T, Text: s.Text})
	}
	return out
}

// nextStepT returns the T of the next spine event, or -1 for the last event.
func nextStepT(events []EventRecord, i int) int64 {
	if i+1 < len(events) {
		return events[i+1].T
	}
	return -1
}

// attributeNet assigns a net record to a step index, or returns -1 for unattributed.
// Rules (API.md §6):
//  1. t_start before the first step → unattributed
//  2. Find step i where steps[i].T <= t_start < steps[i+1].T → attribute to i
//  3. After the last step: attribute to the last step when within netTailWindow (the request it
//     fired), else unattributed
func attributeNet(nr NetRecord, steps []Step) int {
	if len(steps) == 0 {
		return -1
	}
	first := steps[0].T
	last := steps[len(steps)-1].T
	if nr.TStart < first {
		return -1
	}
	if nr.TStart >= last {
		if nr.TStart-last <= netTailWindow {
			return len(steps) - 1
		}
		return -1
	}
	// Find the step whose window contains t_start.
	for i := len(steps) - 2; i >= 0; i-- {
		if nr.TStart >= steps[i].T {
			return i
		}
	}
	return 0
}

func absDiff(a, b int64) int64 {
	if a > b {
		return a - b
	}
	return b - a
}
