package machine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gorilla/websocket"
)

const (
	startTimeout  = 40 * time.Second
	actionTimeout = 60 * time.Second
	maxReply      = 64 << 20 // a browser's whole saved state
)

var (
	// ErrGone means that nothing answers at the machine's address any more.
	ErrGone   = errors.New("the browser is not answering")
	ErrNoFile = errors.New("no file with that name")
)

// caller gives up early on an address where nothing is: a machine that ended does not refuse.
var caller = &http.Client{Transport: &http.Transport{DialContext: (&net.Dialer{Timeout: 3 * time.Second}).DialContext}}

// State is what another machine needs to go on where this one stopped. Identity is how sites
// recognise the browser; Storage is its cookies and site storage.
type State struct {
	Identity json.RawMessage `json:"identity,omitempty"`
	Storage  json.RawMessage `json:"storage,omitempty"`
	URL      string          `json:"url,omitempty"`
}

// Open waits for the machine to answer and starts its browser, with a saved state when there is one.
func (m *Machine) Open(ctx context.Context, mode Mode, state State) error {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	ready := []string{"http://" + m.Helper + "/health"}
	if mode == Screen {
		ready = append(ready, "http://"+m.Screen+"/api/health")
	}
	for _, u := range ready {
		if err := m.waitFor(ctx, u); err != nil {
			return err
		}
	}
	body := map[string]any{"url": state.URL, "state": State{Identity: state.Identity, Storage: state.Storage}}
	_, err := m.post(ctx, m.Helper, "/start", body)
	return err
}

func (m *Machine) waitFor(ctx context.Context, u string) error {
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+m.Secret)
		if res, err := http.DefaultClient.Do(req); err == nil {
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return errors.New("the browser did not start in time")
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// Address reads the page the browser is on.
func (m *Machine) Address(ctx context.Context) (string, error) {
	s, err := m.state(ctx, "/state?address")
	return s.URL, err
}

// State reads the browser's identity, logins and address. The person may see an empty window meanwhile.
func (m *Machine) State(ctx context.Context) (State, error) { return m.state(ctx, "/state") }

func (m *Machine) state(ctx context.Context, path string) (State, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	raw, err := m.do(ctx, http.MethodGet, m.Helper, path, nil)
	if err != nil {
		return State{}, err
	}
	var s State
	return s, json.Unmarshal(raw, &s)
}

// Act runs one browser action (machine/service.py).
func (m *Machine) Act(ctx context.Context, action map[string]any) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, actionTimeout)
	defer cancel()
	return m.post(ctx, m.Helper, "/act", action)
}

// Zoom sets how large the browser on the screen draws everything, in percent.
func (m *Machine) Zoom(ctx context.Context, percent int) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, err := m.post(ctx, m.Helper, "/zoom", map[string]any{"percent": percent})
	return err
}

// Toolbar shows the browser on the screen with its tabs and address bar, or only the page.
func (m *Machine) Toolbar(ctx context.Context, show bool) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, err := m.post(ctx, m.Helper, "/toolbar", map[string]any{"show": show})
	return err
}

// Back shows the page before, or closes a pop-up that has none.
func (m *Machine) Back(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, actionTimeout)
	defer cancel()
	_, err := m.post(ctx, m.Helper, "/back", map[string]any{})
	return err
}

// Use runs one action on the screen, in Anthropic's computer use vocabulary.
func (m *Machine) Use(ctx context.Context, action map[string]any) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, actionTimeout)
	defer cancel()
	return m.post(ctx, m.Screen, "/api/computer-use", action)
}

// Records opens the recorder extension's channel: commands in, records out.
func (m *Machine) Records(ctx context.Context) (*websocket.Conn, error) {
	h := http.Header{"Authorization": {"Bearer " + m.Secret}}
	d := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	ws, res, err := d.DialContext(ctx, "ws://"+m.Helper+"/records", h)
	if res != nil {
		_ = res.Body.Close()
	}
	if err != nil {
		return nil, ErrGone
	}
	return ws, nil
}

