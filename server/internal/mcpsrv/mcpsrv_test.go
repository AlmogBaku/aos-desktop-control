package mcpsrv

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.uber.org/zap"

	"github.com/AlmogBaku/aos-desktop-control/server/internal/callers"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/machine/machinetest"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/recording"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/session"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/view"
)

type withKey string

func (k withKey) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(k))
	return http.DefaultTransport.RoundTrip(r)
}

func hash(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

// address is where browser_open says the folder is.
func address(t *testing.T, c *mcp.ClientSession, args map[string]any) string {
	t.Helper()
	res, err := c.CallTool(context.Background(), &mcp.CallToolParams{Name: "browser_open", Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	said := res.Content[0].(*mcp.TextContent).Text
	_, after, _ := strings.Cut(said, "files: ")
	folder, _, _ := strings.Cut(after, "\n")
	return folder
}

func fetch(t *testing.T, method, url, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	got, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(got)
}

func TestEachRoleHasItsOwnTools(t *testing.T) {
	ctx, log, rec := context.Background(), zap.NewNop().Sugar(), &recording.Store{Dir: t.TempDir()}
	set, err := callers.Parse("guest:"+hash("g"), "chat:"+hash("h")+",both:"+hash("c"), "one:"+hash("a")+",two:"+hash("b")+",both:"+hash("c"))
	if err != nil {
		t.Fatal(err)
	}
	backend := &machinetest.Backend{}
	sessions, err := session.New(ctx, session.Options{
		Backend: backend, Recordings: rec, Dir: t.TempDir(), Max: 3,
		Idle: time.Minute, Resume: time.Hour, Log: log,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(Handler(Options{
		Callers: set, Sessions: sessions, Recordings: rec, Log: log,
		Views: &view.Server{PublicURL: "https://view.test"}, FreeBytes: func() (uint64, error) { return 1 << 40, nil },
	}))
	t.Cleanup(func() { srv.Close(); sessions.Close(ctx) })
	connect := func(key string) *mcp.ClientSession {
		c, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx,
			&mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp", HTTPClient: &http.Client{Transport: withKey(key)}, DisableStandaloneSSE: true}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	call := func(c *mcp.ClientSession, tool string, args map[string]any) (map[string]any, bool) {
		res, err := c.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil || res.IsError {
			return nil, false
		}
		out, _ := res.StructuredContent.(map[string]any)
		return out, true
	}
	one, two, chat, guest, both := connect("a"), connect("b"), connect("h"), connect("g"), connect("c")

	if res, err := http.Get(srv.URL + "/mcp"); err != nil || res.StatusCode != http.StatusNotFound {
		t.Errorf("a stranger gets %v %v", res.StatusCode, err)
	}
	for _, x := range []struct {
		c          *mcp.ClientSession
		has, lacks string
	}{{one, "browser_open", "open_desktop"}, {one, "ask_human", "control"}, {guest, "open_desktop", "browser_open"}, {guest, "open_desktop", "view_open"}, {both, "browser_open", "open_desktop"}} {
		list, err := x.c.ListTools(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		has := func(name string) bool {
			return slices.ContainsFunc(list.Tools, func(t *mcp.Tool) bool { return t.Name == name })
		}
		if !has(x.has) || has(x.lacks) {
			t.Errorf("has %s: %v, has %s: %v", x.has, has(x.has), x.lacks, has(x.lacks))
		}
	}

	shown, ok := call(one, "browser_show", map[string]any{"url": "https://one.test/"})
	if !ok {
		t.Fatal("browser_show failed")
	}
	name, handle := shown["name"], shown["handle"]
	if _, ok := call(two, "browser_read", map[string]any{"name": name}); ok {
		t.Error("another agent uses the name")
	}
	if _, ok := call(chat, "browser_read", map[string]any{"name": name}); ok {
		t.Error("the chat uses an agent's tool")
	}
	steps := func(refs ...string) (string, bool) {
		var list []map[string]any
		for _, r := range refs {
			list = append(list, map[string]any{"do": "click", "ref": r})
		}
		res, err := one.CallTool(ctx, &mcp.CallToolParams{Name: "browser_steps", Arguments: map[string]any{"name": name, "steps": list}})
		if err != nil {
			t.Fatal(err)
		}
		return res.Content[0].(*mcp.TextContent).Text, res.IsError
	}
	if got, failed := steps("e1", "e2"); failed || !strings.HasPrefix(got, "All 2 steps ran.") {
		t.Errorf("steps: %q", got)
	}
	before := len(backend.Last().Acts())
	if got, _ := steps("e1", "e404", "e3"); !strings.Contains(got, "Stopped at step 2 of 3 (click e404): no such element") {
		t.Errorf("a step that fails: %q", got)
	}
	if n := len(backend.Last().Acts()) - before; n != 3 { // two steps and the news
		t.Errorf("%d actions after a step failed", n)
	}
	if _, failed := steps(); !failed {
		t.Error("no steps are accepted")
	}
	folder := address(t, one, map[string]any{"name": name})
	secret := strings.Replace(folder, "/files/", "/secrets/", 1) + "pw?site="
	for _, x := range []struct {
		method, path, body string
		code               int
		want               string
	}{
		{"PUT", folder + "a%20b.pdf", "bytes", 200, "saved\n"},
		{"GET", folder, "", 200, "5\ta b.pdf\n"},
		{"GET", folder + "a%20b.pdf", "", 200, "bytes"},
		{"GET", folder + "other.pdf", "", 404, ""},
		{"PUT", folder + "..%2Fx", "bytes", 409, ""},
		{"PUT", secret + "https://one.test", "hunter2", 200, "saved\n"},
		{"PUT", secret + "nowhere", "hunter2", 409, "not that\n"},
		{"PUT", secret + "https://one.test", strings.Repeat("x", 20_000), 413, ""},
		{"GET", secret, "", 405, ""},
		{"GET", srv.URL + "/files/00000000000000000000000000000000/", "", 404, ""},
		{"GET", srv.URL + "/files//", "", 404, ""},
	} {
		if code, got := fetch(t, x.method, x.path, x.body); code != x.code || x.want != "" && got != x.want {
			t.Errorf("%s %s: %d %q", x.method, x.path, code, got)
		}
	}
	if _, ok := call(chat, "control", map[string]any{"handle": handle, "do": "back"}); ok {
		t.Error("back works while the agent has control")
	}
	if _, ok := call(chat, "control", map[string]any{"handle": handle, "do": "take"}); !ok {
		t.Error("the person cannot take over")
	}
	if _, ok := call(chat, "control", map[string]any{"handle": handle, "do": "back"}); !ok {
		t.Error("the person cannot go back a page")
	}
	if code, _ := fetch(t, "PUT", folder+"late.pdf", "bytes"); code != 409 {
		t.Errorf("the agent puts a file in while a person has control: %d", code)
	}
	if _, ok := call(one, "browser_read", map[string]any{"name": name}); ok {
		t.Error("the agent acts while a person has control")
	}

	// A client with one key: its agent opens the browser, and its view takes control.
	shown, ok = call(both, "browser_show", map[string]any{"url": "https://both.test/"})
	if !ok {
		t.Fatal("browser_show failed with one key for both")
	}
	if _, ok := call(both, "control", map[string]any{"handle": shown["handle"], "do": "take"}); !ok {
		t.Error("the person cannot take over with one key for both")
	}
	if _, ok := call(both, "browser_read", map[string]any{"name": shown["name"]}); ok {
		t.Error("the agent acts while a person has control, with one key for both")
	}
}
