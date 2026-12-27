package mcpsrv

import (
	"context"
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
	"github.com/AlmogBaku/aos-desktop/recorder/internal/pool"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/ticket"
)

func agentHarness(t *testing.T) (*harness, browser.Set) {
	a, b := browsertest.Start(t), browsertest.Start(t)
	set, err := callers.Parse(hashLine("int-a", tokA), hashLine("aos-ui", tokHost), hashLine("ag-1", "tok-ag-1")+","+hashLine("ag-2", "tok-ag-2"))
	if err != nil {
		t.Fatal(err)
	}
	browsers := browser.Set{browser.New("ag-1", a.Dir), browser.New("ag-2", b.Dir)}
	h := &harness{tickets: ticket.New()}
	h.reg = conn.NewRegistry(pool.New(nil), func(string, string) conn.Recording { return &conntest.Rec{} }, time.Hour)
	ts := httptest.NewServer(Handler(Options{Callers: set, Registry: h.reg, Tickets: h.tickets, Browsers: browsers,
		WSOrigin: "wss://desktop.guest.example", Console: func() (string, error) { return "", nil }, Version: "test"}))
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

func TestOnlyTheHostGetsATicketForTheLiveView(t *testing.T) {
	h, browsers := agentHarness(t)
	agent := h.session(t, "tok-ag-1")
	out, msg := call(t, agent, "ask_human", map[string]any{"reason": "solve the CAPTCHA"})
	if msg != "" || out["handle"] != browsers[0].Handle || out["view"] != "browser" {
		t.Fatalf("%v %q", out, msg)
	}
	args := map[string]any{"handle": out["handle"]}
	if _, failed := text(t, agent, "ws_ticket", args); !failed {
		t.Fatal("an agent got a ticket, so it could take control back")
	}
	host := h.session(t, tokHost)
	first, msg := call(t, host, "ws_ticket", args)
	if msg != "" {
		t.Fatal(msg)
	}
	args["viewer"] = first["viewer"]
	second, _ := call(t, host, "ws_ticket", args)
	if second["viewer"] != first["viewer"] {
		t.Fatal("a reconnect lost the viewer, and with it control")
	}
	subject, err := h.tickets.Take(second["ticket"].(string))
	if id, viewer, ok := ticket.CutBrowser(subject); err != nil || !ok || id != browsers[0].ID || viewer != first["viewer"] {
		t.Fatalf("subject %q: %v", subject, err)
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
