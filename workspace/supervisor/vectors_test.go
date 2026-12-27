package supervisor

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// The extension reduces; the supervisor is the gate that lets only reduced shapes through
// (API.md §9). Executing the vector file here means: every `out` the extension is required to
// produce passes the gate, and every raw `in` that differs from its `out` is refused by it.
func TestRedactionVectorsAgainstTheGate(t *testing.T) {
	raw, err := os.ReadFile("../../vectors/redact.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Vectors []struct {
			Fn  string          `json:"fn"`
			In  json.RawMessage `json:"in"`
			Out json.RawMessage `json:"out"`
		} `json:"vectors"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for i, v := range file.Vectors {
		var in, out string
		hasControl := func(s string) bool {
			for _, r := range s {
				if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
					return true
				}
			}
			return false
		}
		_ = json.Unmarshal(v.In, &in)
		_ = json.Unmarshal(v.Out, &out)
		switch v.Fn {
		case "reduceUrl":
			seen[v.Fn]++
			if !reducedURL(out) {
				t.Errorf("vector %d %s: reduced output refused: %q", i, v.Fn, out)
			}
			if in != out && reducedURL(in) {
				t.Errorf("vector %d %s: raw input accepted: %q", i, v.Fn, in)
			}
		case "reduceToken":
			seen[v.Fn]++
			if !reducedToken(out) {
				t.Errorf("vector %d %s: reduced output refused: %q", i, v.Fn, out)
			}
			if in != out && reducedToken(in) {
				t.Errorf("vector %d %s: raw input accepted: %q", i, v.Fn, in)
			}
		case "capText":
			seen[v.Fn]++
			if utf8.RuneCountInString(out) > MaxStringCodePts || hasControl(out) {
				t.Errorf("vector %d %s: output not a capped printable string: %q", i, v.Fn, out)
			}
			// the gate must refuse every raw input that differs by more than whitespace normalisation
			if in != out && strings.Join(strings.Fields(in), " ") != out {
				if err := boundedString(map[string]any{"s": in}, "s", true); err == nil {
					t.Errorf("vector %d %s: raw input passes the gate: %q", i, v.Fn, in)
				}
			}
		case "headerNames":
			seen[v.Fn]++
			var names []string
			if err := json.Unmarshal(v.Out, &names); err != nil {
				t.Errorf("vector %d headerNames: %v", i, err)
			}
			arr := make([]any, len(names))
			for k, n := range names {
				arr[k] = n
			}
			if err := headerNames(map[string]any{"h": arr}, "h"); err != nil {
				t.Errorf("vector %d headerNames: refused: %v", i, err)
			}
			var rawIn any
			_ = json.Unmarshal(v.In, &rawIn)
			if err := headerNames(map[string]any{"h": rawIn}, "h"); err == nil {
				t.Errorf("vector %d headerNames: raw name/value pairs accepted", i)
			}
		case "skeleton", "reduceFormData":
			seen[v.Fn]++
			var body map[string]any
			out := v.Out
			if v.Fn == "skeleton" {
				out = []byte(`{"kind":"json","shape":` + string(v.Out) + `}`)
			}
			if err := json.Unmarshal(out, &body); err != nil {
				t.Errorf("vector %d %s: %v", i, v.Fn, err)
				continue
			}
			if err := bodyShape(map[string]any{"b": body}, "b"); err != nil {
				t.Errorf("vector %d %s: reduced body refused: %v", i, v.Fn, err)
			}
			if string(v.In) == string(v.Out) {
				continue // an already-reduced input (e.g. an empty array) has nothing to refuse
			}
			var rawIn map[string]any
			if v.Fn == "skeleton" {
				_ = json.Unmarshal([]byte(`{"kind":"json","shape":`+string(v.In)+`}`), &rawIn)
			} else {
				_ = json.Unmarshal([]byte(`{"kind":"form","fields":`+string(v.In)+`}`), &rawIn)
			}
			if err := bodyShape(map[string]any{"b": rawIn}, "b"); err == nil {
				t.Errorf("vector %d %s: raw body with values accepted", i, v.Fn)
			}
		case "isSensitiveKey":
			seen[v.Fn]++ // an extension-side predicate; the gate sees only its effect (fields omitted)
		default:
			t.Errorf("vector %d: unknown fn %q", i, v.Fn)
		}
	}
	// gate invariants at the key-cap boundary (not reducer outputs, so not vectors)
	big := func(n int, marker any) map[string]any {
		m := map[string]any{}
		for i := 0; i < n; i++ {
			m[fmt.Sprintf("k%d", i)] = "string"
		}
		if marker != nil {
			m["…"] = marker
		}
		return map[string]any{"kind": "json", "shape": m}
	}
	if err := bodyShape(map[string]any{"b": big(64, "…")}, "b"); err != nil {
		t.Errorf("64 keys + marker refused: %v", err)
	}
	for name, body := range map[string]any{"65 keys without marker": big(65, nil), "65 keys + marker": big(65, "…"),
		"marker carrying a nested shape": big(64, map[string]any{"x": "string"})} {
		if err := bodyShape(map[string]any{"b": body}, "b"); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	for _, fn := range []string{"reduceUrl", "reduceToken", "capText", "headerNames", "skeleton", "reduceFormData", "isSensitiveKey"} {
		if seen[fn] == 0 {
			t.Errorf("no vectors executed for %s", fn)
		}
	}
}
