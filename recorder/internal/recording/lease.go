package recording

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"go.uber.org/zap"

	"github.com/AlmogBaku/aos-desktop/recorder/internal/config"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/conn"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/pool"
)

// NewLeaseRecorder builds the per-connection recorder (conn.Recording); recordings live under
// <RecordingsDir>/<ref>/. The frame source is bound once the lease's rfb.sock is known
// (SetFrameSource); an empty rfbSock leaves screenshots unavailable until then.
func NewLeaseRecorder(cfg config.Config, rfbSock, ref, connID string, logger *zap.SugaredLogger) *Recorder {
	var fs *FrameSource
	if rfbSock != "" {
		fs = NewFrameSource(rfbSock)
	}
	r := NewRecorder(cfg, fs, logger)
	r.ref, r.connID = ref, connID
	return r
}

// SetFrameSource binds (or replaces) the screenshot/keyframe source.
func (r *Recorder) SetFrameSource(fs *FrameSource) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.frames != nil {
		r.frames.Close()
	}
	r.frames = fs
}

var _ conn.Recording = (*Recorder)(nil)

// Start implements conn.Recording: identity comes from the verified caller, never from a request.
func (r *Recorder) Start(agentID, ref string) (string, error) {
	if ref != r.ref {
		return "", errors.New("ref mismatch")
	}
	id, _, err := r.start("")
	if err != nil {
		return "", err
	}
	r.mu.Lock()
	if r.sess != nil {
		r.sess.meta.AgentID = agentID
		_ = r.writeMetaLocked()
	}
	r.mu.Unlock()
	return id, nil
}

// Stop implements conn.Recording: records the clock offset and caps the workspace reported, then finalizes.
func (r *Recorder) Stop(offsetMs int64, capsHit []string) (string, error) {
	r.mu.Lock()
	if r.sess != nil {
		r.sess.meta.ClockOffsetMs = offsetMs
		if capsHit == nil {
			capsHit = []string{}
		}
		r.sess.meta.CapsHit = capsHit
		r.log.Infow("recording stop", "session", r.sess.id, "layer_records", r.intakeCount, "offset_ms", offsetMs, "caps", capsHit)
	}
	id := ""
	if r.sess != nil {
		id = r.sess.id
	}
	r.mu.Unlock()
	if _, err := r.stop(); err != nil {
		return "", err
	}
	return id, nil
}

// Open reports the open session, if any.
func (r *Recorder) Open() (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sess == nil || r.state == StateIdle {
		return "", false
	}
	return r.sess.id, true
}

// Intake writes a nonce-stripped layer record from the workspace, tagged with this connection's
// ref and id (§5). Unknown layers are dropped. t is computed at export from t_browser.
func (r *Recorder) Intake(rec pool.Record) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sess == nil || r.state == StateIdle {
		return
	}
	if _, ok := r.sess.layerFiles[rec.Layer]; !ok {
		return
	}
	body := rec.Body
	body["ref"], body["conn"] = r.ref, r.connID
	delete(body, "nonce")
	if err := r.writeLayerLocked(rec.Layer, body); err != nil {
		r.log.Warnw("layer write failed", "layer", rec.Layer, "error", err)
		return
	}
	r.intakeCount++
}

func (r *Recorder) writeLayerLocked(layer string, v map[string]any) error {
	f, ok := r.sess.layerFiles[layer]
	if !ok {
		return errors.New("no such layer")
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	return err
}

// RecoverOrphansWith runs RecoverOrphans with the given exporter installed.
func (r *Recorder) RecoverOrphansWith(exporter func(dir string) error) (int, error) {
	r.Exporter = exporter
	return r.RecoverOrphans()
}

// StartedAt is the wall-clock start of the open recording (zero when none), derived from the
// monotonic start so `t` in record/status matches the timestamps written to the layers.
func (r *Recorder) StartedAt() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sess == nil || r.state == StateIdle {
		return time.Time{}
	}
	return time.Now().Add(-time.Since(r.sess.startMono))
}

// Close releases the frame source (called when the connection closes).
func (r *Recorder) Close() {
	if r.frames != nil {
		r.frames.Close()
	}
}

// PurgeExpired removes finished recordings older than retention (§8), from recording end.
func PurgeExpired(recordingsDir string, retention time.Duration, now time.Time) (int, error) {
	refs, err := os.ReadDir(recordingsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	removed := 0
	for _, refDir := range refs {
		if !refDir.IsDir() {
			continue
		}
		sessions, err := os.ReadDir(filepath.Join(recordingsDir, refDir.Name()))
		if err != nil {
			continue
		}
		for _, s := range sessions {
			dir := filepath.Join(recordingsDir, refDir.Name(), s.Name())
			b, err := os.ReadFile(filepath.Join(dir, "meta.json"))
			if err != nil {
				continue
			}
			var m meta
			if json.Unmarshal(b, &m) != nil {
				continue
			}
			// finished: from recording end; still open (crash): from recording start
			stamp := m.EndedAt
			if m.Open || stamp == "" {
				stamp = m.StartedAt
			}
			ended, err := time.Parse(time.RFC3339Nano, stamp)
			if err != nil {
				continue
			}
			if now.Sub(ended) > retention {
				if os.RemoveAll(dir) == nil {
					removed++
				}
			}
		}
	}
	return removed, nil
}
