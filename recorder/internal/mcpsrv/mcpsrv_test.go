package mcpsrv

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/AlmogBaku/aos-desktop/recorder/internal/callers"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/conn"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/conn/conntest"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/live"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/pool"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/pool/pooltest"
)

// Synthetic tokens (hard rule 1): never real credentials.
const tokA, tokB, tokHost = "tok-interviewer-a", "tok-interviewer-b", "tok-host"

func hashLine(name, tok string) string {
	s := sha256.Sum256([]byte(tok))
	return name + ":" + hex.EncodeToString(s[:])
}

type harness struct {
	url  string
	reg  *conn.Registry
	free uint64
}

func newHarness(t *testing.T, slots int) *harness {
	var dirs []string
	for i := 0; i < slots; i++ {
		dirs = append(dirs, pooltest.Start(t, false).Dir)
	}
	set, err := callers.Parse(hashLine("int-a", tokA)+","+hashLine("int-b", tokB), hashLine("aos-ui", tokHost), "")
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{free: 1 << 40}
	h.reg = conn.NewRegistry(pool.New(dirs), func(string, string) conn.Recording { return &conntest.Rec{} }, time.Hour)
	ts := httptest.NewServer(Handler(Options{Callers: set, Registry: h.reg, Streams: live.NewSet(),
		Console:   func() (string, error) { return "<!doctype html><title>console</title>", nil },
		FreeBytes: func() (uint64, error) { return h.free, nil }, Version: "test"}))
	t.Cleanup(ts.Close)
	h.url = ts.URL
	return h
}

type bearer struct{ tok string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.tok)
	return http.DefaultTransport.RoundTrip(r)
}

func (h *harness) session(t *testing.T, tok string) *mcp.ClientSession {
	t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	cs, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: h.url + "/mcp",
		HTTPClient: &http.Client{Transport: bearer{tok}}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// call returns (structuredContent as map, tool error text).
func call(t *testing.T, cs *mcp.ClientSession, tool string, args map[string]any) (map[string]any, string) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	if res.IsError {
		var msg string
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				msg += tc.Text
			}
		}
		return nil, msg
	}
	var m map[string]any
	b, _ := json.Marshal(res.StructuredContent)
	_ = json.Unmarshal(b, &m)
	return m, ""
}

func open(t *testing.T, cs *mcp.ClientSession, ref string) string {
	t.Helper()
	m, e := call(t, cs, "open_desktop", map[string]any{"ref": ref})
	if e != "" {
		t.Fatalf("open_desktop %s: %s", ref, e)
	}
	return m["handle"].(string)
}

