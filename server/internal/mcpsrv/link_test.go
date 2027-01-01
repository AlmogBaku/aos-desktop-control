package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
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

func TestALinkWorksInOneBrowser(t *testing.T) {
	ctx, log, rec := context.Background(), zap.NewNop().Sugar(), &recording.Store{Dir: t.TempDir()}
	set, err := callers.Parse("", "", "one:"+hash("a"))
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := session.New(ctx, session.Options{
		Backend: &machinetest.Backend{}, Recordings: rec, Dir: t.TempDir(), Max: 3, Idle: time.Minute, Resume: time.Hour, Log: log,
	})
	if err != nil {
		t.Fatal(err)
	}
	views := &view.Server{Log: log}
	public := httptest.NewServer(views)
	views.PublicURL = public.URL
	srv := httptest.NewServer(Handler(Options{Callers: set, Sessions: sessions, Recordings: rec, Log: log, Views: views, Console: "the page"}))
	t.Cleanup(func() { srv.Close(); public.Close(); sessions.Close(ctx) })
	agent, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx,
		&mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp", HTTPClient: &http.Client{Transport: withKey("a")}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = agent.Close() })
	tool := func(name string, args map[string]any) (string, bool) {
		res, err := agent.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return res.Content[0].(*mcp.TextContent).Text, !res.IsError
	}
	field := func(said, name string) string {
		_, after, _ := strings.Cut(said, name+": ")
		value, _, _ := strings.Cut(after, "\n")
		return value
	}
	browser := func() *http.Client { jar, _ := cookiejar.New(nil); return &http.Client{Jar: jar} }
	phone, other := browser(), browser()
	ask := func(c *http.Client, method, url, origin, body string) (int, string) {
		req, _ := http.NewRequest(method, url, strings.NewReader(body))
		req.Header.Set("Origin", origin)
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		got, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(got)
	}

	said, _ := tool("ask_human", map[string]any{"url": "https://one.test/", "reason": "Log in"})
	link, name := field(said, "link"), field(said, "name")
	take := `{"do":"take"}`
	for _, x := range []struct {
		what         string
		c            *http.Client
		method, path string
		origin, body string
		code         int
		want         string
	}{
		{"a preview", other, "GET", "", "", "", 200, "the page"},
		{"before Continue", phone, "GET", "link", "", "", 401, ""},
		{"a call before Continue", phone, "POST", "call/control", public.URL, take, 401, ""},
		{"Continue from another site", other, "POST", "link", "https://other.test", "", 403, ""},
		{"Continue", phone, "POST", "link", public.URL, "", 200, name},
		{"the page again", phone, "GET", "link", "", "", 200, name},
		{"another browser", other, "GET", "link", "", "", 403, ""},
		{"Continue in another browser", other, "POST", "link", public.URL, "", 403, ""},
		{"a call from another browser", other, "POST", "call/control", public.URL, take, 403, ""},
		{"a call from another site", phone, "POST", "call/control", "https://other.test", take, 403, ""},
		{"an agent's tool", phone, "POST", "call/browser_read", public.URL, "{}", 400, ""},
		{"what the agent asks", phone, "POST", "call/status", public.URL, "{}", 200, `"reason":"Log in"`},
		{"the picture", phone, "POST", "call/view_open", public.URL, "{}", 200, public.URL},
		{"take over", phone, "POST", "call/control", public.URL, take, 200, `"human":true`},
	} {
		if code, got := ask(x.c, x.method, link+x.path, x.origin, x.body); code != x.code || !strings.Contains(got, x.want) {
			t.Errorf("%s: %d %q", x.what, code, got)
		}
	}
	if _, ok := tool("browser_read", map[string]any{"name": name}); ok {
		t.Error("the agent acts while a person has control")
	}
	if code, _ := ask(phone, "POST", link+"call/control", public.URL, `{"do":"hand_back"}`); code != 200 {
		t.Errorf("hand back: %d", code)
	}
	if _, ok := tool("browser_read", map[string]any{"name": name}); !ok {
		t.Error("the agent cannot go on after the hand back")
	}
	tool("browser_show", map[string]any{"name": name})
	if code, got := ask(phone, "GET", link, "", ""); code != 404 || !strings.Contains(got, "new one") {
		t.Errorf("the link before the newest: %d %q", code, got)
	}
}
