package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/AlmogBaku/aos-desktop/recorder/internal/conn"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/conn/conntest"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/pool"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/pool/pooltest"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/ticket"
)

type harness struct {
	ts      *httptest.Server
	reg     *conn.Registry
	tickets *ticket.Tickets
}

func newHarness(t *testing.T, slots int) *harness {
	var dirs []string
	for i := 0; i < slots; i++ {
		dirs = append(dirs, pooltest.Start(t, false).Dir)
	}
	p := pool.New(dirs)
	reg := conn.NewRegistry(p, func(string, string) conn.Recording { return &conntest.Rec{} }, time.Hour)
	tk := ticket.New()
	ts := httptest.NewServer(New(Options{}, tk, reg, p, nil).Handler())
	t.Cleanup(ts.Close)
	return &harness{ts: ts, reg: reg, tickets: tk}
}

func (h *harness) dial(tk string, hdr http.Header) (*websocket.Conn, *http.Response, error) {
	d := websocket.Dialer{Subprotocols: []string{"binary"}}
	return d.Dial("ws"+strings.TrimPrefix(h.ts.URL, "http")+"/desktop/ws?ticket="+tk, hdr)
}

func TestHealthzAndHeaders(t *testing.T) {
	h := newHarness(t, 2)
	resp, err := http.Get(h.ts.URL + "/desktop/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&m)
	if resp.StatusCode != 200 || m["ok"] != true {
		t.Fatalf("healthz: %d %v", resp.StatusCode, m)
	}
	if resp.Header.Get("Content-Security-Policy") != "default-src 'none'; frame-ancestors 'none'" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("headers: %v", resp.Header)
	}
	// nothing else is served on the public listener
	for _, p := range []string{"/desktop/", "/desktop/ws-ticket", "/desktop/record/start", "/mcp"} {
		r, _ := http.Post(h.ts.URL+p, "application/json", nil)
		r.Body.Close()
		if r.StatusCode != 404 && r.StatusCode != 405 {
			t.Errorf("%s → %d", p, r.StatusCode)
		}
	}
}

func TestTicketIsTheOnlyWSCredential(t *testing.T) {
	h := newHarness(t, 2)
	a, err := h.reg.Open("int-a", "s-aaaa2222")
	if err != nil {
		t.Fatal(err)
	}
	// the MCP App sandbox has an opaque origin: no Origin and "null" both pass the ticket gate
	for _, hdr := range []http.Header{nil, {"Origin": []string{"null"}}, {"Origin": []string{"https://elsewhere.example"}}} {
		tk, _ := h.tickets.Issue(a.ID)
		ws, resp, err := h.dial(tk, hdr)
		if err != nil && (resp == nil || resp.StatusCode == 401 || resp.StatusCode == 403) {
			t.Fatalf("origin %v refused: %v", hdr, resp)
		}
		if ws != nil {
			ws.Close()
		}
		// replay of the same ticket → 401
		if _, resp, err := h.dial(tk, hdr); err == nil || resp == nil || resp.StatusCode != 401 {
			t.Fatalf("replay → %v", resp)
		}
	}
	if _, resp, err := h.dial("nope", nil); err == nil || resp == nil || resp.StatusCode != 401 {
		t.Fatalf("unknown ticket → %v", resp)
	}
	if _, resp, err := h.dial("", nil); err == nil || resp == nil || resp.StatusCode != 401 {
		t.Fatalf("missing ticket → %v", resp)
	}
	// a ticket for a connection that no longer exists → 401
	stale, _ := h.tickets.Issue("not-a-connection")
	if _, resp, err := h.dial(stale, nil); err == nil || resp == nil || resp.StatusCode != 401 {
		t.Fatalf("ticket for unknown connection → %v", resp)
	}
	closedTk, _ := h.tickets.Issue(a.ID)
	a.Close()
	if _, resp, err := h.dial(closedTk, nil); err == nil || resp == nil || (resp.StatusCode != 401 && resp.StatusCode != 409) {
		t.Fatalf("ticket for closed connection → %v", resp)
	}
}
