package mcpsrv

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"slices"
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

func TestEachRoleHasItsOwnTools(t *testing.T) {
	ctx, log, rec := context.Background(), zap.NewNop().Sugar(), &recording.Store{Dir: t.TempDir()}
	set, err := callers.Parse("guest:"+hash("g"), "chat:"+hash("h")+",both:"+hash("c"), "one:"+hash("a")+",two:"+hash("b")+",both:"+hash("c"))
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := session.New(ctx, session.Options{
		Backend: &machinetest.Backend{}, Recordings: rec, Dir: t.TempDir(), Max: 3,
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
	if _, ok := call(chat, "control", map[string]any{"handle": handle, "do": "take"}); !ok {
		t.Error("the person cannot take over")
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
