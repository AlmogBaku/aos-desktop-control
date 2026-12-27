// Package mcpsrv is the recorder's MCP server (M1–M4): streamable HTTP on 127.0.0.1, bearer
// callers from internal/callers, open_desktop for interviewers, the browser tools for agents
// (agent.go), four app-only tools that act on a connection by its handle, and the ui://desktop/console resource. Tokens, handles and
// tickets are never logged.
package mcpsrv

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.uber.org/zap"

	"github.com/AlmogBaku/aos-desktop/recorder/internal/browser"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/callers"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/conn"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/pool"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/ticket"
)

const (
	ConsoleURI  = "ui://desktop/console"
	ConsoleMIME = "text/html;profile=mcp-app"
	// MaxConsoleBytes is the host's resources/read HTML cap (host request 4).
	MaxConsoleBytes = 2 << 20
	// MaxBodyBytes bounds one MCP request (the host caps app request bodies at 256 KiB).
	MaxBodyBytes = 256 << 10
	// MinFreeBytes is the disk quota checked before a recording starts (API.md §4).
	MinFreeBytes = 256 << 20
)

var (
	refRe    = regexp.MustCompile(`^s-[a-z2-7]{8}$`)
	handleRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

	errDenied    = errors.New("not allowed for this caller")
	errHandle    = errors.New("unknown handle")
	errRef       = errors.New("ref must match s-[a-z2-7]{8}")
	errNoDesktop = errors.New("no desktop free: every workspace is in use")
)

type Options struct {
	Callers  *callers.Set
	Registry *conn.Registry
	Tickets  *ticket.Tickets
	Browsers browser.Set
	// WSOrigin is the ws(s) form of AOS_DESKTOP_PUBLIC_ORIGIN: the console's only connectDomain.
	WSOrigin string
	// Console returns the rendered console HTML.
	Console func() (string, error)
	// FreeBytes reports free space on the recordings volume; nil disables the check (tests).
	FreeBytes func() (uint64, error)
	Version   string
	Log       *zap.SugaredLogger
}

// WSOrigin maps the public origin to its websocket form: https → wss anywhere, http → ws only
// for loopback / localhost (host request 2).
func WSOrigin(public string) (string, error) {
	u, err := url.Parse(public)
	if err != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" ||
		strings.ContainsAny(public, " ;\t\r\n") || public != u.Scheme+"://"+u.Host {
		return "", errors.New("AOS_DESKTOP_PUBLIC_ORIGIN must be an origin (scheme://host[:port])")
	}
	switch u.Scheme {
	case "https":
		return "wss://" + u.Host, nil
	case "http":
		h := u.Hostname()
		if h == "127.0.0.1" || h == "::1" || h == "localhost" || strings.HasSuffix(h, ".localhost") {
			return "ws://" + u.Host, nil
		}
		return "", errors.New("AOS_DESKTOP_PUBLIC_ORIGIN: http:// only for 127.0.0.1, [::1], localhost or *.localhost")
	}
	return "", errors.New("AOS_DESKTOP_PUBLIC_ORIGIN must be http(s)")
}

// Handler serves POST /mcp. Any request without a known caller token gets the same 404 as an
// unknown path, so the port does not advertise an MCP server to a caller without a token.
func Handler(o Options) http.Handler {
	if o.Log == nil {
		o.Log = zap.NewNop().Sugar()
	}
	// Each role is shown its own tools. The host sees all of them: it reads from this list which
	// tools open a view. The handlers check the role again.
	servers := map[callers.Role]*mcp.Server{
		callers.Interviewer: newServer(o, true, false),
		callers.Agent:       newServer(o, false, true),
		callers.Host:        newServer(o, true, len(o.Browsers) > 0),
	}
	stream := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		c, _ := o.Callers.Verify(callers.FromHeader(r.Header.Get("Authorization")))
		return servers[c.Role]
	},
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	verifier := func(_ context.Context, tok string, _ *http.Request) (*auth.TokenInfo, error) {
		c, ok := o.Callers.Verify(tok)
		if !ok {
			return nil, auth.ErrInvalidToken
		}
		return &auth.TokenInfo{UserID: roleName(c.Role) + ":" + c.Name, Extra: map[string]any{"caller": c}}, nil
	}
	inner := auth.RequireBearerToken(verifier, &auth.RequireBearerTokenOptions{AllowMissingExpiration: true})(stream)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.URL.Path != "/mcp" {
			http.NotFound(w, r)
			return
		}
		if _, ok := o.Callers.Verify(callers.FromHeader(r.Header.Get("Authorization"))); !ok {
			http.NotFound(w, r)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, MaxBodyBytes)
		inner.ServeHTTP(w, r)
	})
}

