package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"

	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"
)

// shutdownTimeout bounds the graceful drain of the HTTP server once ctx is
// cancelled.
const shutdownTimeout = 10 * time.Second

// newLogger builds the production zap logger (JSON to stderr).
func newLogger() (*zap.Logger, error) {
	cfg := zap.NewProductionConfig()
	cfg.OutputPaths = []string{"stderr"}
	cfg.ErrorOutputPaths = []string{"stderr"}
	return cfg.Build()
}

// serverWithListener pairs an HTTP server with the listener it should serve on.
type serverWithListener struct {
	srv *http.Server
	ln  net.Listener
}

// runServers runs the HTTP server until ctx is cancelled or it fails, then
// gracefully shuts it down within shutdownTimeout.
func runServers(ctx context.Context, log *zap.SugaredLogger, servers ...*http.Server) error {
	withLn := make([]serverWithListener, 0, len(servers))
	for _, srv := range servers {
		ln, err := net.Listen("tcp", srv.Addr)
		if err != nil {
			for _, s := range withLn {
				_ = s.ln.Close()
			}
			return err
		}
		withLn = append(withLn, serverWithListener{srv, ln})
	}
	return runServersWithListeners(ctx, log, withLn)
}

// runServersWithListeners is the testable core: it serves each server on its
// paired listener and drives the bounded graceful shutdown.
func runServersWithListeners(ctx context.Context, log *zap.SugaredLogger, servers []serverWithListener) error {
	g, gctx := errgroup.WithContext(ctx)

	for _, s := range servers {
		g.Go(func() error {
			if err := s.srv.Serve(s.ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				return err
			}
			return nil
		})
	}

	g.Go(func() error {
		<-gctx.Done()
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
		defer cancel()
		for _, s := range servers {
			if err := s.srv.Shutdown(sctx); err != nil {
				log.Warnw("graceful shutdown timed out, forcing close", "addr", s.srv.Addr, "error", err)
				_ = s.srv.Close()
			}
		}
		log.Infow("aos-recorder stopped")
		return nil
	})

	return g.Wait()
}
