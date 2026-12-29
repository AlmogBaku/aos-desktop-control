package view

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"go.uber.org/zap"

	"github.com/AlmogBaku/aos-desktop-control/server/internal/machine"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/machine/machinetest"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/recording"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/session"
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
	if _, err := s.Open(ctx, machine.Screen); err != nil {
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

func TestThePageIsAsLargeAsTheViewNeeds(t *testing.T) {
	for _, x := range []struct {
		name, msg string
		dots      float64
		want      int
	}{
		{"a phone", "r,1170x1992,primary", 3, 234},
		{"its first size", `SETTINGS,{"scaling_dpi":288,"initialClientWidth":1170,"initialClientHeight":1992}`, 1, 234},
		{"a phone on its side", "r,2532x1000,primary", 3, 185},
		{"a laptop's chat", "r,660x476,primary", 1, 100},
		{"a sharp laptop's chat", "r,1320x952,primary", 2, 100},
		{"a sharp laptop's full screen", "r,2558x1500,primary", 2, 187},
		{"a sharp and very wide screen", "r,3840x2100,primary", 2, 200},
		{"a plain wide screen", "r,1920x1000,primary", 1, 100},
		{"input", "kd,97", 3, 0},
	} {
		if got := zoomFor(x.msg, x.dots); got != x.want {
			t.Errorf("%s: %d, want %d", x.name, got, x.want)
		}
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
	send(`SETTINGS,{"scaling_dpi":288,"initialClientWidth":1170,"initialClientHeight":1992}`)
	send("kd,97", "m,1,1,1,0", "cw,eA==", "r,1170x1992", "cmd,xterm", "whatever", "PAGE_SHOWN")
	if m := got("PAGE_SHOWN"); len(m) != 2 || b.Last().Zoom() != 100 {
		t.Errorf("before take over Selkies got %q", m)
	}
	if err := s.Take(context.Background()); err != nil {
		t.Fatal(err)
	}
	got("r,1170x1992") // the view's size waited for control
	if z := b.Last().Zoom(); z != 234 {
		t.Errorf("a phone's zoom is %d", z)
	}
	send("cmd,xterm", "kd,97")
	if m := got("kd,97"); slices.Contains(m, "cmd,xterm") {
		t.Errorf("with control Selkies got %q", m)
	}
}

func TestALineKeepsItsPoints(t *testing.T) {
	in := make(chan string, clump)
	for i := range 12 { // a clump, as a slow connection delivers it
		in <- fmt.Sprintf("m,%d,1,1,0", i)
	}
	in <- "m,12,1,0,0"
	close(in)
	var at []time.Time
	var got []string
	_ = spread(in, func(msg string) error { got, at = append(got, msg), append(at, time.Now()); return nil })
	if len(got) != 13 || got[12] != "m,12,1,0,0" {
		t.Fatalf("got %q", got)
	}
	for i := 1; i < len(at); i++ {
		if at[i].Sub(at[i-1]) < 5*time.Millisecond {
			t.Errorf("points %d and %d went out together", i-1, i)
		}
	}
	if took := at[12].Sub(at[0]); took > 500*time.Millisecond {
		t.Errorf("the line is %v behind the hand", took)
	}
}

func TestNewsReachesThePageAtOnce(t *testing.T) {
	v, s, _, addr := setUp(t)
	v.Status = func(s *session.Session) any {
		return s.Status().Mode + map[bool]machine.Mode{true: " human"}[s.Status().Human]
	}
	res, err := http.Get(addr + "desktop-status")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close() //nolint:errcheck // a test
	lines := make(chan string)
	go func() {
		for sc := bufio.NewScanner(res.Body); sc.Scan(); {
			if sc.Text() != "" {
				lines <- sc.Text()
			}
		}
	}()
	next := func(want string) {
		t.Helper()
		for {
			select {
			case got := <-lines:
				if got == "data: "+want {
					return
				}
			case <-time.After(3 * time.Second):
				t.Fatalf("no news of %s", want)
			}
		}
	}
	next(`"screen"`)
	if err := s.Take(context.Background()); err != nil {
		t.Fatal(err)
	}
	next(`"screen human"`)
	if err := s.HandBack(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	next(`""`) // the page hears that its own browser closed
	if got, _ := status(t, "GET", v.PublicURL+"/"+strings.Repeat("0", 32)+"/desktop-status", ""); got != 404 {
		t.Errorf("an unknown address: %d", got)
	}
}
