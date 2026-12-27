package browser_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/AlmogBaku/aos-desktop/recorder/internal/browser"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/browser/browsertest"
)

// viewer connects one person to the live view and returns the socket.
func viewer(t *testing.T, b *browser.Browser, id string) *websocket.Conn {
	t.Helper()
	up := websocket.Upgrader{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ws, err := up.Upgrade(w, r, nil); err == nil {
			b.Relay(r.Context(), ws, id)
		}
	}))
	t.Cleanup(s.Close)
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(s.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	return ws
}

func say(t *testing.T, ws *websocket.Conn, msg string) {
	t.Helper()
	if err := ws.WriteMessage(websocket.TextMessage, []byte(msg)); err != nil {
		t.Fatal(err)
	}
}

// control reads until a control message matches you/human.
func control(t *testing.T, ws *websocket.Conn, you, human bool) (reason string) {
	t.Helper()
	_ = ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		_, b, err := ws.ReadMessage()
		if err != nil {
			t.Fatalf("no control message you=%v human=%v: %v", you, human, err)
		}
		var m struct {
			Type       string
			You, Human bool
			Reason     string
		}
		if json.Unmarshal(b, &m) == nil && m.Type == "control" && m.You == you && m.Human == human {
			return m.Reason
		}
	}
}

func act(b *browser.Browser) error {
	_, err := b.Act(context.Background(), map[string]any{"action": "read"})
	return err
}

func TestAgentIsBlockedUntilThePersonHandsBack(t *testing.T) {
	f := browsertest.Start(t)
	b := browser.New("a", f.Dir)
	if err := act(b); err != nil {
		t.Fatal(err)
	}
	b.Ask("solve the CAPTCHA")
	ws := viewer(t, b, "p1")
	if r := control(t, ws, false, false); r != "solve the CAPTCHA" {
		t.Fatalf("reason = %q", r)
	}
	say(t, ws, `{"type":"take"}`)
	control(t, ws, true, true)
	before := f.Actions()
	if err := act(b); !errors.Is(err, browser.ErrHuman) {
		t.Fatalf("agent acted during a takeover: %v", err)
	}
	if f.Actions() != before {
		t.Fatal("the refused action reached the browser")
	}
	say(t, ws, `{"type":"hand_back"}`)
	if r := control(t, ws, false, false); r != "" {
		t.Fatalf("the reason outlived the hand-back: %q", r)
	}
	if err := act(b); err != nil {
		t.Fatal(err)
	}
}

func TestTakeoverDropsTheRunningResultAndWaitsForItsEnd(t *testing.T) {
	f := browsertest.Start(t)
	b := browser.New("a", f.Dir)
	ws := viewer(t, b, "p1")
	control(t, ws, false, false)
	f.Block()
	done := make(chan error, 1)
	go func() { done <- act(b) }()
	f.WaitActions(t, 1)
	say(t, ws, `{"type":"take"}`)
	say(t, ws, `{"type":"text","text":"early"}`)
	time.Sleep(100 * time.Millisecond)
	if f.Input() != "" {
		t.Fatal("a person's input ran beside the agent's action")
	}
	f.Unblock()
	if err := <-done; !errors.Is(err, browser.ErrHuman) {
		t.Fatalf("the running action's result reached the agent: %v", err)
	}
	control(t, ws, true, true)
	f.WaitInput(t, "early")
}

func TestOnlyTheHolderCanType(t *testing.T) {
	f := browsertest.Start(t)
	b := browser.New("a", f.Dir)
	holder, watcher := viewer(t, b, "p1"), viewer(t, b, "p2")
	control(t, watcher, false, false)
	say(t, holder, `{"type":"take"}`)
	control(t, watcher, false, true)
	control(t, holder, true, true)
	say(t, watcher, `{"type":"text","text":"intruder"}`)
	say(t, watcher, `{"type":"hand_back"}`)
	say(t, holder, `{"type":"text","text":"mine"}`)
	f.WaitInput(t, "mine")
	time.Sleep(50 * time.Millisecond)
	if f.Input() != "mine" {
		t.Fatalf("input = %q", f.Input())
	}
	if err := act(b); !errors.Is(err, browser.ErrHuman) {
		t.Fatal("a watcher handed control back")
	}
}

func TestALostConnectionKeepsControl(t *testing.T) {
	f := browsertest.Start(t)
	b := browser.New("a", f.Dir)
	ws := viewer(t, b, "p1")
	say(t, ws, `{"type":"take"}`)
	control(t, ws, true, true)
	_ = ws.Close()
	time.Sleep(50 * time.Millisecond)
	if err := act(b); !errors.Is(err, browser.ErrHuman) {
		t.Fatalf("the agent got control from a dropped connection: %v", err)
	}
	again := viewer(t, b, "p1")
	control(t, again, true, true)
	say(t, again, `{"type":"hand_back"}`)
	control(t, again, false, false)
	if err := act(b); err != nil {
		t.Fatal(err)
	}
}

func TestParse(t *testing.T) {
	s, err := browser.Parse("a=/run/1, b=/run/2")
	if err != nil || s.ByAgent("a") == nil || s.ByAgent("b") == s.ByAgent("a") || s.ByAgent("c") != nil {
		t.Fatalf("%v %v", s, err)
	}
	for _, bad := range []string{"a", "a=rel", "a=/x,a=/y", "a=/x,b=/x"} {
		if _, err := browser.Parse(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
