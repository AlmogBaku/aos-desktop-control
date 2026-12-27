package ticket

import (
	"testing"
	"time"
)

func TestIssueTakeOnceAndBinding(t *testing.T) {
	tk := New()
	a, err := tk.Issue("conn-a")
	if err != nil || len(a) < 40 {
		t.Fatalf("issue: %q %v", a, err)
	}
	if id, err := tk.Take(a); err != nil || id != "conn-a" {
		t.Fatalf("take: %q %v", id, err)
	}
	if _, err := tk.Take(a); err != ErrTicket {
		t.Fatal("replay accepted")
	}
	if _, err := tk.Take(""); err != ErrTicket {
		t.Fatal("empty ticket accepted")
	}
}

func TestExpiryAndPerConnCap(t *testing.T) {
	now := time.Now()
	tk := New()
	tk.Now = func() time.Time { return now }
	for i := 0; i < MaxPerConn; i++ {
		if _, err := tk.Issue("conn-a"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tk.Issue("conn-a"); err != ErrTooMany {
		t.Fatal("cap not enforced")
	}
	if _, err := tk.Issue("conn-b"); err != nil {
		t.Fatal("cap leaked across connections")
	}
	late, _ := tk.Issue("conn-b")
	tk.Now = func() time.Time { return now.Add(TTL + time.Second) }
	if _, err := tk.Take(late); err != ErrTicket {
		t.Fatal("expired ticket accepted")
	}
	if _, err := tk.Issue("conn-a"); err != nil {
		t.Fatal("expired tickets still count toward the cap")
	}
}
