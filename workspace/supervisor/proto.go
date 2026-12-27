package supervisor

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// API.md §4/§5: newline-delimited JSON on both sockets; per-line and per-record limits;
// records from the shim are validated field by field — known fields only, enums, bounded
// strings — before anything is forwarded to the recorder. A record that fails is dropped.

const (
	MaxLineBytes          = 16 * 1024
	MaxStringCodePts      = 80
	MaxURLBytes           = 2 * 1024
	MaxHostBytes          = 253
	MaxRecordsPerSec      = 50
	MaxRecordsPerRun      = 20_000
	MaxBytesPerRun        = 64 * 1024 * 1024
	SchemaVersion         = 1
	maxHookKeys           = 6
	maxHeaderNames        = 64
	maxRedirects          = 16
	maxBodyShapeDepth     = 8
	maxShapeKeysTotal     = 512
	maxShapeKeysPerObject = 64 // §7: the reducer keeps ≤ 64 keys per object (plus a "…" marker)
)

var (
	ErrLine   = errors.New("line rejected")
	ErrSchema = errors.New("schema rejected")
)

// §7 reduced shapes the supervisor enforces (the extension applies them; a compromised extension
// must not be able to smuggle values through): URL type, text-as-label rule, token rule.
var (
	// scheme://host[/path][?k=…&k=…] — query VALUES are always the literal "…", no fragment, no userinfo.
	reducedURLRe = regexp.MustCompile(`^[a-z][a-z0-9+.-]*:(//[^/?#@\s]{1,253}(/[^/?#\s]*)*(\?[^=&#\s]+=…(&[^=&#\s]+=…)*)?)?$`)
	// segment-internal: a run the reducer replaces wherever it sits inside a path segment
	opaqueRunRe  = regexp.MustCompile(`\d{4,}|[0-9a-f]{16,}|[A-Za-z0-9_-]{24,}`)
	digitRe      = regexp.MustCompile(`\d`)
	wordSegRe    = regexp.MustCompile(`^[A-Za-z0-9_-]+$`) // the 16/3 rule applies to word segments only (§7)
	textRoles    = set("button", "link", "tab", "checkbox", "radio", "switch", "heading", "columnheader")
	editableTags = set("input", "textarea", "select")
	tokenDigitRe = regexp.MustCompile(`\d{4,}`)
)

// reducedURL: parses as the §7 URL type and contains no segment the reducer would have replaced.
func reducedURL(s string) bool {
	if !reducedURLRe.MatchString(s) {
		return false
	}
	if strings.Contains(s, "%") || strings.Contains(s, "@") {
		return false
	}
	rest := s
	if i := strings.Index(rest, "://"); i >= 0 {
		rest = rest[i+3:]
		if j := strings.Index(rest, "/"); j >= 0 {
			rest = rest[j:]
		} else {
			rest = ""
		}
	}
	if q := strings.Index(rest, "?"); q >= 0 {
		rest = rest[:q] // query values are the literal "…" by the regex above
	}
	for _, seg := range strings.FieldsFunc(rest, func(r rune) bool { return r == '/' || r == ';' }) {
		if !reducedSegment(seg) {
			return false
		}
	}
	return true
}

// reducedSegment mirrors the extension's path-segment reducer (§7): a ≥ 4-digit run, a ≥ 16 hex
// run, a ≥ 24 word run, or ≥ 16 chars holding ≥ 3 digits would have become {n}/{id}.
func reducedSegment(seg string) bool {
	if seg == "{id}" || seg == "{n}" {
		return true
	}
	if opaqueRunRe.MatchString(seg) {
		return false
	}
	if len(seg) >= 16 && wordSegRe.MatchString(seg) && len(digitRe.FindAllString(seg, 3)) >= 3 {
		return false
	}
	return true
}

// reducedToken: an element id or hook value with the §7 token rule applied (no long digit runs,
// no opaque tokens, no %/@).
func reducedToken(s string) bool {
	if s == "" || s == "{id}" {
		return true
	}
	return !strings.Contains(s, "%") && !strings.Contains(s, "@") && reducedSegment(s)
}

