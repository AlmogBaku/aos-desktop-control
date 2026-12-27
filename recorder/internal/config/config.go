// Package config defines the aos-recorder runtime configuration. It is loaded
// exclusively from AOS_DESKTOP_* environment variables (API.md §8); no .env
// files, no config files, no CLI flags beyond --help and subcommands.
package config

import (
	"fmt"

	"github.com/go-viper/mapstructure/v2"
	"github.com/spf13/viper"
)

// Config is the aos-recorder runtime configuration. All fields are populated
// from AOS_DESKTOP_* environment variables (API.md §8).
type Config struct {
	// Port is the public listener's bind port (127.0.0.1:<Port>, behind the ingress): only
	// /desktop/ws and /desktop/healthz.
	Port int `mapstructure:"port"`
	// MCPPort is the MCP listener's bind port (127.0.0.1:<MCPPort>/mcp); never exposed by ingress.
	MCPPort int `mapstructure:"mcp_port"`
	// MCPClients / MCPHosts are "<name>:<sha256(token)>,…" (M1): interviewer profiles (name =
	// agentId) and MCP Apps hosts. Only hashes live here.
	MCPClients string `mapstructure:"mcp_clients"`
	MCPHosts   string `mapstructure:"mcp_hosts"`
	// MCPAgents are the agents with a browser of their own, same form; Browsers maps each to the dir
	// that holds its browser.sock: "<agent>=<dir>,…".
	MCPAgents string `mapstructure:"mcp_agents"`
	Browsers  string `mapstructure:"browsers"`
	// PublicOrigin is the ingress origin (https://desktop.<guest-host>); its ws form is the
	// console's only connectDomain (M4). http:// only for loopback/localhost.
	PublicOrigin string `mapstructure:"public_origin"`

	// WorkspaceAddr is the workspace's RFB endpoint. When it starts with "/"
	// it is treated as a Unix socket path (e.g. /run/aos/rfb.sock); otherwise
	// it is a TCP host:port.
	WorkspaceAddr string `mapstructure:"workspace_addr"`

	// RecordingsDir is where recordings/<session>/ trees are written (0750).
	RecordingsDir string `mapstructure:"recordings_dir"`

	// FallbackWidth/Height are used when a live frame grab fails at Start.
	FallbackWidth  int `mapstructure:"fallback_width"`
	FallbackHeight int `mapstructure:"fallback_height"`

	// Workspaces is the comma-separated list of per-workspace shared volume dirs (each holds
	// rfb.sock + workspace.sock). It replaces the single WorkspaceAddr (D7 pool).
	Workspaces string `mapstructure:"workspaces"`
	// ConsoleDir holds the built single-file console (index.html), served as ui://desktop/console.
	ConsoleDir string `mapstructure:"console_dir"`

	PoolSize      int `mapstructure:"pool_size"`
	IdleMinutes   int `mapstructure:"idle_minutes"`
	RetentionDays int `mapstructure:"retention_days"`
}

// Defaults returns the built-in configuration defaults.
func Defaults() Config {
	return Config{
		Port:           18090,
		MCPPort:        18091,
		WorkspaceAddr:  "/run/aos/rfb.sock",
		RecordingsDir:  "/var/lib/aos-desktop/recordings",
		FallbackWidth:  1366,
		FallbackHeight: 768,
		Workspaces:     "/var/lib/aos-desktop/ws/1,/var/lib/aos-desktop/ws/2",
		PoolSize:       2,
		IdleMinutes:    30,
		RetentionDays:  14,
	}
}

// envBindings maps each config key to the AOS_DESKTOP_* environment variable.
var envBindings = map[string]string{
	"port":            "AOS_DESKTOP_PORT",
	"workspace_addr":  "AOS_DESKTOP_WORKSPACE_ADDR",
	"recordings_dir":  "AOS_DESKTOP_RECORDINGS_DIR",
	"fallback_width":  "AOS_DESKTOP_WIDTH",
	"fallback_height": "AOS_DESKTOP_HEIGHT",
	"workspaces":      "AOS_DESKTOP_WORKSPACES",
	"console_dir":     "AOS_DESKTOP_CONSOLE_DIR",
	"mcp_port":        "AOS_DESKTOP_MCP_PORT",
	"mcp_clients":     "AOS_DESKTOP_MCP_CLIENTS",
	"mcp_hosts":       "AOS_DESKTOP_MCP_HOSTS",
	"mcp_agents":      "AOS_DESKTOP_MCP_AGENTS",
	"browsers":        "AOS_DESKTOP_BROWSERS",
	"public_origin":   "AOS_DESKTOP_PUBLIC_ORIGIN",
	"pool_size":       "AOS_DESKTOP_POOL_SIZE",
	"idle_minutes":    "AOS_DESKTOP_IDLE_MINUTES",
	"retention_days":  "AOS_DESKTOP_RETENTION_DAYS",
}

// Bind registers defaults and per-key environment bindings on v. Call once
// before Load. There is no config file support; no .env loading.
func Bind(v *viper.Viper) error {
	def := Defaults()
	v.SetDefault("port", def.Port)
	v.SetDefault("workspace_addr", def.WorkspaceAddr)
	v.SetDefault("recordings_dir", def.RecordingsDir)
	v.SetDefault("fallback_width", def.FallbackWidth)
	v.SetDefault("fallback_height", def.FallbackHeight)
	v.SetDefault("mcp_port", def.MCPPort)
	v.SetDefault("workspaces", def.Workspaces)
	v.SetDefault("pool_size", def.PoolSize)
	v.SetDefault("idle_minutes", def.IdleMinutes)
	v.SetDefault("retention_days", def.RetentionDays)

	for key, env := range envBindings {
		if err := v.BindEnv(key, env); err != nil {
			return fmt.Errorf("bind env %s: %w", key, err)
		}
	}
	return nil
}

// Load resolves the configuration from v into a Config and validates it.
func Load(v *viper.Viper) (Config, error) {
	var cfg Config
	if err := v.Unmarshal(&cfg, viper.DecodeHook(
		mapstructure.ComposeDecodeHookFunc(
			mapstructure.StringToTimeDurationHookFunc(),
		),
	)); err != nil {
		return Config{}, fmt.Errorf("unmarshal config: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Validate rejects configurations that would fail confusingly at runtime.
func (c Config) Validate() error {
	if c.FallbackWidth <= 0 || c.FallbackHeight <= 0 {
		return fmt.Errorf("fallback geometry must be positive, got %dx%d", c.FallbackWidth, c.FallbackHeight)
	}
	if c.Port <= 0 || c.Port > 65535 {
		return fmt.Errorf("AOS_DESKTOP_PORT must be 1-65535, got %d", c.Port)
	}
	if c.MCPPort <= 0 || c.MCPPort > 65535 || c.MCPPort == c.Port {
		return fmt.Errorf("AOS_DESKTOP_MCP_PORT must be 1-65535 and differ from AOS_DESKTOP_PORT, got %d", c.MCPPort)
	}
	return nil
}

// Addr is the public listener's bind address; MCPAddr the MCP listener's.
func (c Config) Addr() string    { return fmt.Sprintf("127.0.0.1:%d", c.Port) }
func (c Config) MCPAddr() string { return fmt.Sprintf("127.0.0.1:%d", c.MCPPort) }
