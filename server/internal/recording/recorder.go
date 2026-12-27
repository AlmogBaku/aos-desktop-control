// Package recording writes what a person does in a browser to files (API.md): their clicks and keys,
// screenshots, what the recorder extension saw in the page, and what they said.
package recording

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"go.uber.org/zap"

	"github.com/AlmogBaku/aos-desktop-control/server/internal/export"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/input"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/machine"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/records"
)

const (
	// maxRecords keeps a page from filling the disk through the extension.
	maxRecords = 20_000
	// maxPieces is 2 hours of speech in the shortest pieces the console sends.
	maxPieces = 720
	stopWait  = 2 * time.Second
	fileMode  = 0o640
	dirMode   = 0o750
)

// Source is what a recording reads from (a machine).
type Source interface {
	Use(ctx context.Context, action map[string]any) (map[string]any, error)
	Records(ctx context.Context) (*websocket.Conn, error)
}

var _ Source = (*machine.Machine)(nil)

// Recorder is one open recording.
type Recorder struct {
	ID      string
	Started time.Time

	store  *Store
	dir    string
	source Source
	log    *zap.SugaredLogger
	ctx    context.Context
	cancel context.CancelFunc

	shots    sync.WaitGroup
	shooting sync.Mutex // one screenshot at a time
	speech   sync.WaitGroup
	reading  chan struct{} // closed when the extension's channel has ended

	mu      sync.Mutex
	tracker input.Tracker
	files   map[string]*os.File
	meta    export.Meta
	frames  int
	pieces  int
	records int
	nonce   string
	channel *websocket.Conn
	stopped bool

	sending sync.Mutex // one writer at a time on channel
}

// Start opens a recording under <dir>/<ref>/.
func (s *Store) Start(source Source, agent, ref string) (*Recorder, error) {
	now := time.Now()
	id, dir, err := s.newDir(ref, now)
	if err != nil {
		return nil, err
	}
	r := &Recorder{
		ID: id, Started: now, store: s, dir: dir, source: source, log: s.Log.With("recording", id),
		files: map[string]*os.File{}, reading: make(chan struct{}), nonce: machine.Random(16),
		meta: export.Meta{
			SchemaVersion: 1, Session: id, Ref: ref, AgentID: agent, StartedAt: now.UTC().Format(time.RFC3339Nano),
			Layers: []string{"input", "dom", "net", "nav", "speech"}, CapsHit: []string{}, Open: true,
		},
	}
	for _, name := range []string{"events", "dom", "net", "nav", "transcript"} {
		if r.files[name], err = os.OpenFile(filepath.Join(dir, name+".jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, fileMode); err != nil {
			return nil, fmt.Errorf("recording: %w", err)
		}
	}
	if err := writeMeta(dir, r.meta); err != nil {
		return nil, err
	}
	r.ctx, r.cancel = context.WithCancel(context.Background())
	r.tracker.Grab = r.screenshot
	r.mu.Lock()
	r.screenshot("start")
	r.mu.Unlock()
	go r.readExtension()
	go r.tick()
	return r, nil
}

func (r *Recorder) now() int64 { return time.Since(r.Started).Milliseconds() }

// Input takes one text message that the person's page sent to Selkies.
func (r *Recorder) Input(msg string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.stopped {
		r.write(r.tracker.Message(msg, r.now())...)
	}
}

// File notes a file's size: kind is upload or download.
func (r *Recorder) File(kind string, size int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.stopped {
		r.write(input.Event{T: r.now(), Type: kind, Len: int(size)})
	}
}

func (r *Recorder) tick() {
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-t.C:
			r.mu.Lock()
			if !r.stopped {
				r.write(r.tracker.Idle(r.now())...)
			}
			r.mu.Unlock()
		}
	}
}

// Stop ends the recording and writes its steps. It is safe to call twice.
func (r *Recorder) Stop() {
	r.mu.Lock()
	if r.stopped {
		r.mu.Unlock()
		return
	}
	r.write(r.tracker.Stop(r.now())...)
	r.screenshot("stop")
	channel := r.channel
	r.mu.Unlock()

	if channel != nil {
		_ = r.tell(channel, map[string]any{"cmd": "record stop"})
		select {
		case <-r.reading: // the extension answers last, so nothing is still on its way
		case <-time.After(stopWait):
		}
	}
	r.shots.Wait()
	r.cancel()
	r.mu.Lock()
	r.stopped = true
	r.meta.Open, r.meta.EndedAt = false, time.Now().UTC().Format(time.RFC3339Nano)
	r.mu.Unlock()
	r.speech.Wait()

	r.mu.Lock()
	defer r.mu.Unlock()
	for _, f := range r.files {
		_ = f.Close()
	}
	r.store.finish(r.dir, r.meta)
	r.log.Infow("recording ended", "extension_records", r.records)
}