var (
	domActions   = set("click", "type", "select", "toggle", "submit", "key")
	domKeys      = set("Enter", "Tab", "Escape")
	netTypes     = set("main_frame", "sub_frame", "xmlhttprequest", "websocket")
	navKinds     = set("committed", "history")
	bodyKinds    = set("json", "form", "raw", "text", "skipped", "truncated", "undecodable")
	hookKeys     = set("data-testid", "data-test", "data-test-id", "data-cy", "data-qa", "data-automation-id")
	ctlAcks      = set("start", "stop")
	methodRe     = regexp.MustCompile(`^[A-Z]{3,10}$`)
	keyGrammarRe = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$-]{0,63}$|^<dynamic-key>$|^…$`)
)

func set(items ...string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, s := range items {
		m[s] = true
	}
	return m
}

// Command is what the recorder sends on workspace.sock (API.md §4 grammar).
type Command struct {
	Cmd    string `json:"cmd"`
	Nonce  string `json:"nonce,omitempty"`
	Action string `json:"action,omitempty"`
	T0     int64  `json:"t0,omitempty"`
}

// ParseCommand accepts exactly the five grammar forms and nothing else.
func ParseCommand(line []byte) (Command, error) {
	if len(line) > MaxLineBytes {
		return Command{}, ErrLine
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(line, &raw); err != nil {
		return Command{}, ErrLine
	}
	var c Command
	if err := json.Unmarshal(line, &c); err != nil {
		return Command{}, ErrLine
	}
	allowed := map[string]bool{"cmd": true}
	switch c.Cmd {
	case "lease":
		allowed["nonce"] = true
		if !nonceRe.MatchString(c.Nonce) {
			return Command{}, ErrLine
		}
	case "reset", "status":
	case "record":
		allowed["action"] = true
		switch c.Action {
		case "start":
			allowed["nonce"], allowed["t0"] = true, true
			if !nonceRe.MatchString(c.Nonce) || c.T0 <= 0 {
				return Command{}, ErrLine
			}
		case "stop":
		default:
			return Command{}, ErrLine
		}
	default:
		return Command{}, ErrLine
	}
	for k := range raw {
		if !allowed[k] {
			return Command{}, ErrLine
		}
	}
	return c, nil
}

// Record is a validated, nonce-stripped layer record ready to forward. Layer ∈ dom|net|nav|ctl.
type Record struct {
	Layer string
	Nonce string
	Body  map[string]any // re-marshalled by the caller; nonce already removed
}

// ValidateRecord enforces API.md §5 for records arriving from the shim.
func ValidateRecord(line []byte) (Record, error) {
	if len(line) > MaxLineBytes {
		return Record{}, ErrLine
	}
	var body map[string]any
	if err := json.Unmarshal(line, &body); err != nil {
		return Record{}, ErrLine
	}
	if v, ok := body["v"].(float64); !ok || v != SchemaVersion {
		return Record{}, fmt.Errorf("%w: v", ErrSchema)
	}
	layer, _ := body["layer"].(string)
	nonce, _ := body["nonce"].(string)
	delete(body, "nonce")
	var err error
	switch layer {
	case "ctl":
		err = validateCtl(body)
	case "dom":
		err = validateDom(body)
	case "net":
		err = validateNet(body)
	case "nav":
		err = validateNav(body)
	default:
		return Record{}, fmt.Errorf("%w: layer", ErrSchema)
	}
	if err != nil {
		return Record{}, err
	}
	return Record{Layer: layer, Nonce: nonce, Body: body}, nil
}

// --- per-layer validators ---------------------------------------------------------------

func validateCtl(b map[string]any) error {
	if err := onlyKeys(b, "v", "layer", "hello", "ack", "t_browser"); err != nil {
		return err
	}
	if _, ok := b["hello"]; ok {
		if b["hello"] != true {
			return fmt.Errorf("%w: hello", ErrSchema)
		}
	} else if a, _ := b["ack"].(string); !ctlAcks[a] {
		return fmt.Errorf("%w: ack", ErrSchema)
	}
	return finiteNumber(b, "t_browser", true)
}

func validateDom(b map[string]any) error {
	if err := onlyKeys(b, "v", "layer", "t_browser", "tab", "frame_id", "action", "page", "el",
		"x", "y", "sx", "sy", "button", "dpr", "value_len", "kind", "option_index", "option_count",
		"checked", "key", "ctrl", "alt", "shift", "meta"); err != nil {
		return err
	}
	action, _ := b["action"].(string)
	if !domActions[action] {
		return fmt.Errorf("%w: action", ErrSchema)
	}
	for _, k := range []string{"t_browser", "tab", "frame_id"} {
		if err := finiteNumber(b, k, true); err != nil {
			return err
		}
	}
	for _, k := range []string{"x", "y", "sx", "sy", "button", "dpr", "value_len", "option_index", "option_count"} {
		if err := finiteNumber(b, k, false); err != nil {
			return err
		}
	}
	for _, k := range []string{"checked", "ctrl", "alt", "shift", "meta"} {
		if v, ok := b[k]; ok {
			if _, isBool := v.(bool); !isBool {
				return fmt.Errorf("%w: %s", ErrSchema, k)
			}
		}
	}
	if err := boundedString(b, "kind", false); err != nil {
		return err
	}
	if k, ok := b["key"]; ok {
		if ks, isStr := k.(string); !isStr || !domKeys[ks] {
			return fmt.Errorf("%w: key", ErrSchema)
		}
	}
	page, ok := b["page"].(map[string]any)
	if !ok {
		return fmt.Errorf("%w: page", ErrSchema)
	}
	if err := onlyKeys(page, "top", "url", "title"); err != nil {
		return err
	}
	if _, isBool := page["top"].(bool); !isBool {
		return fmt.Errorf("%w: page.top", ErrSchema)
	}
	if err := boundedURL(page, "url", true); err != nil {
		return err
	}
	if err := boundedString(page, "title", false); err != nil {
		return err
	}
	el, ok := b["el"].(map[string]any)
	if !ok {
		return fmt.Errorf("%w: el", ErrSchema)
	}
	if err := onlyKeys(el, "role", "name", "tag", "id", "attr_name", "type", "hooks", "label",
		"placeholder", "text", "href", "box", "sensitive", "option_index", "option_count"); err != nil {
		return err
	}
	for _, k := range []string{"role", "name", "tag", "id", "attr_name", "type", "label", "placeholder", "text"} {
		if err := boundedString(el, k, k == "role" || k == "tag"); err != nil {
			return err
		}
	}
	if err := boundedURL(el, "href", false); err != nil {
		return err
	}
	if _, isBool := el["sensitive"].(bool); !isBool {
		return fmt.Errorf("%w: el.sensitive", ErrSchema)
	}
	// §5/§7 text-as-label rule: text only on non-editable label roles and never on `type` (a type
	// record is value-bearing by construction); a button's text labels it on click and on Enter alike.
	if _, hasText := el["text"]; hasText {
		tag, _ := el["tag"].(string)
		role, _ := el["role"].(string)
		if editableTags[tag] || !textRoles[role] || action == "type" {
			return fmt.Errorf("%w: text on a value-bearing element", ErrSchema)
		}
	}
	if v, ok := el["id"].(string); ok && !reducedToken(v) {
		return fmt.Errorf("%w: el.id not reduced", ErrSchema)
	}
	if el["sensitive"] == true {
		for _, k := range []string{"text", "placeholder"} {
			if _, present := el[k]; present {
				return fmt.Errorf("%w: sensitive el carries %s", ErrSchema, k)
			}
		}
		if _, present := b["value_len"]; present {
			return fmt.Errorf("%w: sensitive el carries value_len", ErrSchema)
		}
	}
	if hooks, ok := el["hooks"].(map[string]any); ok {
		if len(hooks) > maxHookKeys {
			return fmt.Errorf("%w: hooks", ErrSchema)
		}
		for k := range hooks {
			if !hookKeys[k] {
				return fmt.Errorf("%w: hooks key", ErrSchema)
			}
			if err := boundedString(hooks, k, false); err != nil {
				return err
			}
			if v, ok := hooks[k].(string); ok && !reducedToken(v) {
				return fmt.Errorf("%w: hooks value not reduced", ErrSchema)
			}
		}
	} else if _, present := el["hooks"]; present {
		return fmt.Errorf("%w: hooks", ErrSchema)
	}
	if box, present := el["box"]; present && box != nil {
		arr, ok := box.([]any)
		if !ok || len(arr) != 4 {
			return fmt.Errorf("%w: box", ErrSchema)
		}
		for _, v := range arr {
			if f, ok := v.(float64); !ok || math.IsNaN(f) || math.IsInf(f, 0) {
				return fmt.Errorf("%w: box", ErrSchema)
			}
		}
	}
	for _, k := range []string{"option_index", "option_count"} {
		if err := finiteNumber(el, k, false); err != nil {
			return err
		}
	}
	return nil
}

func validateNet(b map[string]any) error {
	if err := onlyKeys(b, "v", "layer", "t_browser", "tab", "frame", "req", "method", "type", "url",
		"initiator", "t_start", "t_end", "status", "req_headers", "resp_headers", "resp_type",
		"req_body", "resp_body", "redirects", "error"); err != nil {
		return err
	}
	for _, k := range []string{"t_browser", "tab", "frame", "t_start"} {
		if err := finiteNumber(b, k, true); err != nil {
			return err
		}
	}
	for _, k := range []string{"t_end", "status"} {
		if err := finiteNumber(b, k, false); err != nil {
			return err
		}
	}
	if m, _ := b["method"].(string); !methodRe.MatchString(m) {
		return fmt.Errorf("%w: method", ErrSchema)
	}
	if ty, _ := b["type"].(string); !netTypes[ty] {
		return fmt.Errorf("%w: type", ErrSchema)
	}
	for _, k := range []string{"req", "resp_type", "error"} {
		if err := boundedString(b, k, k == "req"); err != nil {
			return err
		}
	}
	if err := boundedURL(b, "url", true); err != nil {
		return err
	}
	if err := boundedURL(b, "initiator", false); err != nil {
		return err
	}
	for _, k := range []string{"req_headers", "resp_headers"} {
		if err := headerNames(b, k); err != nil {
			return err
		}
	}
	for _, k := range []string{"req_body", "resp_body"} {
		if err := bodyShape(b, k); err != nil {
			return err
		}
	}
	if r, present := b["redirects"]; present {
		arr, ok := r.([]any)
		if !ok || len(arr) > maxRedirects {
			return fmt.Errorf("%w: redirects", ErrSchema)
		}
		for _, item := range arr {
			hop, ok := item.(map[string]any)
			if !ok {
				return fmt.Errorf("%w: redirects", ErrSchema)
			}
			if err := onlyKeys(hop, "status", "to"); err != nil {
				return err
			}
			if err := finiteNumber(hop, "status", true); err != nil {
				return err
			}
			if err := boundedURL(hop, "to", true); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateNav(b map[string]any) error {
	if err := onlyKeys(b, "v", "layer", "t_browser", "tab", "frame", "kind", "url", "transition"); err != nil {
		return err
	}
	for _, k := range []string{"t_browser", "tab", "frame"} {
		if err := finiteNumber(b, k, true); err != nil {
			return err
		}
	}
	if k, _ := b["kind"].(string); !navKinds[k] {
		return fmt.Errorf("%w: kind", ErrSchema)
	}
	if err := boundedURL(b, "url", true); err != nil {
		return err
	}
	return boundedString(b, "transition", false)
}

// --- helpers -----------------------------------------------------------------------------

func onlyKeys(m map[string]any, allowed ...string) error {
	ok := set(allowed...)
	for k := range m {
		if !ok[k] {
			return fmt.Errorf("%w: unknown field %q", ErrSchema, k)
		}
	}
	return nil
}

func finiteNumber(m map[string]any, key string, required bool) error {
	v, present := m[key]
	if !present {
		if required {
			return fmt.Errorf("%w: %s missing", ErrSchema, key)
		}
		return nil
	}
	f, ok := v.(float64)
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
		return fmt.Errorf("%w: %s", ErrSchema, key)
	}
	return nil
}

// boundedString: ≤ 80 code points, no control/format characters (§7 "page strings").
func boundedString(m map[string]any, key string, required bool) error {
	v, present := m[key]
	if !present {
		if required {
			return fmt.Errorf("%w: %s missing", ErrSchema, key)
		}
		return nil
	}
	s, ok := v.(string)
	if !ok || !utf8.ValidString(s) || utf8.RuneCountInString(s) > MaxStringCodePts {
		return fmt.Errorf("%w: %s", ErrSchema, key)
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return fmt.Errorf("%w: %s control char", ErrSchema, key)
		}
	}
	return nil
}

// boundedURL: URL-typed fields (§7 URL type) — ≤ 2 KiB, host ≤ 253 bytes, printable, no whitespace/controls.
func boundedURL(m map[string]any, key string, required bool) error {
	v, present := m[key]
	if !present {
		if required {
			return fmt.Errorf("%w: %s missing", ErrSchema, key)
		}
		return nil
	}
	s, ok := v.(string)
	if !ok || !utf8.ValidString(s) || len(s) > MaxURLBytes {
		return fmt.Errorf("%w: %s", ErrSchema, key)
	}
	if s == "" { // optional URL fields (href) may be empty
		return nil
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.IsSpace(r) {
			return fmt.Errorf("%w: %s control/space", ErrSchema, key)
		}
	}
	if i := strings.Index(s, "://"); i >= 0 {
		rest := s[i+3:]
		host := rest
		if j := strings.IndexAny(rest, "/?"); j >= 0 {
			host = rest[:j]
		}
		if len(host) > MaxHostBytes || strings.Contains(host, "@") {
			return fmt.Errorf("%w: %s host", ErrSchema, key)
		}
	}
	if !reducedURL(s) {
		return fmt.Errorf("%w: %s not reduced", ErrSchema, key)
	}
	return nil
}

func headerNames(m map[string]any, key string) error {
	v, present := m[key]
	if !present {
		return nil
	}
	arr, ok := v.([]any)
	if !ok || len(arr) > maxHeaderNames {
		return fmt.Errorf("%w: %s", ErrSchema, key)
	}
	for _, item := range arr {
		s, ok := item.(string)
		if !ok || len(s) == 0 || len(s) > MaxStringCodePts {
			return fmt.Errorf("%w: %s", ErrSchema, key)
		}
		for _, r := range s {
			if r == ':' || r == '=' || unicode.IsSpace(r) || unicode.IsControl(r) {
				return fmt.Errorf("%w: %s looks like a header value", ErrSchema, key)
			}
		}
	}
	return nil
}

// bodyShape accepts {kind, shape?, size?, fields?} where shape is a key skeleton (§7): objects with
// grammar-conforming keys whose leaves are type names, arrays of one union element, or "…".
func bodyShape(m map[string]any, key string) error {
	v, present := m[key]
	if !present {
		return nil
	}
	body, ok := v.(map[string]any)
	if !ok {
		return fmt.Errorf("%w: %s", ErrSchema, key)
	}
	if err := onlyKeys(body, "kind", "shape", "size", "fields"); err != nil {
		return err
	}
	kind, _ := body["kind"].(string)
	if !bodyKinds[kind] {
		return fmt.Errorf("%w: %s.kind", ErrSchema, key)
	}
	if err := finiteNumber(body, "size", false); err != nil {
		return err
	}
	if f, present := body["fields"]; present {
		arr, ok := f.([]any)
		if !ok || len(arr) > maxHeaderNames {
			return fmt.Errorf("%w: %s.fields", ErrSchema, key)
		}
		for _, item := range arr {
			s, ok := item.(string)
			if !ok || !keyGrammarRe.MatchString(s) {
				return fmt.Errorf("%w: %s.fields", ErrSchema, key)
			}
		}
	}
	if s, present := body["shape"]; present {
		count := 0
		if err := skeletonOK(s, 0, &count); err != nil {
			return fmt.Errorf("%w: %s.shape: %v", ErrSchema, key, err)
		}
	}
	return nil
}

func skeletonOK(v any, depth int, count *int) error {
	if depth > maxBodyShapeDepth {
		return errors.New("too deep")
	}
	switch t := v.(type) {
	case string:
		switch t {
		case "string", "number", "boolean", "null", "…", "unparsable":
			return nil
		}
		return fmt.Errorf("leaf %q is not a type name", t)
	case []any:
		if len(t) > 1 {
			return errors.New("array shape must be a single union element")
		}
		for _, item := range t {
			if err := skeletonOK(item, depth+1, count); err != nil {
				return err
			}
		}
		return nil
	case map[string]any:
		mv, marked := t["…"]
		if marked && mv != "…" {
			return errors.New("… marker must carry the literal …") // never a slot for a nested shape
		}
		if len(t) > maxShapeKeysPerObject+1 || (len(t) > maxShapeKeysPerObject && !marked) {
			return errors.New("too many keys in one object") // the reducer keeps 64 keys plus its "…" marker
		}
		for k, item := range t {
			*count++
			if *count > maxShapeKeysTotal {
				return errors.New("too many keys")
			}
			if !keyGrammarRe.MatchString(k) {
				return fmt.Errorf("key %q outside grammar", k)
			}
			if err := skeletonOK(item, depth+1, count); err != nil {
				return err
			}
		}
		return nil
	}
	return errors.New("unexpected shape node")
}
