// Package mcpsrv is the MCP server: the agent's tools (agent.go), the tool that opens a guest's
// desktop, and the app-only tools and page of a person's view (person.go). Keys, view addresses and
// input are never logged.
package mcpsrv

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.uber.org/zap"

	"github.com/AlmogBaku/aos-desktop-control/server/internal/callers"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/recording"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/session"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/view"
)

const (
	// maxBody bounds one request; hosts stop an app's request at 256 KiB too.
	maxBody = 256 << 10
	// minFree is the disk space a recording needs to start.
	minFree = 256 << 20
)

var errDenied = errors.New("not allowed for this caller")

// Options is everything the tools use.
type Options struct {
	Callers    *callers.Set
	Sessions   *session.Manager
	Views      *view.Server
	Recordings *recording.Store
	Console    string // the page of a person's view
	Voice      string // who turns speech into text
	KeepDays   int
	FreeBytes  func() (uint64, error)
	Version    string
	Log        *zap.SugaredLogger
}

// Handler serves POST /mcp. Without a known key every request gets the same 404 as an unknown path,
// so the port does not tell a stranger what it is.
func Handler(o Options) http.Handler {
	o.Views.Status = func(sess *session.Session) any { return status(o, sess) }
	o.Views.Page, o.Views.Calls = o.Console, map[string]view.Call{}
	// Each caller is shown its own tools. A caller that is only a host (the chat) sees all of them: it
	// reads from the list which tools open a view. Every tool checks the role again.
	servers := map[callers.Role]*mcp.Server{}
	for role := callers.Role(1); role <= callers.Interviewer|callers.Host|callers.Agent; role++ {
		s := mcp.NewServer(&mcp.Implementation{Name: "aos-desktop-control", Version: o.Version}, nil)
		addPage(s, o)
		if role == callers.Host || role.Has(callers.Interviewer) {
			addGuestTool(s, o)
		}
		if role == callers.Host || role.Has(callers.Agent) {
			addAgentTools(s, o)
		}
		if role.Has(callers.Host) {
			addPersonTools(s, o)
		}
		servers[role] = s
	}
	stream := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		c, _ := o.Callers.Verify(callers.FromHeader(r.Header.Get("Authorization")))
		return servers[c.Role]
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	verify := func(_ context.Context, key string, _ *http.Request) (*auth.TokenInfo, error) {
		c, ok := o.Callers.Verify(key)
		if !ok {
			return nil, auth.ErrInvalidToken
		}
		return &auth.TokenInfo{UserID: c.Name, Extra: map[string]any{"caller": c}}, nil
	}
	inner := auth.RequireBearerToken(verify, &auth.RequireBearerTokenOptions{AllowMissingExpiration: true})(stream)
	folders := files(o)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if strings.HasPrefix(r.URL.Path, filesPath) || strings.HasPrefix(r.URL.Path, secretsPath) {
			folders.ServeHTTP(w, r)
			return
		}
		if _, ok := o.Callers.Verify(callers.FromHeader(r.Header.Get("Authorization"))); !ok || r.URL.Path != "/mcp" {
			http.NotFound(w, r)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		r.Header.Set("Host", r.Host) // for folder: Go keeps it apart from the other headers
		inner.ServeHTTP(w, r)
	})
}

// caller is who sent this request, when they have this role.
func caller(req *mcp.CallToolRequest, role callers.Role) (string, error) {
	if req == nil || req.Extra == nil || req.Extra.TokenInfo == nil {
		return "", errDenied
	}
	c, ok := req.Extra.TokenInfo.Extra["caller"].(callers.Caller)
	if !ok || c.Name == "" || !c.Role.Has(role) {
		return "", errDenied
	}
	return c.Name, nil
}

func text(s string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: s}}}
}
