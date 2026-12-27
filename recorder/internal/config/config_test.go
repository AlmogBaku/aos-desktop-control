package config

import (
	"strings"
	"testing"

	"github.com/spf13/viper"
)

// newViper returns an isolated viper with bindings registered (never the global).
func newViper(t *testing.T) *viper.Viper {
	t.Helper()
	v := viper.New()
	if err := Bind(v); err != nil {
		t.Fatalf("Bind: %v", err)
	}
	return v
}

func TestLoadDefaults(t *testing.T) {
	v := newViper(t)
	cfg, err := Load(v)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := Defaults()
	if cfg != want {
		t.Fatalf("defaults mismatch:\n got %+v\nwant %+v", cfg, want)
	}
}

func TestEnvOverridesDefault(t *testing.T) {
	t.Setenv("AOS_DESKTOP_WORKSPACE_ADDR", "10.0.0.5:5999")
	t.Setenv("AOS_DESKTOP_PORT", "19090")
	v := newViper(t)
	cfg, err := Load(v)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.WorkspaceAddr != "10.0.0.5:5999" {
		t.Errorf("WorkspaceAddr = %q, want env value", cfg.WorkspaceAddr)
	}
	if cfg.Port != 19090 {
		t.Errorf("Port = %d, want 19090", cfg.Port)
	}
}

func TestFallbackGeometryFromEnv(t *testing.T) {
	t.Setenv("AOS_DESKTOP_WIDTH", "1920")
	t.Setenv("AOS_DESKTOP_HEIGHT", "1080")
	v := newViper(t)
	cfg, err := Load(v)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.FallbackWidth != 1920 || cfg.FallbackHeight != 1080 {
		t.Errorf("fallback geometry = %dx%d, want 1920x1080", cfg.FallbackWidth, cfg.FallbackHeight)
	}
}

func TestValidateRejectsZeroFallback(t *testing.T) {
	cfg := Defaults()
	cfg.FallbackWidth = 0
	if err := cfg.Validate(); err == nil {
		t.Error("Validate should reject zero fallback width")
	}
}

func TestValidateRejectsBadPort(t *testing.T) {
	cfg := Defaults()
	cfg.Port = 0
	if err := cfg.Validate(); err == nil {
		t.Error("Validate should reject port 0")
	}
	cfg.Port = 99999
	if err := cfg.Validate(); err == nil {
		t.Error("Validate should reject port > 65535")
	}
}

func TestValidateRejectsBadMCPPort(t *testing.T) {
	cfg := Defaults()
	cfg.MCPPort = cfg.Port
	if err := cfg.Validate(); err == nil {
		t.Error("Validate should reject the MCP port equal to the public port")
	}
	cfg.MCPPort = 0
	if err := cfg.Validate(); err == nil {
		t.Error("Validate should reject MCP port 0")
	}
}

func TestAddrFormat(t *testing.T) {
	cfg := Defaults()
	cfg.Port = 18090
	if got := cfg.Addr(); got != "127.0.0.1:18090" {
		t.Errorf("Addr() = %q, want 127.0.0.1:18090", got)
	}
}

func TestMCPSettingsFromEnv(t *testing.T) {
	t.Setenv("AOS_DESKTOP_MCP_PORT", "18191")
	t.Setenv("AOS_DESKTOP_MCP_CLIENTS", "int-a:"+strings.Repeat("a", 64))
	t.Setenv("AOS_DESKTOP_MCP_HOSTS", "aos-ui:"+strings.Repeat("b", 64))
	t.Setenv("AOS_DESKTOP_PUBLIC_ORIGIN", "https://desktop.example")
	cfg, err := Load(newViper(t))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.MCPPort != 18191 || cfg.MCPAddr() != "127.0.0.1:18191" || cfg.PublicOrigin != "https://desktop.example" ||
		!strings.HasPrefix(cfg.MCPClients, "int-a:") || !strings.HasPrefix(cfg.MCPHosts, "aos-ui:") {
		t.Errorf("cfg = %+v", cfg)
	}
}
