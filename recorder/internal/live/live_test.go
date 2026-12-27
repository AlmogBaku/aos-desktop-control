package live

import (
	"context"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

const text, bin = websocket.TextMessage, websocket.BinaryMessage

func poll(c *Conn, got uint64) (uint64, string, int) {
	seq, msgs, code := c.Poll(context.Background(), got, 50*time.Millisecond)
	s := ""
	for _, m := range msgs {
		s += string(m.Data)
	}
	return seq, s, code
}

func TestAPollWaitsForTheNextMessage(t *testing.T) {
	c := NewSet().Open("h", false)
	if seq, s, code := poll(c, 0); seq != 0 || s != "" || code != 0 {
		t.Fatalf("empty poll: %d %q %d", seq, s, code)
	}
	go func() { time.Sleep(10 * time.Millisecond); _ = c.WriteMessage(bin, []byte("a")) }()
	if seq, s, _ := poll(c, 0); seq != 1 || s != "a" {
		t.Fatalf("poll: %d %q", seq, s)
	}
}

func TestALostAnswerIsGivenAgainAndInputIsTakenOnce(t *testing.T) {
	c := NewSet().Open("h", false)
	_ = c.WriteMessage(bin, []byte("a"))
	poll(c, 0)
	_ = c.WriteMessage(bin, []byte("b"))
	if seq, s, _ := poll(c, 0); seq != 1 || s != "a" {
		t.Fatalf("again: %d %q", seq, s)
	}
	if seq, s, _ := poll(c, 1); seq != 2 || s != "b" {
		t.Fatalf("next: %d %q", seq, s)
	}
	for range 2 {
		if err := c.Send(1, []Message{{text, []byte("x")}}); err != nil {
			t.Fatal(err)
		}
	}
	_ = c.Send(2, []Message{{text, []byte("y")}})
	for _, want := range []string{"x", "y"} {
		if _, got, err := c.ReadMessage(); err != nil || string(got) != want {
			t.Fatalf("input %q %v, want %q", got, err, want)
		}
	}
}

func TestOnlyTheNewestPictureWaits(t *testing.T) {
	c := NewSet().Open("h", true)
	for _, m := range []Message{{text, []byte("[state]")}, {bin, []byte("old")}, {bin, []byte("new")}} {
		_ = c.WriteMessage(m.Kind, m.Data)
	}
	if _, s, _ := poll(c, 0); s != "[state]new" {
		t.Fatalf("got %q", s)
	}
}

func TestAWriterWaitsForASlowViewAndLosesNothing(t *testing.T) {
	c := NewSet().Open("h", false)
	_ = c.WriteMessage(bin, make([]byte, maxQueue))
	done := make(chan struct{})
	go func() { _ = c.WriteMessage(bin, []byte("z")); close(done) }()
	select {
	case <-done:
		t.Fatal("the queue has no end")
	case <-time.After(30 * time.Millisecond):
	}
	seq, _, _ := poll(c, 0)
	<-done
	if _, s, _ := poll(c, seq); s != "z" {
		t.Fatalf("got %d bytes", len(s))
	}
}

func TestTheCloseCodeReachesTheNextPollAndEndsTheRelay(t *testing.T) {
	s := NewSet()
	c := s.Open("h", false)
	read := make(chan error, 1)
	go func() { _, _, err := c.ReadMessage(); read <- err }()
	c.CloseWith(CodeReplaced)
	_ = c.Close()
	if err := <-read; err == nil {
		t.Fatal("the relay still reads")
	}
	if _, _, code := poll(c, 0); code != CodeReplaced {
		t.Fatalf("code %d", code)
	}
	if s.Get("other", c.ID) != nil || s.Get("h", c.ID) != c {
		t.Fatal("a stream must open only with its own handle")
	}
}

func TestANewerPollEndsAnOlderOne(t *testing.T) {
	c := NewSet().Open("h", false)
	old := make(chan []Message, 1)
	go func() { _, m, _ := c.Poll(context.Background(), 0, time.Minute); old <- m }()
	time.Sleep(20 * time.Millisecond)
	go func() { time.Sleep(20 * time.Millisecond); _ = c.WriteMessage(bin, []byte("a")) }()
	if _, s, _ := poll(c, 0); s != "a" {
		t.Fatalf("new poll got %q", s)
	}
	if m := <-old; m != nil {
		t.Fatal("two polls got the message")
	}
}
