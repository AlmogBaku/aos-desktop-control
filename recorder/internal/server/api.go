// Package server is the recorder's health page: GET /desktop/healthz on loopback.
package server

import (
	"encoding/json"
	"net/http"

	"github.com/AlmogBaku/aos-desktop/recorder/internal/conn"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/pool"
)

var version = "dev"

func SetVersion(v string) { version = v }

func New(reg *conn.Registry, p *pool.Pool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /desktop/healthz", func(w http.ResponseWriter, _ *http.Request) {
		free, leased, broken := p.Status()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "version": version,
			"pool": map[string]int{"free": free, "leased": leased, "broken": broken}, "connections": reg.Count()})
	})
	return mux
}
