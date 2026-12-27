package export

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Run is the stop-time export (API.md §6): load the raw layers from dir, stitch steps, write
// steps.jsonl and timeline.md next to them. It never widens the raw layers; it narrows one: a
// typing burst into a secret field loses its length in events.jsonl too.
func Run(dir string) error {
	in, err := LoadInputs(dir)
	if err != nil {
		return fmt.Errorf("load: %w", err)
	}
	steps, err := Stitch(in)
	if err != nil {
		return fmt.Errorf("stitch: %w", err)
	}
	secret := map[int64]bool{}
	for _, s := range steps.Steps {
		if s.Action == "typed" && s.DOM != nil && s.DOM.El != nil && s.DOM.El.Sensitive {
			secret[s.T] = true
		}
	}
	if err := dropSecretLengths(filepath.Join(dir, "events.jsonl"), secret); err != nil {
		return fmt.Errorf("events: %w", err)
	}
	f, err := os.OpenFile(filepath.Join(dir, "steps.jsonl"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	for _, s := range steps.Steps {
		if err := enc.Encode(s); err != nil {
			_ = f.Close()
			return err
		}
	}
	if len(steps.Unattributed) > 0 {
		if err := enc.Encode(map[string]any{"v": 1, "i": -1, "action": "unattributed", "net": steps.Unattributed}); err != nil {
			_ = f.Close()
			return err
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	md := RenderTimeline(in.Meta, steps, in.Transcript)
	return os.WriteFile(filepath.Join(dir, "timeline.md"), []byte(md), 0o640)
}

// dropSecretLengths rewrites events.jsonl without `len` on the typed records at the given times.
// Other lines are copied byte for byte; the file is replaced atomically.
func dropSecretLengths(path string, at map[int64]bool) error {
	if len(at) == 0 {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var out bytes.Buffer
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := sc.Bytes()
		var ev EventRecord
		if json.Unmarshal(line, &ev) == nil && ev.Type == "typed" && at[ev.T] {
			var m map[string]any
			if err := json.Unmarshal(line, &m); err != nil {
				return err
			}
			delete(m, "len")
			if line, err = json.Marshal(m); err != nil {
				return err
			}
		}
		out.Write(line)
		out.WriteByte('\n')
	}
	if err := sc.Err(); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out.Bytes(), 0o640); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