func roleName(r callers.Role) string {
	switch r {
	case callers.Interviewer:
		return "interviewer"
	case callers.Agent:
		return "agent"
	}
	return "host"
}

// caller is the verified caller the auth wrapper put on the request; fail closed without one.
func caller(req *mcp.CallToolRequest) (callers.Caller, bool) {
	if req == nil || req.Extra == nil || req.Extra.TokenInfo == nil {
		return callers.Caller{}, false
	}
	c, ok := req.Extra.TokenInfo.Extra["caller"].(callers.Caller)
	return c, ok && c.Name != ""
}

type openIn struct {
	Ref string `json:"ref" jsonschema:"the subject's ref, s- followed by 8 base32 characters"`
}
type openOut struct {
	Handle string `json:"handle"`
}
type handleIn struct {
	Handle string `json:"handle" jsonschema:"the handle open_desktop returned"`
}
type ticketIn struct {
	Handle string `json:"handle" jsonschema:"the handle the opening tool returned"`
	Viewer string `json:"viewer,omitempty" jsonschema:"browser view: the viewer id of an earlier ticket, to keep control over a reconnect"`
}
type ticketOut struct {
	Ticket    string `json:"ticket"`
	Viewer    string `json:"viewer,omitempty"`
	URL       string `json:"url"`
	ExpiresIn int    `json:"expires_in"`
}
type sessionOut struct {
	Session string `json:"session"`
}
type statusOut struct {
	Ref     string `json:"ref"`
	Open    bool   `json:"open"`
	Session string `json:"session,omitempty"`
	T       int64  `json:"t,omitempty"`
}

func appOnly(name, desc string) *mcp.Tool {
	return &mcp.Tool{Name: name, Description: desc,
		Meta: mcp.Meta{"ui": map[string]any{"resourceUri": ConsoleURI, "visibility": []string{"app"}}}}
}

func newServer(o Options, desktop, agent bool) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "aos-desktop", Version: o.Version}, nil)
	addConsole(s, o)
	if desktop {
		addDesktopTools(s, o)
	}
	if agent {
		addAgentTools(s, o)
	}
	return s
}

