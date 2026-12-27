package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"

	"github.com/AlmogBaku/aos-desktop-control/server/internal/callers"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/config"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/firewall"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/machine"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/mcpsrv"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/recording"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/session"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/view"
)

const (
	sweepEvery = 15 * time.Second
	// firewallEvery is short: a restart of Docker takes the rules out.
	firewallEvery = 5 * time.Second
	purgeEvery    = time.Hour
	// closeTimeout is for saving logins and ending recordings and containers. The service manager
	// must wait longer than this (compose.yaml).
	closeTimeout = 30 * time.Second
)

func serve(ctx context.Context, cfg config.Config) error {
	logger, err := newLogger(cfg.LogLevel)
	if err != nil {
		return err
	}
	defer func() { _ = logger.Sync() }()
	log := logger.Sugar()

	who, err := callers.Parse(cfg.MCPClients, cfg.MCPHosts, cfg.MCPAgents)
	if err != nil {
		return err
	}
	console, err := os.ReadFile(filepath.Join(cfg.ConsoleDir, "index.html"))
	if err != nil {
		return err
	}
	if err := firewall.Apply(ctx); err != nil {
		return err
	}
	docker, err := machine.NewDocker(ctx, cfg.MachineImage, machine.Limits{MemoryBytes: cfg.MemoryBytes, CPUs: cfg.MachineCPUs}, cfg.Features)
	if err != nil {
		return err
	}
	recordings, voice := &recording.Store{Dir: cfg.RecordingsDir, Log: log}, ""
	if cfg.VoiceKeyFile != "" {
		u, _ := url.Parse(cfg.VoiceURL) // checked by config
		voice = u.Hostname()
		recordings.Transcribe = recording.Transcriber(cfg.VoiceURL, cfg.VoiceModel, cfg.VoiceKeyFile)
	}
	recordings.Recover()
	sessions, err := session.New(ctx, session.Options{
		Backend: docker, Recordings: recordings, Dir: cfg.StateDir, Max: cfg.MaxMachines,
		Idle: cfg.IdleTimeout, Resume: cfg.ResumeTTL, Log: log,
	})
	if err != nil {
		return err
	}
	views := &view.Server{PublicURL: cfg.PublicURL, Log: log}
	mcpHandler := mcpsrv.Handler(mcpsrv.Options{
		Callers: who, Sessions: sessions, Views: views, Recordings: recordings,
		Console: string(console), Voice: voice, KeepDays: int(cfg.Retention.Hours() / 24),
		FreeBytes: func() (uint64, error) { return freeBytes(cfg.RecordingsDir) }, Version: version, Log: log,
	})

	public := http.NewServeMux()
	public.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprintln(w, "ok") })
	public.Handle("/", views)

	log.Infow("aos-desktop-control started", "version", version, "callers", who.Len(), "max_machines", cfg.MaxMachines,
		"voice", voice, "public_url", cfg.PublicURL)

	g, ctx := errgroup.WithContext(ctx)
	g.Go(func() error { return listen(ctx, cfg.Port, public) })
	g.Go(func() error { return listen(ctx, cfg.MCPPort, mcpHandler) })
	g.Go(func() error {
		return every(ctx, sweepEvery, func() { sessions.Sweep(context.WithoutCancel(ctx), time.Now()) })
	})
	g.Go(func() error {
		return every(ctx, firewallEvery, func() {
			if err := firewall.Apply(ctx); err != nil && ctx.Err() == nil {
				log.Errorw("the firewall is not in place", "error", err)
			}
		})
	})
	g.Go(func() error {
		recordings.Purge(cfg.Retention, time.Now())
		return every(ctx, purgeEvery, func() { recordings.Purge(cfg.Retention, time.Now()) })
	})
	err = g.Wait()

	closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
	defer cancel()
	sessions.Close(closing)
	log.Infow("aos-desktop-control stopped")
	return err
}

func newLogger(level string) (*zap.Logger, error) {
	cfg := zap.NewProductionConfig()
	var err error
	if cfg.Level, err = zap.ParseAtomicLevel(level); err != nil {
		return nil, err
	}
	return cfg.Build()
}

// listen serves on this host only, until ctx ends.
func listen(ctx context.Context, port int, h http.Handler) error {
	srv := &http.Server{
		Addr: net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), Handler: h, ReadHeaderTimeout: 10 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	go func() {
		<-ctx.Done()
		stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(stop)
	}()
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func every(ctx context.Context, d time.Duration, do func()) error {
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			do()
		}
	}
}

func freeBytes(dir string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Bsize), nil
}
