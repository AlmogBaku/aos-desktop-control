package mcpsrv

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/AlmogBaku/aos-desktop/recorder/internal/browser"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/browser/browsertest"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/callers"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/conn"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/conn/conntest"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/live"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/pool"
)

func agentHarness(t *testing.T) (*harness, browser.Set) {
	a, b := browsertest.Start(t), browsertest.Start(t)
	set, err := callers.Parse(hashLine("int-a", tokA), hashLine("aos-ui", tokHost), hashLine("ag-1", "tok-ag-1")+","+hashLine("ag-2", "tok-ag-2"))
	if err != nil {
		t.Fatal(err)
	}
	browsers := browser.Set{browser.New("ag-1", a.Dir), browser.New("ag-2", b.Dir)}
	h := &harness{}
	h.reg = conn.NewRegistry(pool.New(nil), func(string, string) conn.Recording { return &conntest.Rec{} }, time.Hour)
	ts := httptest.NewServer(Handler(Options{Callers: set, Registry: h.reg, Streams: live.NewSet(), Browsers: browsers,
		Console: func() (string, error) { return "", nil }, Version: "test"}))
	t.Cleanup(ts.Close)
	h.url = ts.URL
	return h, browsers
}

func text(t *testing.T, cs *mcp.ClientSession, tool string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		return err.Error(), true
	}
	return res.Content[0].(*mcp.TextContent).Text, res.IsError
}

func TestEachAgentReachesOnlyItsOwnBrowser(t *testing.T) {
	h, _ := agentHarness(t)
	one, failed1 := text(t, h.session(t, "tok-ag-1"), "browser_read", nil)
	two, failed2 := text(t, h.session(t, "tok-ag-2"), "browser_read", nil)
	if failed1 || failed2 || one == two || !strings.Contains(one, "page of ") {
		t.Fatalf("one=%q two=%q", one, two)
	}
	for _, tok := range []string{tokA, tokHost} {
		if out, failed := text(t, h.session(t, tok), "browser_read", nil); !failed {
			t.Fatalf("%s read an agent's browser: %q", tok, out)
		}
	}
}

// next polls until a message holds want, and returns the seq to go on from.
func next(t *testing.T, host *mcp.ClientSession, handle, conn any, got float64, want string) float64 {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
		out, msg := call(t, host, "live", map[string]any{"handle": handle, "conn": conn, "got": got})
		if msg != "" || out["closed"] != nil {
			t.Fatalf("poll: %v %q", out, msg)
		}
		got, _ = out["seq"].(float64)
		if strings.Contains(fmt.Sprint(out["messages"]), want) {
			return got
		}
	}
	t.Fatalf("no message with %q", want)
	return 0
}

func TestTheHostCarriesTheLiveView(t *testing.T) {
	h, _ := agentHarness(t)
	agent := h.session(t, "tok-ag-1")
	out, msg := call(t, agent, "ask_human", map[string]any{"reason": "solve the CAPTCHA"})
	if msg != "" || out["view"] != "browser" {
		t.Fatalf("%v %q", out, msg)
	}
	hd := out["handle"]
	if _, failed := text(t, agent, "live", map[string]any{"handle": hd}); !failed {
		t.Fatal("an agent reached the live view, so it could take control back")
	}
	host := h.session(t, tokHost)
	first, msg := call(t, host, "live", map[string]any{"handle": hd})
	if msg != "" {
		t.Fatal(msg)
	}
	seq := next(t, host, hd, first["conn"], 0, "solve the CAPTCHA")
	if _, msg := call(t, host, "live", map[string]any{"handle": hd, "conn": first["conn"], "n": 1, "send": []string{`t{"type":"take"}`}}); msg != "" {
		t.Fatal(msg)
	}
	next(t, host, hd, first["conn"], seq, `"you":true`)
	if out, failed := text(t, agent, "browser_read", nil); !failed || !strings.Contains(out, "a person has control") {
		t.Fatalf("the agent acted during a takeover: %q", out)
	}
	// a new stream of the same viewer keeps control; another viewer only watches
	again, _ := call(t, host, "live", map[string]any{"handle": hd, "viewer": first["viewer"]})
	next(t, host, hd, again["conn"], 0, `"you":true`)
	other, _ := call(t, host, "live", map[string]any{"handle": hd})
	next(t, host, hd, other["conn"], 0, `"you":false`)
	if out, _ := call(t, host, "live", map[string]any{"handle": hd, "conn": "unknown"}); out["closed"] == nil {
		t.Fatalf("an unknown stream: %v", out)
	}
}

func TestToolsPerRole(t *testing.T) {
	h, _ := agentHarness(t)
	for tok, want := range map[string]struct{ has, hasNot string }{
		"tok-ag-1": {"browser_click", "open_desktop"}, tokA: {"open_desktop", "browser_click"}, tokHost: {"browser_show", ""},
	} {
		res, err := h.session(t, tok).ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		names := map[string]bool{}
		for _, tool := range res.Tools {
			names[tool.Name] = true
		}
		if !names[want.has] || names[want.hasNot] {
			t.Errorf("%s: %v", tok, names)
		}
	}
}
