// Package view serves a machine's screen to one person's browser: Selkies' page, its live
// connection, and its files, under an address that nobody can guess and that ends with the view.
package view

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"go.uber.org/zap"

	"github.com/AlmogBaku/aos-desktop-control/server/internal/machine"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/session"
)

const (
	// unused is how long an address works while no live connection uses it.
	unused = 60 * time.Second
	// user is the name Selkies expects beside the machine's secret (machine/service.py).
	user       = "machine"
	liveRoute  = "/api/websockets"
	writeLimit = 10 * time.Second
	touchEvery = 20 * time.Second
	maxMessage = 8 << 20 // a picture on the clipboard
	newsRoute  = "/desktop-status"
	lookEvery  = 250 * time.Millisecond // in memory only

	// In CSS pixels: a view narrower than phoneWidth gets the mobile layout, and narrowest is how
	// narrow a page can get in this browser.
	phoneWidth = 480
	narrowest  = 500
	// firstWidth is how wide every screen begins (machine/service.py).
	firstWidth = 1366
	// minShortSide is the smallest screen Selkies makes (machine/service.py).
	minShortSide = 720
)

//go:embed page.js
var pageScript string

var pathRe = regexp.MustCompile(`^/([0-9a-f]{32})(/.*)$`)

// Server answers every live view.
type Server struct {
	PublicURL string // the origin the person's browser sees
	Log       *zap.SugaredLogger
	// Status is what the chat's card shows of a session.
	Status func(*session.Session) any
	// Page and Calls are the person's view and its tools, for a link (link.go).
	Page  string
	Calls map[string]Call

	mu    sync.Mutex
	views map[string]*view
	links map[string]*link
}

type view struct {
	session *session.Session
	made    time.Time
	used    time.Time
	open    int
}

// Open makes an address for one view of a session.
func (s *Server) Open(sess *session.Session) string {
	id := machine.Random(16)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.views == nil {
		s.views = map[string]*view{}
	}
	for k, v := range s.views {
		if v.expired() {
			delete(s.views, k)
		}
	}
	s.views[id] = &view{session: sess, made: time.Now(), used: time.Now()}
	return s.PublicURL + "/" + id + "/"
}

// Newest is the id of the session's newest view.
func (s *Server) Newest(sess *session.Session) (id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var made time.Time
	for k, v := range s.views {
		if v.session == sess && !v.expired() && v.made.After(made) {
			id, made = k, v.made
		}
	}
	return id
}

func (v *view) expired() bool { return v.open == 0 && time.Since(v.used) > unused }

func (s *Server) find(id string) *view {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.views[id]
	if v == nil || v.expired() {
		return nil
	}
	v.used = time.Now()
	return v
}

func (s *Server) count(v *view, by int) {
	s.mu.Lock()
	v.open += by
	v.used = time.Now()
	s.mu.Unlock()
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m := pathRe.FindStringSubmatch(r.URL.Path)
	if m == nil {
		http.NotFound(w, r)
		return
	}
	if l := s.findLink(m[1]); l != nil {
		s.serveLink(w, r, m[1], m[2], l)
		return
	}
	v := s.find(m[1])
	if v == nil {
		http.Error(w, "This link has ended. Ask your agent for a new one.", http.StatusNotFound)
		return
	}
	if r.Method == http.MethodGet && m[2] == newsRoute {
		s.news(w, r, v.session)
		return
	}
	screen := v.session.Screen()
	kind := route(r.Method, m[2])
	if screen == nil || kind == closed {
		http.NotFound(w, r)
		return
	}
	// Another site's page may know nothing about this address; if it ever does, its browser says so.
	if (kind == live || kind == upload) && r.Header.Get("Origin") != s.PublicURL {
		http.Error(w, "wrong origin", http.StatusForbidden)
		return
	}
	if kind == upload && !v.session.Status().Human {
		http.Error(w, "take over first", http.StatusForbidden)
		return
	}
	if kind == live {
		s.relay(w, r, v, screen)
		return
	}
	s.pass(w, r, v.session, screen, m[2], kind)
}