// screenshot writes the event at once and takes the picture beside it. Called with mu held.
func (r *Recorder) screenshot(string) string {
	name := fmt.Sprintf("%06d.png", r.frames)
	r.frames++
	r.write(input.Event{T: r.now(), Type: "screenshot", Frame: name})
	r.shots.Go(func() {
		r.shooting.Lock()
		defer r.shooting.Unlock()
		ctx, cancel := context.WithTimeout(r.ctx, 10*time.Second)
		defer cancel()
		out, err := r.source.Use(ctx, map[string]any{"action": "screenshot"})
		if err == nil {
			data, _ := out["data"].(string)
			var png []byte
			if png, err = base64.StdEncoding.DecodeString(data); err == nil {
				err = os.WriteFile(filepath.Join(r.dir, "frames", name), png, fileMode)
			}
		}
		if err != nil {
			r.log.Warnw("screenshot failed", "frame", name, "error", err)
		}
	})
	return name
}

// write is called with mu held.
func (r *Recorder) write(events ...input.Event) {
	for _, e := range events {
		e.V = 1
		r.writeLine("events", e)
	}
}

func (r *Recorder) writeLine(file string, v any) {
	b, err := json.Marshal(v)
	if err == nil {
		_, err = r.files[file].Write(append(b, '\n'))
	}
	if err != nil {
		r.log.Warnw("recording write failed", "file", file, "error", err)
	}
}

// readExtension tells the recorder extension to start and keeps what it reports.
func (r *Recorder) readExtension() {
	defer close(r.reading)
	ws, err := r.source.Records(r.ctx)
	if err != nil {
		r.log.Warnw("no recorder extension: coordinates and screenshots only", "error", err)
		return
	}
	defer func() { _ = ws.Close() }()
	start := map[string]any{"cmd": "record start", "nonce": r.nonce, "t0": r.Started.UnixMilli()}
	if r.tell(ws, start) != nil {
		return
	}
	r.mu.Lock()
	r.channel = ws
	r.mu.Unlock()
	go func() { <-r.ctx.Done(); _ = ws.Close() }()
	ws.SetReadLimit(records.MaxLineBytes + 1)
	for {
		_, line, err := ws.ReadMessage()
		if err != nil {
			return
		}
		rec, err := records.Check(line)
		if err != nil {
			r.log.Warnw("extension record refused", "error", err)
			continue
		}
		if rec.Layer == "ctl" {
			if rec.Body["hello"] == true { // it started after us
				_ = r.tell(ws, start)
			}
			if at, ok := rec.Body["t_browser"].(float64); ok && rec.Body["ack"] == "start" {
				r.mu.Lock()
				r.meta.ClockOffsetMs = time.Now().UnixMilli() - int64(at)
				r.mu.Unlock()
			}
			if rec.Body["ack"] == "stop" {
				return
			}
			continue
		}
		r.keep(rec)
	}
}

func (r *Recorder) tell(ws *websocket.Conn, command map[string]any) error {
	r.sending.Lock()
	defer r.sending.Unlock()
	return ws.WriteJSON(command)
}

func (r *Recorder) keep(rec records.Record) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped || rec.Nonce != r.nonce {
		return
	}
	if r.records++; r.records > maxRecords {
		if r.records == maxRecords+1 {
			r.meta.CapsHit = append(r.meta.CapsHit, "records")
		}
		return
	}
	r.writeLine(rec.Layer, rec.Body)
}

// Speech takes one piece of what the person said; at is when it began. The audio is written at
// once, and its text follows.
func (r *Recorder) Speech(at time.Duration, mime string, audio []byte) error {
	if r.store.Transcribe == nil {
		return errors.New("voice is not set up")
	}
	ext, ok := map[string]string{"audio/webm": ".webm", "audio/mp4": ".mp4", "audio/ogg": ".ogg"}[mime]
	if !ok {
		return errors.New("unknown audio type")
	}
	r.mu.Lock()
	if r.stopped {
		r.mu.Unlock()
		return errors.New("the recording has ended")
	}
	if r.pieces >= maxPieces {
		r.mu.Unlock()
		return errors.New("too much speech for one recording")
	}
	name := fmt.Sprintf("%06d%s", r.pieces, ext)
	r.pieces++
	r.speech.Add(1)
	r.mu.Unlock()

	if err := os.WriteFile(filepath.Join(r.dir, "audio", name), audio, fileMode); err != nil {
		r.speech.Done()
		return errors.New("the audio could not be saved")
	}
	go func() {
		defer r.speech.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		text, err := r.store.Transcribe(ctx, name, audio)
		r.mu.Lock()
		defer r.mu.Unlock()
		if err != nil {
			r.log.Warnw("speech was not written down", "piece", name, "error", err)
			r.meta.CapsHit = append(r.meta.CapsHit, "speech "+name)
			return
		}
		if text != "" {
			r.writeLine("transcript", export.Segment{V: 1, T: at.Milliseconds(), Text: text})
		}
	}()
	return nil
}
