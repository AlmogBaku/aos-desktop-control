package export

import (
	"fmt"
	"strings"
)

// RenderTimeline produces timeline.md content for a completed recording.
// It implements the full §6 rendering spec including computed fence lengths,
// escaped inline code spans, narration block fence, and unattributed section.
func RenderTimeline(meta Meta, steps Steps, narration []Segment) string {
	var sb strings.Builder

	// --- Header ---
	fmt.Fprintf(&sb, "# Recording %s\n\n", meta.Session)

	// Meta summary block.
	capsHit := "none"
	if len(meta.CapsHit) > 0 {
		capsHit = strings.Join(meta.CapsHit, ", ")
	}
	layers := strings.Join(meta.Layers, ", ")
	fmt.Fprintf(&sb, "- ref: %s\n", meta.Ref)
	fmt.Fprintf(&sb, "- agentId: %s\n", meta.AgentID)
	fmt.Fprintf(&sb, "- started: %s  ended: %s\n", meta.StartedAt, meta.EndedAt)
	fmt.Fprintf(&sb, "- geometry: %dx%d\n", meta.Geometry[0], meta.Geometry[1])
	fmt.Fprintf(&sb, "- layers: %s\n", layers)
	fmt.Fprintf(&sb, "- caps_hit: %s\n", capsHit)
	sb.WriteByte('\n')

	// --- Step lines ---
	for _, s := range steps.Steps {
		sb.WriteString(renderStepLine(s))
		sb.WriteByte('\n')
	}

	// --- Narration section ---
	if len(narration) > 0 {
		sb.WriteByte('\n')
		sb.WriteString("## Narration\n\n")

		// Compute cite span: first and last t.
		first := narration[0].T
		last := narration[len(narration)-1].T

		// Gather all text to determine the block fence length.
		allText := make([]string, len(narration))
		for i, seg := range narration {
			allText[i] = stripLeadingHash(seg.Text)
		}
		fence := blockFence(allText)

		fmt.Fprintf(&sb, "(transcript, t=%s…%s)\n", fmtMS(first), fmtMS(last))
		sb.WriteString(fence)
		sb.WriteByte('\n')
		for _, seg := range narration {
			fmt.Fprintf(&sb, "[%s] %s\n", fmtMS(seg.T), stripLeadingHash(seg.Text))
		}
		sb.WriteString(fence)
		sb.WriteByte('\n')
	}

	// --- Unattributed section ---
	if len(steps.Unattributed) > 0 {
		sb.WriteByte('\n')
		sb.WriteString("## Unattributed requests\n\n")
		for _, nr := range steps.Unattributed {
			sb.WriteString(renderNetEntry(nr))
			sb.WriteByte('\n')
		}
	}

	return sb.String()
}

// fieldKind is the input's type attribute, else the kind the extension reported, else "text".
func fieldKind(dom *StepDOM) string {
	if dom.El.Type != "" {
		return dom.El.Type
	}
	if dom.Kind != nil && *dom.Kind != "" {
		return *dom.Kind
	}
	return "text"
}

// renderStepLine renders one step as a timeline.md line.
func renderStepLine(s Step) string {
	ts := fmtMS(s.T)

	if s.DOM == nil || s.DOM.Reason != "" {
		// Degraded line.
		pageURL := "desktop"
		if s.DOM != nil && s.DOM.Page != nil && s.DOM.Page.URL != "" {
			pageURL = s.DOM.Page.URL
		}
		x, y := 0, 0
		if s.X != nil {
			x = *s.X
		}
		if s.Y != nil {
			y = *s.Y
		}
		return fmt.Sprintf("[%s] %s at (%d,%d) — %s",
			ts, s.Action, x, y, inlineCode(pageURL))
	}

	dom := s.DOM

	// Verb and element description.
	var mainPart string
	switch dom.Action {
	case "type":
		// A secret field says so instead of a misleading "0 chars"; the value and its length are
		// never recorded (API.md §6). The field kind tells a skill what input the step needs.
		kind := fieldKind(dom)
		if dom.El.Sensitive {
			mainPart = fmt.Sprintf("type into %s %s (%s field, secret, value not recorded)",
				inlineCode(dom.El.Role),
				inlineCode(dom.El.Name),
				inlineCode(kind))
			break
		}
		chars := 0
		if dom.ValueLen != nil {
			chars = *dom.ValueLen
		}
		mainPart = fmt.Sprintf("type %d chars into %s %s (%s field)",
			chars,
			inlineCode(dom.El.Role),
			inlineCode(dom.El.Name),
			inlineCode(kind))
	case "select":
		mainPart = fmt.Sprintf("select option in %s %s",
			inlineCode(dom.El.Role),
			inlineCode(dom.El.Name))
	case "toggle":
		mainPart = fmt.Sprintf("toggle %s %s",
			inlineCode(dom.El.Role),
			inlineCode(dom.El.Name))
	case "submit":
		mainPart = fmt.Sprintf("submit %s %s",
			inlineCode(dom.El.Role),
			inlineCode(dom.El.Name))
	case "key":
		k := ""
		if dom.Key != nil {
			k = *dom.Key
		}
		mainPart = fmt.Sprintf("key %s in %s %s",
			inlineCode(k),
			inlineCode(dom.El.Role),
			inlineCode(dom.El.Name))
	default: // "click"
		mainPart = fmt.Sprintf("click %s %s",
			inlineCode(dom.El.Role),
			inlineCode(dom.El.Name))
	}

	// Page URL.
	pageURL := ""
	if dom.Page != nil {
		pageURL = dom.Page.URL
	}

	// Net summary (up to 3 entries + "+N more").
	netPart := renderNetSummary(s.Net)

	var parts []string
	parts = append(parts, fmt.Sprintf("[%s] %s", ts, mainPart))
	if pageURL != "" {
		parts = append(parts, " — "+inlineCode(pageURL))
	}
	if netPart != "" {
		parts = append(parts, " → "+netPart)
	}
	return strings.Join(parts, "")
}

