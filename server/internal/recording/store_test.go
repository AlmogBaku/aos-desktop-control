package recording

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"go.uber.org/zap"
)

type screen struct{}

func (screen) Use(context.Context, map[string]any) (map[string]any, error) {
	return map[string]any{"data": "iVBORw0KGgo="}, nil
}
func (screen) Records(context.Context) (*websocket.Conn, error) { return nil, errors.New("none") }

func TestPicturesAndAudioGoTheTextStays(t *testing.T) {
	s := &Store{
		Dir: t.TempDir(), Log: zap.NewNop().Sugar(),
		Transcribe: func(context.Context, string, []byte) (string, error) { return "I click here", nil },
	}
	r, err := s.Start(screen{}, "a", "m-00000001")
	if err != nil {
		t.Fatal(err)
	}
	r.Input("m,5,5,1,0")
	r.Input("m,5,5,0,0")
	if err := r.Speech(0, "audio/webm", []byte("x")); err != nil {
		t.Fatal(err)
	}
	r.Stop()
	id := "m-00000001/" + r.ID
	text, frames, err := s.Read("a", id)
	if err != nil || len(frames) == 0 || !strings.Contains(text, "I click here") || !strings.Contains(text, "click") {
		t.Fatalf("frames %v, err %v, timeline:\n%s", frames, err, text)
	}
	if _, _, err := s.Read("b", id); !errors.Is(err, ErrUnknown) || len(s.List("b", "")) != 0 {
		t.Errorf("another agent reads it: %v", err)
	}
	if _, err := s.Picture("a", id, "../meta.json"); err == nil {
		t.Error("a path is taken as a picture")
	}

	s.Purge(14*24*time.Hour, time.Now().Add(13*24*time.Hour))
	if _, err := s.Picture("a", id, frames[0]); err != nil {
		t.Errorf("a picture went too early: %v", err)
	}
	s.Purge(14*24*time.Hour, time.Now().Add(15*24*time.Hour))
	for _, sub := range []string{"frames", "audio"} {
		if _, err := os.Stat(filepath.Join(s.Dir, id, sub)); !os.IsNotExist(err) {
			t.Errorf("%s stays after its time", sub)
		}
	}
	if after, _, err := s.Read("a", id); err != nil || after != text {
		t.Errorf("the text changed: %v", err)
	}
}
