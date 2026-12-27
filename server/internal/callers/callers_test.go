package callers

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func line(name, tok string) string {
	s := sha256.Sum256([]byte(tok))
	return name + ":" + hex.EncodeToString(s[:])
}

func TestParseAndVerify(t *testing.T) {
	s, err := Parse(line("int-a", "tok-a")+" , "+line("int-b", "tok-b"), line("aos-ui", "tok-h"), "")
	if err != nil || s.Len() != 3 {
		t.Fatalf("parse: %v", err)
	}
	for tok, want := range map[string]Caller{"tok-a": {"int-a", Interviewer}, "tok-b": {"int-b", Interviewer}, "tok-h": {"aos-ui", Host}} {
		if c, ok := s.Verify(tok); !ok || c != want {
			t.Errorf("%s → %v %v", tok, c, ok)
		}
	}
	for _, bad := range []string{"", "tok-", "tok-ax", line("int-a", "tok-a")} {
		if _, ok := s.Verify(bad); ok {
			t.Errorf("%q verified", bad)
		}
	}
}

func TestParseRejects(t *testing.T) {
	for _, c := range [][2]string{
		{"int-a", ""},
		{"int-a:abc", ""},
		{"Int-A:" + line("x", "y")[2:], ""},
		{line("int-a", "a") + "," + line("int-a", "b"), ""},
		{line("int-a", "a"), line("int-a", "b")},
		{line("int a", "a"), ""},
	} {
		if _, err := Parse(c[0], c[1], ""); err == nil {
			t.Errorf("accepted %q / %q", c[0], c[1])
		}
	}
	if s, err := Parse("", "", ""); err != nil || s.Len() != 0 {
		t.Fatal("empty lists")
	}
}

func TestFromHeader(t *testing.T) {
	for in, want := range map[string]string{"Bearer abc": "abc", "bearer abc": "abc", "Basic abc": "", "Bearer": "", "Bearer a b": "", "": ""} {
		if got := FromHeader(in); got != want {
			t.Errorf("%q → %q", in, got)
		}
	}
}