// renderNetSummary renders up to 3 net entries as "METHOD url status resp_type; ...".
func renderNetSummary(net []NetRecord) string {
	if len(net) == 0 {
		return ""
	}
	const maxShow = 3
	var parts []string
	for i, nr := range net {
		if i >= maxShow {
			break
		}
		status := ""
		if nr.Status != nil {
			status = fmt.Sprintf(" %d", *nr.Status)
		}
		parts = append(parts, fmt.Sprintf("%s %s%s %s",
			inlineCode(nr.Method),
			inlineCode(nr.URL),
			status,
			inlineCode(nr.RespType)))
	}
	result := strings.Join(parts, "; ")
	if len(net) > maxShow {
		result += fmt.Sprintf(" +%d more", len(net)-maxShow)
	}
	return result
}

// renderNetEntry renders a single net record for the unattributed section.
func renderNetEntry(nr NetRecord) string {
	status := ""
	if nr.Status != nil {
		status = fmt.Sprintf(" %d", *nr.Status)
	}
	return fmt.Sprintf("%s %s%s %s",
		inlineCode(nr.Method),
		inlineCode(nr.URL),
		status,
		inlineCode(nr.RespType))
}

// inlineCode wraps s in a backtick-fenced inline code span.
// The fence length is max(1, longestBacktickRun(s)+1).
func inlineCode(s string) string {
	fence := strings.Repeat("`", inlineFenceLen(s))
	// If s starts or ends with a backtick, add a space on each side per CommonMark.
	if strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") {
		return fence + " " + s + " " + fence
	}
	return fence + s + fence
}

// inlineFenceLen returns the number of backticks for an inline code fence.
func inlineFenceLen(s string) int {
	n := longestBacktickRun(s) + 1
	if n < 1 {
		n = 1
	}
	return n
}

// blockFence returns the opening/closing fence string for a block code fence.
// Length = max(3, longest backtick run across all lines + 1).
func blockFence(lines []string) string {
	maxRun := 0
	for _, l := range lines {
		r := longestBacktickRun(l)
		if r > maxRun {
			maxRun = r
		}
	}
	n := maxRun + 1
	if n < 3 {
		n = 3
	}
	return strings.Repeat("`", n)
}

// longestBacktickRun returns the length of the longest run of backtick characters
// in s.
func longestBacktickRun(s string) int {
	max, cur := 0, 0
	for _, c := range s {
		if c == '`' {
			cur++
			if cur > max {
				max = cur
			}
		} else {
			cur = 0
		}
	}
	return max
}

// stripLeadingHash removes a leading "# " (heading marker) from a line.
func stripLeadingHash(s string) string {
	// Strip any number of leading '#' characters followed by a space.
	i := 0
	for i < len(s) && s[i] == '#' {
		i++
	}
	if i > 0 && i < len(s) && s[i] == ' ' {
		return s[i+1:]
	}
	return s
}

// fmtMS formats a millisecond timestamp as mm:ss (hours roll into minutes).
func fmtMS(ms int64) string {
	s := ms / 1000
	// minutes = total seconds / 60 (hours roll in)
	m := s / 60
	s = s % 60
	return fmt.Sprintf("%02d:%02d", m, s)
}
