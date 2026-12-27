package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/AlmogBaku/aos-desktop/recorder/internal/browser"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/callers"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/config"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/conn"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/mcpsrv"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/pool"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/recording"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/server"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/ticket"
)

// Exporter is set by main to the export package's entry point (steps.jsonl + timeline.md);
// kept as a variable so the recorder does not depend on export while it is being built.
var Exporter func(dir string) error

func newRootCmd() *cobra.Command {
	v := viper.New()
	cmd := &cobra.Command{
		Use:   "aos-recorder",
		Short: "aos-desktop recorder: MCP server, noVNC↔RFB proxy, three-layer recordings (API.md)",
		Long: `aos-recorder serves two listeners. The MCP server on 127.0.0.1:<AOS_DESKTOP_MCP_PORT>
(default 18091, path /mcp) takes bearer callers (AOS_DESKTOP_MCP_CLIENTS / AOS_DESKTOP_MCP_HOSTS)
and offers open_desktop, the app-only desktop tools and the ui://desktop/console resource. The
public listener on 127.0.0.1:<AOS_DESKTOP_PORT> (default 18090, behind the ingress) serves only
/desktop/ws?ticket= and /desktop/healthz. Configuration is read only from AOS_DESKTOP_*
environment variables (API.md §8); no .env is loaded.`,
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
			return config.Bind(v)
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load(v)
			if err != nil {
				return err
			}
			return run(cmd.Context(), cfg)
		},
	}
	cmd.AddCommand(newVersionCmd(), newCompletionCmd())
	return cmd
}

// run wires the components (API.md §1/§4/§8) and serves until ctx is cancelled.
func run(parent context.Context, cfg config.Config) error {
	logger, err := newLogger()
	if err != nil {
		return err
	}
	defer func() { _ = logger.Sync() }()
	log := logger.Sugar()

	wsOrigin, err := mcpsrv.WSOrigin(cfg.PublicOrigin)
	if err != nil {
		return err
	}
	set, err := callers.Parse(cfg.MCPClients, cfg.MCPHosts, cfg.MCPAgents)
	if err != nil {
		return err
	}
	if cfg.MCPClients == "" && cfg.MCPAgents == "" {
		return errors.New("AOS_DESKTOP_MCP_CLIENTS or AOS_DESKTOP_MCP_AGENTS is required (<name>:<sha256 of token>,…)")
	}
	browsers, err := browser.Parse(cfg.Browsers)
	if err != nil {
		return err
	}
	for _, name := range set.Names(callers.Agent) {
		if browsers.ByAgent(name) == nil {
			return fmt.Errorf("AOS_DESKTOP_BROWSERS has no browser for agent %q", name)
		}
	}
	if cfg.MCPHosts == "" {
		log.Warnw("AOS_DESKTOP_MCP_HOSTS is empty: no MCP Apps host can render the console")
	}
	if !consoleDirOK(cfg.ConsoleDir) {
		return errors.New("AOS_DESKTOP_CONSOLE_DIR must hold the built console (index.html)")
	}
	server.SetVersion(version)

	tickets := ticket.New()
	dirs := splitList(cfg.Workspaces)
	if cfg.MCPClients == "" { // agents only: nobody can open a guest desktop
		dirs = nil
	}
	if cfg.PoolSize > 0 && cfg.PoolSize < len(dirs) {
		log.Infow("pool size caps the configured workspaces", "pool_size", cfg.PoolSize, "configured", len(dirs))
		dirs = dirs[:cfg.PoolSize]
	}
	p := pool.New(dirs)
	// Boot: reset every workspace before offering it (a lease held by a dead recorder is otherwise
	// invisible: its browser keeps running inside a workspace this process would call free).
	if n := p.Prime(30*time.Second, log.Warnw); n != len(p.IDs()) {
		log.Warnw("workspaces broken at boot", "usable", n, "configured", len(p.IDs()))
	}
	registry := conn.NewRegistry(p, func(ref, connID string) conn.Recording {
		// rfb.sock is resolved when the lease exists; the recorder is created per connection and
		// re-pointed at its lease's socket by the registry below.
		r := recording.NewLeaseRecorder(cfg, "", ref, connID, log)
		r.Exporter = Exporter
		return r
	}, time.Duration(cfg.IdleMinutes)*time.Minute)
	registry.BindFrames = func(rec conn.Recording, rfbSock string) {
		if r, ok := rec.(*recording.Recorder); ok {
			r.SetFrameSource(recording.NewFrameSource(rfbSock))
		}
	}

	// Crash recovery: finalize sessions a previous run left open (retention then counts from start).
	if n, err := recording.NewLeaseRecorder(cfg, "", "", "", log).RecoverOrphansWith(Exporter); err != nil {
		log.Warnw("orphan recovery failed", "error", err)
	} else if n > 0 {
		log.Infow("orphan recovery finalized sessions", "count", n)
	}

	srv := server.New(server.Options{Browsers: browsers}, tickets, registry, p, log)
	mcpHandler := mcpsrv.Handler(mcpsrv.Options{Callers: set, Registry: registry, Tickets: tickets, Browsers: browsers,
		WSOrigin: wsOrigin, Version: version, Log: log,
		Console:   consoleLoader(cfg.ConsoleDir, consoleFlags{RetentionDays: cfg.RetentionDays}),
		FreeBytes: func() (uint64, error) { return freeBytes(cfg.RecordingsDir) }})

	ctx, stop := signal.NotifyContext(parent, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Sweepers: lifetimes every 15 s; retention hourly (§8, from recording end).
	go func() {
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				registry.Sweep()
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				if n, err := recording.PurgeExpired(cfg.RecordingsDir, time.Duration(cfg.RetentionDays)*24*time.Hour, time.Now()); err != nil {
					log.Warnw("retention purge failed", "error", err)
				} else if n > 0 {
					log.Infow("retention purged recordings", "count", n)
				}
			case <-ctx.Done():
				return
			}
		}
	}()

	newSrv := func(addr string, h http.Handler) *http.Server {
		return &http.Server{Addr: addr, Handler: h, BaseContext: func(_ net.Listener) context.Context { return ctx },
			ReadHeaderTimeout: 10 * time.Second}
	}
	for _, a := range []string{cfg.Addr(), cfg.MCPAddr()} {
		if !strings.HasPrefix(a, "127.0.0.1:") {
			return errors.New("recorder binds 127.0.0.1 only (§11)")
		}
	}
	log.Infow("aos-recorder starting", "addr", cfg.Addr(), "mcp_addr", cfg.MCPAddr(), "callers", set.Len(),
		"workspaces", len(p.IDs()), "browsers", len(browsers))
	return runServers(ctx, log, newSrv(cfg.Addr(), srv.Handler()), newSrv(cfg.MCPAddr(), mcpHandler))
}

func splitList(s string) []string {
	var out []string
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

func consoleDirOK(dir string) bool {
	st, err := os.Stat(filepath.Join(dir, "index.html"))
	return err == nil && !st.IsDir()
}
