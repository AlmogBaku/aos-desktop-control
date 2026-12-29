package mcpsrv

import (
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/AlmogBaku/aos-desktop-control/server/internal/machine"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/session"
)

const (
	filesPath   = "/files/"
	secretsPath = "/secrets/"
	maxFile     = 100 << 20
	maxSecret   = 10 << 10
)

// folder says where the browser's folder is: at the address the agent already uses for its tools.
func folder(req *mcp.CallToolRequest, sess *session.Session) string {
	return "files: http://" + req.Extra.Header.Get("Host") + filesPath + sess.FilesKey() + "/"
}

// files serves each browser's folder to its agent. The key in the address is the only one, because an
// agent's command line does not have the key of its MCP connection.
func files(o Options) http.Handler {
	mux := http.NewServeMux()
	serve := func(pattern string, do func(http.ResponseWriter, *http.Request, *machine.Machine) error) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			sess, name := o.Sessions.ByFiles(r.PathValue("key")), r.PathValue("name")
			if sess == nil {
				http.NotFound(w, r)
				return
			}
			m, err := sess.Folder()
			if err == nil && name != "" && !machine.FileName(name) {
				err = errors.New("a name has at most 200 bytes, no / and no dot in front")
			}
			if err == nil {
				err = do(w, r, m)
			}
			var large *http.MaxBytesError
			switch {
			case err == nil:
			case errors.As(err, &large):
				http.Error(w, fmt.Sprintf("larger than %d KB", large.Limit>>10), http.StatusRequestEntityTooLarge)
			case errors.Is(err, machine.ErrNoFile):
				http.Error(w, err.Error(), http.StatusNotFound)
			default:
				http.Error(w, err.Error(), http.StatusConflict)
			}
		})
	}
	serve("GET /files/{key}/{$}", func(w http.ResponseWriter, r *http.Request, m *machine.Machine) error {
		list, err := m.Files(r.Context())
		if err != nil {
			return err
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		for _, f := range list {
			_, _ = fmt.Fprintf(w, "%d\t%s\n", f.Size, f.Name)
		}
		return nil
	})
	serve("GET /files/{key}/{name}", func(w http.ResponseWriter, r *http.Request, m *machine.Machine) error {
		body, size, err := m.GetFile(r.Context(), r.PathValue("name"))
		if err != nil {
			return err
		}
		defer func() { _ = body.Close() }()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", "attachment")
		if size >= 0 {
			w.Header().Set("Content-Length", fmt.Sprint(size))
		}
		_, _ = io.Copy(w, body) // a cut is seen by the length
		return nil
	})
	serve("PUT /files/{key}/{name}", func(w http.ResponseWriter, r *http.Request, m *machine.Machine) error {
		if err := m.PutFile(r.Context(), r.PathValue("name"), http.MaxBytesReader(w, r.Body, maxFile), r.ContentLength); err != nil {
			return err
		}
		_, _ = fmt.Fprintln(w, "saved")
		return nil
	})
	serve("PUT /secrets/{key}/{name}", func(w http.ResponseWriter, r *http.Request, m *machine.Machine) error {
		if err := m.PutSecret(r.Context(), r.PathValue("name"), r.URL.Query().Get("site"), http.MaxBytesReader(w, r.Body, maxSecret)); err != nil {
			return err
		}
		_, _ = fmt.Fprintln(w, "saved")
		return nil
	})
	return mux
}
