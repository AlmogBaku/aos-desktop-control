package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/AlmogBaku/aos-desktop/recorder/internal/conn"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/conn/conntest"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/pool"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/pool/pooltest"
)

func TestOnlyHealthIsServed(t *testing.T) {
	p := pool.New([]string{pooltest.Start(t, false).Dir})
	reg := conn.NewRegistry(p, func(string, string) conn.Recording { return &conntest.Rec{} }, time.Hour)
	ts := httptest.NewServer(New(reg, p))
	defer ts.Close()
	for path, want := range map[string]int{"/desktop/healthz": 200, "/desktop/ws": 404, "/mcp": 404, "/": 404} {
		res, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		_ = json.NewDecoder(res.Body).Decode(&m)
		_ = res.Body.Close()
		if res.StatusCode != want || (want == 200 && m["ok"] != true) {
			t.Errorf("%s: %d %v", path, res.StatusCode, m)
		}
	}
}
