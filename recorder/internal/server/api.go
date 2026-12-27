// Package server is the recorder's public listener (M2), the only one the ingress reaches: GET
// /desktop/healthz and GET /desktop/ws?ticket=. The MCP App's sandbox sends Origin: null, so the
// one-time ticket (issued by the ws_ticket tool) is the only credential; no Origin check.
package server

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/gorilla/websocket"
	"go.uber.org/zap"

	"github.com/AlmogBaku/aos-desktop/recorder/internal/browser"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/conn"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/pool"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/proxy"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/ticket"
)

var version = "dev"

func SetVersion(v string) { version = v }

type Options struct{ Browsers browser.Set }

type Server struct {
	opts     Options
	tickets  *ticket.Tickets
	registry *conn.Registry
	pool     *pool.Pool
	log      *zap.SugaredLogger
	upgrader websocket.Upgrader
}

func New(opts Options, t *ticket.Tickets, reg *conn.Registry, p *pool.Pool, logger *zap.SugaredLogger) *Server {
	if logger == nil {
		logger = zap.NewNop().Sugar()
	}
	s := &Server{opts: opts, tickets: t, registry: reg, pool: p, log: logger}
	s.upgrader = proxy.Upgrader(func(*http.Request) bool { return true }) // the ticket is the credential
	return s
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /desktop/healthz", s.handleHealthz)
	mux.HandleFunc("GET /desktop/ws", s.handleWS)
	return headers(mux)
}

func headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	free, leased, broken := s.pool.Status()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "version": version,
		"pool": map[string]int{"free": free, "leased": leased, "broken": broken}, "connections": s.registry.Count()})
}

// handleWS: ticket → connection; one WS per connection (a newer one replaces the old, 4001).
func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	connID, err := s.tickets.Take(r.URL.Query().Get("ticket"))
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if id, viewer, ok := ticket.CutBrowser(connID); ok {
		b := s.opts.Browsers.ByID(id)
		if b == nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if ws, err := s.upgrader.Upgrade(w, r, nil); err == nil {
			b.Relay(r.Context(), ws, viewer)
		}
		return
	}
	c := s.registry.ByID(connID)
	if c == nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	lease := c.Lease()
	if lease == nil {
		http.Error(w, "conflict", http.StatusConflict)
		return
	}
	ws, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	gen, err := c.SetWSCloser(func() {
		_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4001, "replaced"), time.Now().Add(time.Second))
		_ = ws.Close()
	})
	if err != nil { // closed between lookup and here: never relay to a released workspace
		_ = ws.Close()
		return
	}
	if c.Lease() == nil {
		c.CloseWS()
		return
	}
	c.Touch()
	if err := proxy.Relay(r.Context(), ws, lease.RFBSock(), c.Recording(), s.log); err != nil {
		_ = ws.Close()
	}
	c.WSDone(gen)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
