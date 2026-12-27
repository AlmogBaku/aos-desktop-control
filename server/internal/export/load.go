package export

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// LoadInputs reads all layer files from a recording directory and returns
// assembled Inputs. Missing files are treated as empty layers.
func LoadInputs(dir string) (Inputs, error) {
	var in Inputs

	// meta.json
	if b, err := os.ReadFile(filepath.Join(dir, "meta.json")); err == nil {
		if err := json.Unmarshal(b, &in.Meta); err != nil {
			return in, fmt.Errorf("meta.json: %w", err)
		}
	}

	// events.jsonl
	events, err := readJSONL[EventRecord](filepath.Join(dir, "events.jsonl"))
	if err != nil {
		return in, err
	}
	in.Events = events

	// dom.jsonl
	dom, err := readJSONL[DOMRecord](filepath.Join(dir, "dom.jsonl"))
	if err != nil {
		return in, err
	}
	in.DOM = dom

	// net.jsonl
	net, err := readJSONL[NetRecord](filepath.Join(dir, "net.jsonl"))
	if err != nil {
		return in, err
	}
	in.Net = net

	// nav.jsonl
	nav, err := readJSONL[NavRecord](filepath.Join(dir, "nav.jsonl"))
	if err != nil {
		return in, err
	}
	in.Nav = nav

	// transcript.jsonl
	transcript, err := readJSONL[Segment](filepath.Join(dir, "transcript.jsonl"))
	if err != nil {
		return in, err
	}
	// The pieces of speech come back in any order.
	sort.SliceStable(transcript, func(i, j int) bool { return transcript[i].T < transcript[j].T })
	in.Transcript = transcript

	return in, nil
}

// readJSONL reads a newline-delimited JSON file into a slice of T.
// Non-existent or empty files return a nil slice and no error.
// Malformed lines are silently skipped.
func readJSONL[T any](path string) ([]T, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer f.Close() //nolint:errcheck

	var out []T
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	ln := 0
	for sc.Scan() {
		ln++
		line := sc.Text()
		if len(line) == 0 {
			continue
		}
		var rec T
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			// The recorder is the sole writer: an undecodable line is a bug, never data to skip.
			return nil, fmt.Errorf("%s:%d: %w", filepath.Base(path), ln, err)
		}
		out = append(out, rec)
	}
	return out, sc.Err()
}
