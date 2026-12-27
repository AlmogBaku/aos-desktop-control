package view

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"go.uber.org/zap"

	"github.com/AlmogBaku/aos-desktop/server/internal/machine"
	"github.com/AlmogBaku/aos-desktop/server/internal/machine/machinetest"
	"github.com/AlmogBaku/aos-desktop/server/internal/recording"
	"github.com/AlmogBaku/aos-desktop/server/internal/session"
)

func setUp(t *testing.T) (*Server, *session.Session, *machinetest.Backend, string) {
	t.Helper()
	log, b, ctx := zap.NewNop().Sugar(), &machinetest.Backend{}, context.Background()
	m, err := session.New(ctx, session.Options{
		Backend: b, Recordings: &recording.Store{Dir: t.TempDir(), Log: log},
		Dir: t.TempDir(), Max: 1, Idle: time.Minute, Resume: time.Hour, Log: log,
	})
	if err != nil {
		t.Fatal(err)
	}
	s, _ := m.Create("a", "")
	if _, err := s.Open(ctx, machine.Screen, ""); err != nil {
		t.Fatal(err)
	}
	v := &Server{Log: log}
	srv := httptest.NewServer(v)
	v.PublicURL = srv.URL
	t.Cleanup(func() { srv.Close(); m.Close(ctx) })
	return v, s, b, v.Open(s)
}

func status(t *testing.T, method, url, origin string) (int, http.Header) {
	t.Helper()
	req, _ := http.NewRequest(method, url, nil)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	return res.StatusCode, res.Header
}

func TestWhatAnAddressReaches(t *testing.T) {
	v, _, _, addr := setUp(t)
	for _, x := range []struct {
		method, path, origin string
		want                 int
	}{
		{"GET", "", "", 200},
		{"POST", "", "", 404},
		{"GET", "api/sessions", "", 404},
		{"POST", "api/computer-use", v.PublicURL, 404},
		{"GET", "api/apps/metadata.yml", "", 404},
		{"POST", "api/switch", v.PublicURL, 404},
		{"POST", "api/upload", v.PublicURL, 403}, // no control
		{"POST", "api/upload", "https://other.test", 403},
		{"GET", "api/websockets", "https://other.test", 403},
		{"GET", "api/websockets", "", 403},
	} {
		if got, h := status(t, x.method, addr+x.path, x.origin); got != x.want || h.Get("Set-Cookie") != "" {
			t.Errorf("%s /%s from %q: %d, want %d; cookie %q", x.method, x.path, x.origin, got, x.want, h.Get("Set-Cookie"))
		}
	}
	if got, _ := status(t, "GET", v.PublicURL+"/"+strings.Repeat("0", 32)+"/", ""); got != 404 {
		t.Errorf("an unknown address: %d", got)
	}
	for _, x := range v.views {
		x.used = time.Now().Add(-61 * time.Second)
	}
	if got, _ := status(t, "GET", addr, ""); got != 404 {
		t.Errorf("an address unused for a minute: %d", got)
	}
}

func TestInputNeedsControl(t *testing.T) {
	v, s, b, addr := setUp(t)
	ws, res, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(addr, "http")+"api/websockets", http.Header{"Origin": {v.PublicURL}})
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	defer func() { _ = ws.Close() }()
	got := func(last string) []string {
		for range 400 {
			if m := b.Last().Texts(); slices.Contains(m, last) {
				return m
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("%q did not arrive; got %q", last, b.Last().Texts())
		return nil
	}
	send := func(msgs ...string) {
		for _, m := range msgs {
			_ = ws.WriteMessage(websocket.TextMessage, []byte(m))
		}
	}
	send("kd,97", "m,1,1,1,0", "cw,eA==", "r,660x560", "cmd,xterm", "whatever", "PAGE_SHOWN")
	if m := got("PAGE_SHOWN"); len(m) != 1 {
		t.Errorf("before take over Selkies got %q", m)
	}
	if err := s.Take(context.Background()); err != nil {
		t.Fatal(err)
	}
	got("r,660x560") // the view's size waited for control
	send("kd,97", "cmd,xterm", "START_VIDEO")
	if m := got("START_VIDEO"); !slices.Contains(m, "kd,97") || slices.Contains(m, "cmd,xterm") {
		t.Errorf("with control Selkies got %q", m)
	}
}
