package view

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/AlmogBaku/aos-desktop-control/server/internal/machine"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/session"
)

const (
	// linkUnused is how long a link works after its last use.
	linkUnused = 24 * time.Hour
	linkCookie = "link"
	maxCall    = 256 << 10 // as for an MCP request: a piece of speech is the largest
)

// Call is one of the tools of the person's view.
type Call func(ctx context.Context, sess *session.Session, args json.RawMessage) (any, error)

// link is the person's view as a page of its own, for a chat that cannot show it. The agent and the chat
// see its address, so it works only in the browser where a person first pressed Continue.
type link struct {
	session *session.Session
	shown   int
	browser string // the cookie of that browser; empty until then
	used    time.Time
}

// Link makes the address of a page that shows a session. The session's earlier link ends.
func (s *Server) Link(sess *session.Session, shown int) string {
	id := machine.Random(16)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.links == nil {
		s.links = map[string]*link{}
	}
	for k, l := range s.links {
		if l.session == sess || time.Since(l.used) > linkUnused {
			delete(s.links, k)
		}
	}
	s.links[id] = &link{session: sess, shown: shown, used: time.Now()}
	return s.PublicURL + "/" + id + "/"
}

func (s *Server) findLink(id string) *link {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.links[id]
	if l == nil || time.Since(l.used) > linkUnused {
		return nil
	}
	return l
}

// enter says whether this browser may use the link: 200, 401 before anyone pressed Continue, or 403 when
// that was in another browser. claim is that press.
func (s *Server) enter(w http.ResponseWriter, r *http.Request, id string, l *link, claim bool) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l.browser == "" {
		if !claim {
			return http.StatusUnauthorized
		}
		l.browser = machine.Random(16)
		http.SetCookie(w, &http.Cookie{
			Name: linkCookie, Value: l.browser, Path: "/" + id + "/", HttpOnly: true,
			Secure: strings.HasPrefix(s.PublicURL, "https://"), SameSite: http.SameSiteStrictMode,
		})
	} else if c, err := r.Cookie(linkCookie); err != nil || c.Value != l.browser {
		return http.StatusForbidden
	}
	l.used = time.Now()
	return http.StatusOK
}

func (s *Server) serveLink(w http.ResponseWriter, r *http.Request, id, path string, l *link) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "frame-ancestors 'none'")
	get, post := r.Method == http.MethodGet, r.Method == http.MethodPost
	if post && r.Header.Get("Origin") != s.PublicURL {
		http.Error(w, "wrong origin", http.StatusForbidden)
		return
	}
	switch {
	case path == "/" && (get || r.Method == http.MethodHead):
		// A chat reads the address too, for a preview: this page alone opens nothing.
		h.Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(s.Page))
	case path == "/link" && (get || post):
		if code := s.enter(w, r, id, l, post); code != http.StatusOK {
			w.WriteHeader(code)
			return
		}
		reply(w, http.StatusOK, map[string]any{"name": l.session.Name(), "shown": l.shown})
	case strings.HasPrefix(path, "/call/") && post:
		if code := s.enter(w, r, id, l, false); code != http.StatusOK {
			w.WriteHeader(code)
			return
		}
		call := s.Calls[strings.TrimPrefix(path, "/call/")]
		var args json.RawMessage
		if call == nil || json.NewDecoder(http.MaxBytesReader(w, r.Body, maxCall)).Decode(&args) != nil {
			http.Error(w, "unknown call", http.StatusBadRequest)
			return
		}
		out, err := call(r.Context(), l.session, args)
		if err != nil {
			reply(w, http.StatusConflict, map[string]any{"error": err.Error()})
			return
		}
		reply(w, http.StatusOK, out)
	default:
		http.NotFound(w, r)
	}
}

func reply(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}