// news tells the page what changes in the session, for the card around it: page.js passes it on. It goes on
// after the browser closes, which is news too, and repeats itself now and then, so that no card stays wrong.
func (s *Server) news(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	type state struct {
		session.Status
		screen *machine.Machine
		view   string
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	out := http.NewResponseController(w)
	look := time.NewTicker(lookEvery)
	defer look.Stop()
	var last state
	var told time.Time
	for {
		if now := (state{sess.Status(), sess.Screen(), s.Newest(sess)}); now != last || time.Since(told) > touchEvery {
			data, err := json.Marshal(s.Status(sess))
			if err != nil {
				return
			}
			_ = out.SetWriteDeadline(time.Now().Add(writeLimit))
			if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil || out.Flush() != nil {
				return
			}
			last, told = now, time.Now()
		}
		select {
		case <-r.Context().Done():
			return
		case <-look.C:
		}
	}
}

type kind int

const (
	closed kind = iota
	page
	live
	upload
	download
)

// route names what a request is for. Selkies' addresses for running commands, managing sessions and
// controlling the desktop are not in it, so they do not exist here.
func route(method, path string) kind {
	api, isAPI := strings.CutPrefix(path, "/api/")
	get, post := method == http.MethodGet, method == http.MethodPost
	switch {
	case !isAPI && (get || method == http.MethodHead):
		return page
	case !isAPI:
		return closed
	case get && path == liveRoute:
		return live
	case get && (api == "status" || api == "file-manager/browse"):
		return page
	case get && (strings.HasPrefix(api, "files/") || strings.HasPrefix(api, "print/") || api == "file-manager/zip"),
		get && strings.HasPrefix(api, "file-dialog/") && strings.HasSuffix(api, "/file"):
		return download
	case post && (api == "upload" || api == "file-manager/mkdir" || strings.HasPrefix(api, "file-dialog/")):
		return upload
	}
	return closed
}

func (s *Server) pass(w http.ResponseWriter, r *http.Request, sess *session.Session, m *machine.Machine, path string, k kind) {
	note := func(name string, size int64) {
		if rec := sess.Status().Recorder; rec != nil && size > 0 {
			rec.File(name, size)
		}
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(p *httputil.ProxyRequest) {
			p.SetURL(&url.URL{Scheme: "http", Host: m.Screen})
			p.Out.URL.Path, p.Out.URL.RawPath = path, ""
			p.Out.Host = m.Screen
			p.Out.Header.Del("Origin") // checked above; Selkies would compare it with its own address
			p.Out.Header.Del("Cookie")
			if path == "/" {
				p.Out.Header.Set("Accept-Encoding", "identity") // addScript reads it
			}
			p.Out.SetBasicAuth(user, m.Secret)
		},
		ModifyResponse: func(res *http.Response) error {
			// The chat frames this page, and the address is the only key it needs.
			res.Header.Del("Content-Security-Policy")
			res.Header.Del("X-Frame-Options")
			res.Header.Del("Set-Cookie")
			res.Header.Del("Www-Authenticate")
			res.Header.Set("Referrer-Policy", "no-referrer")
			res.Header.Set("X-Content-Type-Options", "nosniff")
			if path == "/" && res.StatusCode == http.StatusOK && r.Method == http.MethodGet {
				return addScript(res)
			}
			if res.StatusCode < 300 {
				switch k {
				case upload:
					note("upload", uploaded(r))
				case download:
					note("download", res.ContentLength)
				}
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "the browser is closed", http.StatusBadGateway)
		},
	}
	proxy.ServeHTTP(w, r)
}

// addScript puts page.js before every script of Selkies' page.
func addScript(res *http.Response) error {
	page, err := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if err != nil {
		return err
	}
	page = bytes.Replace(page, []byte("<head>"), []byte("<head><script>"+pageScript+"</script>"), 1)
	res.Body = io.NopCloser(bytes.NewReader(page))
	res.ContentLength = int64(len(page))
	res.Header.Set("Content-Length", strconv.Itoa(len(page)))
	res.Header.Del("Etag")
	return nil
}

// uploaded is a file's size. A large file arrives in slices, and the last one tells.
func uploaded(r *http.Request) int64 {
	if r.Header.Get("X-Upload-Offset") == "" {
		return r.ContentLength
	}
	if r.Header.Get("X-Upload-Final") != "1" {
		return 0
	}
	total, _ := strconv.ParseInt(r.Header.Get("X-Upload-Total"), 10, 64)
	return total
}

// relay carries one live connection: everything Selkies sends, and from the person only what the
// filter lets through.
func (s *Server) relay(w http.ResponseWriter, r *http.Request, v *view, m *machine.Machine) {
	auth := &http.Request{Header: http.Header{}}
	auth.SetBasicAuth(user, m.Secret)
	target := url.URL{Scheme: "ws", Host: m.Screen, Path: liveRoute, RawQuery: r.URL.RawQuery}
	up, res, err := (&websocket.Dialer{HandshakeTimeout: writeLimit}).DialContext(r.Context(), target.String(), auth.Header)
	if res != nil {
		_ = res.Body.Close()
	}
	if err != nil {
		http.Error(w, "the browser is closed", http.StatusBadGateway)
		return
	}
	defer func() { _ = up.Close() }()
	down, err := (&websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}).Upgrade(w, r, nil) // checked by the caller
	if err != nil {
		return
	}
	defer func() { _ = down.Close() }()
	down.SetReadLimit(maxMessage)
	s.count(v, 1)
	defer s.count(v, -1)

	p := &person{session: v.session, machine: m, up: up, size: map[string]string{}}
	v.session.Touch()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = down.Close() }()
		for {
			kind, msg, err := up.ReadMessage()
			if err != nil {
				return
			}
			_ = down.SetWriteDeadline(time.Now().Add(writeLimit))
			if down.WriteMessage(kind, msg) != nil {
				return
			}
		}
	}()
	go p.watch(done)
	inputs := make(chan string, clump)
	go func() {
		if spread(inputs, func(msg string) error { return p.send(websocket.TextMessage, []byte(msg)) }) != nil {
			_ = down.Close()
			for range inputs { // until the reader below sees that the connection is closed
			}
		}
	}()
	for {
		kind, msg, err := down.ReadMessage()
		if err != nil {
			break
		}
		if _, class := classify(string(msg)); kind == websocket.TextMessage && class == needsControl {
			inputs <- string(msg)
		} else if p.send(kind, msg) != nil {
			break
		}
	}
	close(inputs)
	_ = up.Close()
	<-done
}

