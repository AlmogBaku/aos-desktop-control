// Package export implements step stitching (steps.jsonl) and timeline rendering
// (timeline.md) from the five recorder input layers defined in API.md §5–§6.
package export

// EventRecord is one line from events.jsonl (RFB tap; input layer spine).
// Unknown fields are silently ignored on read.
type EventRecord struct {
	V      int    `json:"v"`
	T      int64  `json:"t"`
	Type   string `json:"type"` // click, key, typed, clipboard, upload, download, screenshot
	X      int    `json:"x,omitempty"`
	Y      int    `json:"y,omitempty"`
	Button int    `json:"button,omitempty"`
	Key    string `json:"key,omitempty"`
	Len    int    `json:"len,omitempty"`
	Frame  string `json:"frame,omitempty"`
}

// DOMRecord is one line from dom.jsonl.
type DOMRecord struct {
	V        int        `json:"v"`
	T        int64      `json:"t"`
	TBrowser int64      `json:"t_browser"`
	Tab      int64      `json:"tab"`
	FrameID  int64      `json:"frame_id"`
	Action   string     `json:"action"` // "click"|"type"|"select"|"toggle"|"submit"|"key"
	Page     DOMPage    `json:"page"`
	El       DOMElement `json:"el"`

	// Optional interaction fields forwarded to the step dom object.
	X           *int    `json:"x,omitempty"`
	Y           *int    `json:"y,omitempty"`
	Button      *int    `json:"button,omitempty"`
	ValueLen    *int    `json:"value_len,omitempty"`
	Kind        *string `json:"kind,omitempty"`
	OptionIndex *int    `json:"option_index,omitempty"`
	OptionCount *int    `json:"option_count,omitempty"`
	Checked     *bool   `json:"checked,omitempty"`
	Key         *string `json:"key,omitempty"`

	// Modifier and pointer fields — not forwarded to steps.
	Ctrl  *bool    `json:"ctrl,omitempty"`
	Alt   *bool    `json:"alt,omitempty"`
	Shift *bool    `json:"shift,omitempty"`
	Meta  *bool    `json:"meta,omitempty"`
	SX    *int     `json:"sx,omitempty"`
	SY    *int     `json:"sy,omitempty"`
	DPR   *float64 `json:"dpr,omitempty"`
}

// DOMPage is the page context carried inside a DOMRecord.
type DOMPage struct {
	Top   bool   `json:"top,omitempty"`
	URL   string `json:"url"`
	Title string `json:"title,omitempty"`
}

// DOMElement is the element context carried inside a DOMRecord.
type DOMElement struct {
	Role        string            `json:"role"`
	Name        string            `json:"name"`
	Tag         string            `json:"tag,omitempty"`
	ID          string            `json:"id,omitempty"`
	AttrName    string            `json:"attr_name,omitempty"`
	Type        string            `json:"type,omitempty"`
	Hooks       map[string]string `json:"hooks,omitempty"`
	Label       string            `json:"label,omitempty"`
	Placeholder string            `json:"placeholder,omitempty"`
	Text        string            `json:"text,omitempty"`
	Href        string            `json:"href,omitempty"`
	Box         []int             `json:"box,omitempty"`
	Sensitive   bool              `json:"sensitive,omitempty"`
	OptionIndex *int              `json:"option_index,omitempty"`
	OptionCount *int              `json:"option_count,omitempty"`
}

// NetRecord is one line from net.jsonl.
type NetRecord struct {
	V           int            `json:"v"`
	T           int64          `json:"t"`
	TBrowser    int64          `json:"t_browser"`
	Tab         int64          `json:"tab"`
	Frame       int64          `json:"frame"`
	Req         string         `json:"req"`
	Method      string         `json:"method"`
	Type        string         `json:"type"`
	URL         string         `json:"url"`
	Initiator   string         `json:"initiator"`
	TStart      int64          `json:"t_start"`
	TEnd        *int64         `json:"t_end,omitempty"`
	Status      *int           `json:"status,omitempty"`
	ReqHeaders  []string       `json:"req_headers,omitempty"`
	RespHeaders []string       `json:"resp_headers,omitempty"`
	RespType    string         `json:"resp_type"`
	ReqBody     map[string]any `json:"req_body,omitempty"`
	RespBody    map[string]any `json:"resp_body,omitempty"`
	Redirects   []any          `json:"redirects,omitempty"`
	Error       string         `json:"error,omitempty"`
}