// File is one file in the browser's folder: what it downloads to and uploads from.
type File struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// FileName reports whether a file in the folder can have this name.
func FileName(name string) bool {
	return name != "" && len(name) <= 200 && utf8.ValidString(name) && name[0] != '.' &&
		!strings.ContainsFunc(name, func(r rune) bool { return r == '/' || r == '\\' || unicode.IsControl(r) })
}

// Files lists the folder, the newest file last.
func (m *Machine) Files(ctx context.Context) ([]File, error) {
	ctx, cancel := context.WithTimeout(ctx, actionTimeout)
	defer cancel()
	raw, err := m.do(ctx, http.MethodGet, m.Helper, "/files", nil)
	if err != nil {
		return nil, err
	}
	var out struct{ Files []File }
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	// A name comes from a website.
	return slices.DeleteFunc(out.Files, func(f File) bool { return !FileName(f.Name) }), nil
}

// GetFile opens one file of the folder.
func (m *Machine) GetFile(ctx context.Context, name string) (io.ReadCloser, int64, error) {
	res, err := m.send(ctx, http.MethodGet, m.Helper, "/files/"+url.PathEscape(name), nil, 0)
	if err != nil {
		return nil, 0, err
	}
	if res.StatusCode != http.StatusOK {
		_ = res.Body.Close()
		return nil, 0, ErrNoFile
	}
	return res.Body, res.ContentLength, nil
}

// PutFile saves one file in the folder. size is -1 when it is not known.
func (m *Machine) PutFile(ctx context.Context, name string, body io.Reader, size int64) error {
	res, err := m.send(ctx, http.MethodPut, m.Helper, "/files/"+url.PathEscape(name), body, size)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	_, err = result(res)
	return err
}

// PutSecret gives the browser a value to type on one site, without the chat seeing it.
func (m *Machine) PutSecret(ctx context.Context, name, site string, value io.Reader) error {
	res, err := m.send(ctx, http.MethodPut, m.Helper, "/secrets/"+url.PathEscape(name)+"?site="+url.QueryEscape(site), value, -1)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	_, err = result(res)
	return err
}

func (m *Machine) post(ctx context.Context, host, path string, body any) (map[string]any, error) {
	raw, err := m.do(ctx, http.MethodPost, host, path, body)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	return out, json.Unmarshal(raw, &out)
}

func (m *Machine) do(ctx context.Context, method, host, path string, body any) ([]byte, error) {
	var in io.Reader
	size := 0
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		in, size = bytes.NewReader(b), len(b)
	}
	res, err := m.send(ctx, method, host, path, in, int64(size))
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	return result(res)
}

func (m *Machine) send(ctx context.Context, method, host, path string, body io.Reader, size int64) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://"+host+path, body)
	if err != nil {
		return nil, err
	}
	req.ContentLength = size
	req.Header.Set("Authorization", "Bearer "+m.Secret)
	req.Header.Set("Content-Type", "application/json")
	res, err := caller.Do(req)
	var large *http.MaxBytesError
	if errors.As(err, &large) {
		return nil, err
	}
	if err != nil {
		var ue *url.Error
		var dial *net.OpError
		if errors.As(err, &ue) && ue.Timeout() && (!errors.As(err, &dial) || dial.Op != "dial") {
			return nil, errors.New("the browser took too long")
		}
		return nil, ErrGone
	}
	return res, nil
}

// result reads an answer in JSON, which may say what went wrong.
func result(res *http.Response) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxReply))
	if err != nil {
		return nil, ErrGone
	}
	var failed struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(raw, &failed) != nil || res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the browser failed (status %d)", res.StatusCode)
	}
	if failed.Error != "" {
		return nil, errors.New(failed.Error)
	}
	return raw, nil
}