// person is the sending side of one live connection.
type person struct {
	session *session.Session
	machine *machine.Machine
	up      *websocket.Conn

	mu     sync.Mutex
	hidden bool
	size   map[string]string // the view's size, until the person has control
	dots   float64           // how many pixels this device has for each CSS pixel
	zoom   int               // of the browser, in percent
}

func (p *person) send(kind int, msg []byte) error {
	st := p.session.Status()
	p.mu.Lock()
	defer p.mu.Unlock()
	if kind == websocket.BinaryMessage {
		if !st.Human || len(msg) == 0 || msg[0] != microphone && msg[0] != camera {
			return nil
		}
		return p.write(kind, msg)
	}
	text := string(msg)
	verb, class := classify(text)
	switch class {
	case refused:
		return nil
	case resizes:
		if !st.Human {
			p.size[verb] = text
			return nil
		}
	case needsControl:
		if !st.Human {
			return nil
		}
		if st.Recorder != nil {
			st.Recorder.Input(text)
		}
	case passes:
		switch verb {
		case "SETTINGS":
			p.dots = dotsIn(text)
			if !st.Human {
				msg = standardSize(text)
			}
		case "PAGE_HIDDEN":
			p.hidden = true
		case "PAGE_SHOWN":
			p.hidden = false
		}
	}
	return p.write(kind, msg)
}

// standardSize puts the first size of every screen (machine/service.py) in place of the view's own;
// without control a view must not change the screen the agent works on.
func standardSize(text string) []byte {
	verb, body, _ := strings.Cut(text, ",")
	settings := map[string]any{}
	_ = json.Unmarshal([]byte(body), &settings) // settings that do not read are no settings
	settings["manual_resolution"], settings["scaling_dpi"] = false, 96
	settings["initialClientWidth"], settings["initialClientHeight"] = firstWidth, 768
	out, _ := json.Marshal(settings) // it came from JSON
	return []byte(verb + "," + string(out))
}

func dotsIn(settings string) float64 {
	var s struct {
		DPI float64 `json:"scaling_dpi"`
	}
	_, body, _ := strings.Cut(settings, ",")
	if json.Unmarshal([]byte(body), &s) != nil || s.DPI < 96 {
		return 1
	}
	return s.DPI / 96
}

// zoomFor makes the page as narrow as a browser window gets when the view is a phone's, so that sites
// show their mobile layout. Everything else sees the page at its own size.
// A sharp display has more pixels for the same view, so there the page is drawn larger: it stays about as
// wide as it was while the person only watched.
func zoomFor(msg string, dots float64) int {
	var w, h float64
	if n, _ := fmt.Sscanf(msg, "r,%fx%f", &w, &h); n != 2 {
		var s struct{ InitialClientWidth, InitialClientHeight float64 }
		body, ok := strings.CutPrefix(msg, "SETTINGS,")
		if !ok || json.Unmarshal([]byte(body), &s) != nil {
			return 0
		}
		w, h, dots = s.InitialClientWidth, s.InitialClientHeight, dotsIn(msg)
	}
	switch {
	case w <= 0 || h <= 0:
		return 0
	case w/dots >= phoneWidth:
		return int(min(max(w*100/firstWidth, 100), dots*100))
	}
	return int(max(w, w*minShortSide/min(w, h)) * 100 / narrowest)
}

// write is called with mu held.
func (p *person) write(kind int, msg []byte) error {
	if kind == websocket.TextMessage {
		if z := zoomFor(string(msg), p.dots); z != 0 && z != p.zoom {
			p.zoom = z
			_ = p.machine.Zoom(context.Background(), z) // a machine that does not answer ends this connection too
		}
	}
	_ = p.up.SetWriteDeadline(time.Now().Add(writeLimit))
	return p.up.WriteMessage(kind, msg)
}

// watch gives the screen the view's size once the person takes control, and counts watching as use.
func (p *person) watch(done <-chan struct{}) {
	check, touch := time.NewTicker(200*time.Millisecond), time.NewTicker(touchEvery)
	defer check.Stop()
	defer touch.Stop()
	for {
		select {
		case <-done:
			return
		case <-touch.C:
			p.mu.Lock()
			hidden := p.hidden
			p.mu.Unlock()
			if !hidden {
				p.session.Touch()
			}
		case <-check.C:
			p.mu.Lock()
			if len(p.size) > 0 && p.session.Status().Human {
				for verb, text := range p.size {
					_ = p.write(websocket.TextMessage, []byte(text))
					delete(p.size, verb)
				}
			}
			p.mu.Unlock()
		}
	}
}