// NavRecord is one line from nav.jsonl.
type NavRecord struct {
	V          int    `json:"v"`
	T          int64  `json:"t"`
	TBrowser   int64  `json:"t_browser"`
	Tab        int64  `json:"tab"`
	Frame      int64  `json:"frame"`
	Kind       string `json:"kind"`
	URL        string `json:"url"`
	Transition string `json:"transition"`
}

// Segment is one line from transcript.jsonl.
type Segment struct {
	V    int    `json:"v"`
	T    int64  `json:"t"`
	Text string `json:"text"`
}

// Meta is meta.json.
type Meta struct {
	SchemaVersion int      `json:"schema_version"`
	Session       string   `json:"session"`
	Ref           string   `json:"ref"`
	AgentID       string   `json:"agentId"`
	StartedAt     string   `json:"started_at"`
	EndedAt       string   `json:"ended_at,omitempty"`
	ClockOffsetMs int64    `json:"clock_offset_ms"`
	Layers        []string `json:"layers"`
	CapsHit       []string `json:"caps_hit"`
	// Open is true until the recording ends.
	Open bool `json:"open,omitempty"`
}

// Inputs bundles all input layers for [Stitch].
type Inputs struct {
	Events     []EventRecord
	DOM        []DOMRecord
	Net        []NetRecord
	Nav        []NavRecord
	Transcript []Segment
	Meta       Meta
}

// ---------- step output types ----------

// StepDOM is the dom object inside a step.
// When a dom record was matched, Action/Page/El and optional fields are set;
// Reason is empty. When no match was found, Reason is set and all other fields
// are zero/nil — this serialises as {"reason":"…"} per §6.
type StepDOM struct {
	// Matched fields (copied from DOMRecord; no t_browser/tab/frame_id).
	Action      string   `json:"action,omitempty"`
	Page        *DOMPage `json:"page,omitempty"`
	El          *DOMEl   `json:"el,omitempty"`
	X           *int     `json:"x,omitempty"`
	Y           *int     `json:"y,omitempty"`
	Button      *int     `json:"button,omitempty"`
	ValueLen    *int     `json:"value_len,omitempty"`
	Kind        *string  `json:"kind,omitempty"`
	OptionIndex *int     `json:"option_index,omitempty"`
	OptionCount *int     `json:"option_count,omitempty"`
	Checked     *bool    `json:"checked,omitempty"`
	Key         *string  `json:"key,omitempty"`

	// Miss reason — only set when no match.
	Reason string `json:"reason,omitempty"`
}

// DOMEl is the element sub-object inside a StepDOM (matches DOMElement exactly
// but lives under a separate type to keep the export schema self-contained).
type DOMEl = DOMElement

// StepFrames holds the nearest screenshot frame paths before/after the step.
type StepFrames struct {
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

// NarrationEntry is one transcript segment attributed to a step.
type NarrationEntry struct {
	T    int64  `json:"t"`
	Text string `json:"text"`
}

// Step is one line of steps.jsonl (schema v1).
// The final synthetic "unattributed" step uses I=-1, Action="unattributed", no DOM.
//
// X, Y, Button, Key, Len carry the raw input-event coordinates/key/length. They
// are included in the §6 allowlist and are required for degraded timeline rendering
// (e.g. "click at (x,y)") when dom matching fails and the element coords are absent.
type Step struct {
	V         int              `json:"v"`
	I         int              `json:"i"`
	T         int64            `json:"t"`
	Action    string           `json:"action"`
	X         *int             `json:"x,omitempty"`
	Y         *int             `json:"y,omitempty"`
	Button    *int             `json:"button,omitempty"`
	Key       string           `json:"key,omitempty"`
	Len       *int             `json:"len,omitempty"`
	DOM       *StepDOM         `json:"dom,omitempty"`
	Net       []NetRecord      `json:"net"`
	Frames    StepFrames       `json:"frames"`
	Narration []NarrationEntry `json:"narration"`
}

// Steps is the ordered list of stitched steps plus metadata about unattributed net.
type Steps struct {
	Steps        []Step
	Unattributed []NetRecord
}