func addDesktopTools(s *mcp.Server, o Options) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "open_desktop",
		Description: "Open a hosted desktop for the subject with this ref; the subject sees it in the chat and can record their work.",
		Meta:        mcp.Meta{"ui": map[string]any{"resourceUri": ConsoleURI, "visibility": []string{"model"}}},
	}, func(_ context.Context, req *mcp.CallToolRequest, in openIn) (*mcp.CallToolResult, openOut, error) {
		cl, ok := caller(req)
		if !ok || cl.Role != callers.Interviewer {
			return nil, openOut{}, errDenied
		}
		if !refRe.MatchString(in.Ref) {
			return nil, openOut{}, errRef
		}
		c, err := o.Registry.Open(cl.Name, in.Ref)
		if errors.Is(err, pool.ErrExhausted) {
			return nil, openOut{}, errNoDesktop
		}
		if err != nil {
			o.Log.Warnw("open_desktop failed", "agent", cl.Name, "ref", in.Ref, "error", err)
			return nil, openOut{}, errors.New("desktop unavailable")
		}
		o.Log.Infow("open_desktop", "agent", cl.Name, "ref", in.Ref, "conn", c.ID)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "desktop opened for " + in.Ref}}},
			openOut{Handle: c.Handle()}, nil
	})

	mcp.AddTool(s, appOnly("ws_ticket", "One-time websocket ticket for the desktop (60 s)."),
		func(_ context.Context, req *mcp.CallToolRequest, in ticketIn) (*mcp.CallToolResult, ticketOut, error) {
			subject, viewer := "", ""
			if b := resolveBrowser(o, req, in.Handle); b != nil {
				if viewer = in.Viewer; !handleRe.MatchString(viewer) {
					viewer = browser.NewID()
				}
				subject = ticket.BrowserSubject(b.ID, viewer)
			} else {
				c, err := resolve(o, req, in.Handle)
				if err != nil {
					return nil, ticketOut{}, err
				}
				subject = c.ID
			}
			id, err := o.Tickets.Issue(subject)
			if errors.Is(err, ticket.ErrTooMany) {
				return nil, ticketOut{}, errors.New("too many outstanding tickets")
			}
			if err != nil {
				return nil, ticketOut{}, errors.New("ticket unavailable")
			}
			return nil, ticketOut{Ticket: id, Viewer: viewer, URL: o.WSOrigin + "/desktop/ws", ExpiresIn: int(ticket.TTL / time.Second)}, nil
		})

	mcp.AddTool(s, appOnly("record_start", "Start recording the desktop."),
		func(_ context.Context, req *mcp.CallToolRequest, in handleIn) (*mcp.CallToolResult, sessionOut, error) {
			c, err := resolve(o, req, in.Handle)
			if err != nil {
				return nil, sessionOut{}, err
			}
			if o.FreeBytes != nil {
				if free, err := o.FreeBytes(); err != nil || free < MinFreeBytes {
					return nil, sessionOut{}, errors.New("disk quota: not enough free space to record")
				}
			}
			session, err := c.RecordStart()
			if err != nil {
				return nil, sessionOut{}, errors.New("cannot start recording")
			}
			o.Log.Infow("record start", "ref", c.Key.Ref, "conn", c.ID, "session", session)
			return nil, sessionOut{Session: session}, nil
		})

	mcp.AddTool(s, appOnly("record_stop", "Stop recording; returns the session id."),
		func(_ context.Context, req *mcp.CallToolRequest, in handleIn) (*mcp.CallToolResult, sessionOut, error) {
			c, err := resolve(o, req, in.Handle)
			if err != nil {
				return nil, sessionOut{}, err
			}
			session, err := c.RecordStop()
			if err != nil {
				return nil, sessionOut{}, errors.New("not recording")
			}
			o.Log.Infow("record stop", "ref", c.Key.Ref, "conn", c.ID, "session", session)
			return nil, sessionOut{Session: session}, nil
		})

	mcp.AddTool(s, appOnly("status", "Desktop and recording status."),
		func(_ context.Context, req *mcp.CallToolRequest, in handleIn) (*mcp.CallToolResult, statusOut, error) {
			c, err := resolve(o, req, in.Handle)
			if err != nil {
				return nil, statusOut{}, err
			}
			out := statusOut{Ref: c.Key.Ref}
			if session, open := c.Recording().Open(); open {
				out.Open, out.Session = true, session
				if st := c.Recording().StartedAt(); !st.IsZero() {
					out.T = time.Since(st).Milliseconds()
				}
			}
			return nil, out, nil
		})
}

func addConsole(s *mcp.Server, o Options) {
	csp := map[string]any{"connectDomains": []string{o.WSOrigin}}
	s.AddResource(&mcp.Resource{URI: ConsoleURI, Name: "desktop-console", Title: "Desktop", MIMEType: ConsoleMIME,
		Meta: mcp.Meta{"ui": map[string]any{"csp": csp}}},
		func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			if req.Params.URI != ConsoleURI {
				return nil, mcp.ResourceNotFoundError(req.Params.URI)
			}
			html, err := o.Console()
			if err != nil {
				o.Log.Warnw("console unavailable", "error", err)
				return nil, errors.New("console unavailable")
			}
			if len(html) > MaxConsoleBytes {
				return nil, fmt.Errorf("console exceeds %d bytes", MaxConsoleBytes)
			}
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: ConsoleURI, MIMEType: ConsoleMIME,
				Text: html, Meta: mcp.Meta{"ui": map[string]any{"csp": csp}}}}}, nil
		})
}

// resolveBrowser maps a handle to an agent's browser, for a host only; nil for anything else.
func resolveBrowser(o Options, req *mcp.CallToolRequest, h string) *browser.Browser {
	if cl, ok := caller(req); !ok || cl.Role != callers.Host || !handleRe.MatchString(h) {
		return nil
	}
	return o.Browsers.ByHandle(h)
}

// resolve maps a handle to its connection. The app-only tools are the guest's controls (Record,
// Stop, the viewing ticket), so only a host may call them; an interviewer is refused even for its
// own handle. A host reaches any handle (aos-ui scopes it to the Session whose tool result carried
// it). Every refusal is the same error, so a caller cannot tell "not yours" from "none".
func resolve(o Options, req *mcp.CallToolRequest, h string) (*conn.Connection, error) {
	cl, ok := caller(req)
	if !ok || cl.Role != callers.Host || !handleRe.MatchString(h) {
		return nil, errHandle
	}
	c := o.Registry.ByHandle(h)
	if c == nil {
		return nil, errHandle
	}
	c.Touch()
	return c, nil
}