func TestUnauthenticatedIs404LikeUnknownPath(t *testing.T) {
	h := newHarness(t, 1)
	init := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"x","version":"0"}}}`
	do := func(path, auth string) (int, string) {
		req, _ := http.NewRequest("POST", h.url+path, strings.NewReader(init))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	refCode, refBody := do("/nope", "")
	if refCode != 404 {
		t.Fatalf("unknown path → %d", refCode)
	}
	for _, auth := range []string{"", "Bearer wrong", "Bearer " + tokA + "x", "Basic " + tokA, "Bearer"} {
		code, body := do("/mcp", auth)
		if code != refCode || body != refBody {
			t.Errorf("auth %q → %d %q, want the unknown-path 404", auth, code, body)
		}
	}
	if code, _ := do("/mcp", "Bearer "+tokA); code != 200 {
		t.Fatalf("valid token → %d", code)
	}
	if code, _ := do("/other", "Bearer "+tokA); code != 404 {
		t.Fatalf("valid token, other path → %d", code)
	}
}

func TestToolsListVisibility(t *testing.T) {
	h := newHarness(t, 1)
	res, err := h.session(t, tokHost).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"open_desktop": "model", "live": "app", "record_start": "app", "record_stop": "app", "status": "app"}
	if len(res.Tools) != len(want) {
		t.Fatalf("tools: %d", len(res.Tools))
	}
	for _, tool := range res.Tools {
		ui, _ := tool.Meta["ui"].(map[string]any)
		vis, _ := ui["visibility"].([]any)
		if ui["resourceUri"] != ConsoleURI || len(vis) != 1 || vis[0] != want[tool.Name] {
			t.Errorf("%s: _meta.ui = %v", tool.Name, ui)
		}
	}
}

func TestOpenDesktopRules(t *testing.T) {
	h := newHarness(t, 1)
	a := h.session(t, tokA)
	h1 := open(t, a, "s-aaaa2222")
	if h2 := open(t, a, "s-aaaa2222"); h2 != h1 || h.reg.Count() != 1 {
		t.Fatal("open_desktop twice for one ref must return the same lease")
	}
	for _, bad := range []string{"", "s-AAAA2222", "s-aaaa2229", "s-aaaa22222", "../x"} {
		if _, e := call(t, a, "open_desktop", map[string]any{"ref": bad}); e == "" {
			t.Errorf("ref %q accepted", bad)
		}
	}
	if _, e := call(t, h.session(t, tokHost), "open_desktop", map[string]any{"ref": "s-bbbb3333"}); e == "" {
		t.Fatal("host token opened a desktop")
	}
	// pool full: another interviewer gets a tool error, not A's lease
	if _, e := call(t, h.session(t, tokB), "open_desktop", map[string]any{"ref": "s-bbbb3333"}); !strings.Contains(e, "no desktop free") {
		t.Fatalf("pool full → %q", e)
	}
	if h.reg.ByHandle(h1) == nil {
		t.Fatal("A's lease was taken")
	}
}

func TestHandleOwnership(t *testing.T) {
	h := newHarness(t, 2)
	a, b, host := h.session(t, tokA), h.session(t, tokB), h.session(t, tokHost)
	ha := open(t, a, "s-aaaa2222")
	hb := open(t, b, "s-bbbb3333")
	for _, tool := range []string{"live", "record_start", "record_stop", "status"} {
		_, eForeign := call(t, b, tool, map[string]any{"handle": ha})
		_, eUnknown := call(t, b, tool, map[string]any{"handle": strings.Repeat("0", 32)})
		_, eMalformed := call(t, b, tool, map[string]any{"handle": "x"})
		if eForeign == "" || eForeign != eUnknown || eUnknown != eMalformed {
			t.Errorf("%s: foreign %q / unknown %q / malformed %q must be the same refusal", tool, eForeign, eUnknown, eMalformed)
		}
	}
	// the app-only tools are the guest's controls: an interviewer is refused even for its own handle
	for _, tool := range []string{"live", "record_start", "record_stop", "status"} {
		_, eOwn := call(t, a, tool, map[string]any{"handle": ha})
		_, eUnknown := call(t, a, tool, map[string]any{"handle": strings.Repeat("0", 32)})
		if eOwn == "" || eOwn != eUnknown {
			t.Errorf("%s: interviewer on own handle %q must be the same refusal as unknown %q", tool, eOwn, eUnknown)
		}
	}
	if m, e := call(t, host, "status", map[string]any{"handle": hb}); e != "" || m["ref"] != "s-bbbb3333" {
		t.Fatalf("host status: %v %q", m, e)
	}
}

func TestLiveAndRecordFlow(t *testing.T) {
	h := newHarness(t, 1)
	a, host := h.session(t, tokA), h.session(t, tokHost)
	hd := open(t, a, "s-aaaa2222")
	c1, e := call(t, host, "live", map[string]any{"handle": hd})
	if e != "" || c1["conn"] == nil {
		t.Fatalf("live: %v %q", c1, e)
	}
	// a second view replaces the first, which is told so
	if _, e := call(t, host, "live", map[string]any{"handle": hd}); e != "" {
		t.Fatal(e)
	}
	if m, _ := call(t, host, "live", map[string]any{"handle": hd, "conn": c1["conn"]}); m["closed"] != float64(live.CodeReplaced) && m["closed"] != float64(1006) {
		t.Fatalf("replaced view: %v", m)
	}

	h.free = MinFreeBytes - 1
	if _, e := call(t, host, "record_start", map[string]any{"handle": hd}); !strings.Contains(e, "disk quota") {
		t.Fatalf("quota: %q", e)
	}
	h.free = 1 << 40
	if m, e := call(t, host, "record_start", map[string]any{"handle": hd}); e != "" || m["session"] != conntest.Session {
		t.Fatalf("start: %v %q", m, e)
	}
	if m, _ := call(t, host, "status", map[string]any{"handle": hd}); m["open"] != true || m["session"] != conntest.Session {
		t.Fatalf("status while recording: %v", m)
	}
	if m, e := call(t, host, "record_stop", map[string]any{"handle": hd}); e != "" || m["session"] != conntest.Session {
		t.Fatalf("stop: %v %q", m, e)
	}
	if _, e := call(t, host, "record_stop", map[string]any{"handle": hd}); e == "" {
		t.Fatal("double stop accepted")
	}
}

func TestConsoleResource(t *testing.T) {
	h := newHarness(t, 1)
	res, err := h.session(t, tokHost).ReadResource(context.Background(), &mcp.ReadResourceParams{URI: ConsoleURI})
	if err != nil || len(res.Contents) != 1 {
		t.Fatalf("read: %v", err)
	}
	c := res.Contents[0]
	if c.MIMEType != ConsoleMIME || !strings.Contains(c.Text, "console") || c.Meta["ui"] != nil {
		t.Fatalf("resource: %s %v", c.MIMEType, c.Meta)
	}
}
