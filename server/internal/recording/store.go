package recording

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/AlmogBaku/aos-desktop-control/server/internal/export"
)

// Store is the folder that holds every recording: <Dir>/<ref>/<recording>/.
type Store struct {
	Dir string
	// Transcribe turns a piece of speech into text; nil means that recordings have no voice.
	Transcribe func(ctx context.Context, name string, audio []byte) (string, error)
	Log        *zap.SugaredLogger
}

var (
	idRe    = regexp.MustCompile(`^[a-z0-9-]{1,40}/session-\d{8}-\d{6}$`)
	frameRe = regexp.MustCompile(`^\d{6}\.png$`)

	// ErrUnknown is also the answer for another agent's recording.
	ErrUnknown = errors.New("unknown recording")
)

func (s *Store) newDir(ref string, now time.Time) (id, dir string, err error) {
	base := filepath.Join(s.Dir, ref)
	if err := os.MkdirAll(base, dirMode); err != nil {
		return "", "", fmt.Errorf("recording: %w", err)
	}
	// The id has whole seconds, so a second one in the same second takes the next.
	for i := range 5 {
		id = "session-" + now.Add(time.Duration(i)*time.Second).UTC().Format("20060102-150405")
		dir = filepath.Join(base, id)
		if err = os.Mkdir(dir, dirMode); err == nil {
			break
		}
	}
	if err != nil {
		return "", "", fmt.Errorf("recording: %w", err)
	}
	for _, sub := range []string{"frames", "audio"} {
		if err := os.Mkdir(filepath.Join(dir, sub), dirMode); err != nil {
			return "", "", fmt.Errorf("recording: %w", err)
		}
	}
	return id, dir, nil
}

func writeMeta(dir string, m export.Meta) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "meta.json"), b, fileMode)
}

func readMeta(dir string) (export.Meta, error) {
	var m export.Meta
	b, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		return m, err
	}
	return m, json.Unmarshal(b, &m)
}

func (s *Store) finish(dir string, m export.Meta) {
	if err := writeMeta(dir, m); err != nil {
		s.Log.Warnw("recording meta failed", "dir", dir, "error", err)
	}
	if err := export.Run(dir); err != nil {
		s.Log.Warnw("recording export failed", "dir", dir, "error", err)
	}
}

func (s *Store) each(do func(dir string, m export.Meta)) {
	dirs, _ := filepath.Glob(filepath.Join(s.Dir, "*", "session-*"))
	for _, dir := range dirs {
		if m, err := readMeta(dir); err == nil {
			do(dir, m)
		}
	}
}

// Recover finishes the recordings that a crash cut off.
func (s *Store) Recover() {
	s.each(func(dir string, m export.Meta) {
		if !m.Open {
			return
		}
		m.Open, m.EndedAt = false, time.Now().UTC().Format(time.RFC3339Nano)
		m.CapsHit = append(m.CapsHit, "cut off")
		s.finish(dir, m)
		s.Log.Infow("finished a recording that was cut off", "recording", m.Session)
	})
}

// Purge deletes the pictures and the audio of recordings older than keep. The text stays.
func (s *Store) Purge(keep time.Duration, now time.Time) {
	s.each(func(dir string, m export.Meta) {
		ended, err := time.Parse(time.RFC3339Nano, m.EndedAt)
		if m.Open || err != nil || now.Sub(ended) < keep {
			return
		}
		for _, sub := range []string{"frames", "audio"} {
			if err := os.RemoveAll(filepath.Join(dir, sub)); err != nil {
				s.Log.Warnw("old pictures and audio stay", "dir", dir, "error", err)
			}
		}
	})
}

// Info is one recording in a list.
type Info struct {
	ID      string `json:"recording"`
	Started string `json:"started"`
	Ended   string `json:"ended,omitempty"`
}

// List is an agent's own recordings under one name, or all of them, newest first.
func (s *Store) List(agent, name string) []Info {
	out := []Info{}
	s.each(func(dir string, m export.Meta) {
		if m.AgentID == agent && (name == "" || m.Ref == name) {
			out = append(out, Info{ID: m.Ref + "/" + filepath.Base(dir), Started: m.StartedAt, Ended: m.EndedAt})
		}
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Started > out[j].Started })
	return out
}

func (s *Store) own(agent, id string) (string, error) {
	if !idRe.MatchString(id) {
		return "", ErrUnknown
	}
	dir := filepath.Join(s.Dir, filepath.FromSlash(id))
	if m, err := readMeta(dir); err != nil || m.AgentID != agent {
		return "", ErrUnknown
	}
	return dir, nil
}

// Read is a finished recording's timeline and the names of its pictures.
func (s *Store) Read(agent, id string) (string, []string, error) {
	dir, err := s.own(agent, id)
	if err != nil {
		return "", nil, err
	}
	text, err := os.ReadFile(filepath.Join(dir, "timeline.md"))
	if err != nil {
		return "", nil, errors.New("the recording is still open")
	}
	var frames []string
	entries, _ := os.ReadDir(filepath.Join(dir, "frames"))
	for _, e := range entries {
		frames = append(frames, strings.TrimSpace(e.Name()))
	}
	return string(text), frames, nil
}

// Picture is one of a recording's screenshots.
func (s *Store) Picture(agent, id, frame string) ([]byte, error) {
	dir, err := s.own(agent, id)
	if err != nil {
		return nil, err
	}
	if !frameRe.MatchString(frame) {
		return nil, errors.New("unknown picture")
	}
	b, err := os.ReadFile(filepath.Join(dir, "frames", frame))
	if err != nil {
		return nil, errors.New("unknown picture")
	}
	return b, nil
}
