// Package config reads the program's settings from AOS_DESKTOP_* environment variables.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/docker/go-units"
	"github.com/go-viper/mapstructure/v2"
	"github.com/spf13/viper"
	"go.uber.org/zap/zapcore"
)

const prefix = "AOS_DESKTOP_"

// Config holds every setting. A field's variable is AOS_DESKTOP_ and its key in capitals.
type Config struct {
	Port    int `mapstructure:"port" default:"18090"`     // the live view and /healthz, on 127.0.0.1
	MCPPort int `mapstructure:"mcp_port" default:"18091"` // /mcp, on 127.0.0.1

	// Who may call, as <name>:<sha256 of the key>,…
	MCPClients string `mapstructure:"mcp_clients"` // interviewers: they open a guest's desktop
	MCPAgents  string `mapstructure:"mcp_agents"`  // agents: they use browsers of their own
	MCPHosts   string `mapstructure:"mcp_hosts"`   // chats: they show the view to a person

	MaxMachines   int           `mapstructure:"max_machines" default:"10"`
	IdleTimeout   time.Duration `mapstructure:"idle_timeout" default:"15m"`
	ResumeTTL     time.Duration `mapstructure:"resume_ttl" default:"168h"`
	MachineImage  string        `mapstructure:"machine_image" default:"aos-desktop-control-machine:latest"`
	MachineMemory string        `mapstructure:"machine_memory" default:"3g"`
	MachineCPUs   float64       `mapstructure:"machine_cpus" default:"2"`
	Features      []string      `mapstructure:"features" default:"sound,clipboard,files,printing,microphone,camera"`

	PublicURL string `mapstructure:"public_url"` // where a person's browser reaches the live view

	Retention    time.Duration `mapstructure:"retention" default:"336h"` // of pictures and audio; the text stays
	VoiceURL     string        `mapstructure:"voice_url" default:"https://api.openai.com/v1/audio/transcriptions"`
	VoiceModel   string        `mapstructure:"voice_model" default:"gpt-4o-mini-transcribe"`
	VoiceKeyFile string        `mapstructure:"voice_key_file"` // empty: recordings have no voice

	RecordingsDir string `mapstructure:"recordings_dir" default:"/var/lib/aos-desktop-control/recordings"`
	StateDir      string `mapstructure:"state_dir" default:"/var/lib/aos-desktop-control/state"` // names and saved logins
	ConsoleDir    string `mapstructure:"console_dir" default:"/usr/share/aos-desktop-control/console"`

	LogLevel string `mapstructure:"log_level" default:"info"`

	// MemoryBytes is MachineMemory as a number.
	MemoryBytes int64 `mapstructure:"-"`
}

var features = []string{"sound", "clipboard", "files", "printing", "microphone", "camera"}

// Bind tells v each setting's default and variable.
func Bind(v *viper.Viper) error {
	for _, f := range reflect.VisibleFields(reflect.TypeFor[Config]()) {
		key := f.Tag.Get("mapstructure")
		if key == "-" {
			continue
		}
		v.SetDefault(key, f.Tag.Get("default"))
		if err := v.BindEnv(key, prefix+strings.ToUpper(key)); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
	}
	return nil
}

// Load reads and checks the settings. An error names the variable to fix.
func Load(v *viper.Viper) (Config, error) {
	var c Config
	hooks := mapstructure.ComposeDecodeHookFunc(mapstructure.StringToTimeDurationHookFunc(), mapstructure.StringToSliceHookFunc(","))
	if err := v.Unmarshal(&c, viper.DecodeHook(hooks)); err != nil {
		return c, fmt.Errorf("the %s* settings: %w", prefix, err)
	}
	return c, c.check()
}

func (c *Config) check() error {
	bad := func(key, format string, args ...any) error {
		return fmt.Errorf("%s%s: %s", prefix, key, fmt.Sprintf(format, args...))
	}
	var errs []error
	fail := func(key, format string, args ...any) { errs = append(errs, bad(key, format, args...)) }

	port := func(key string, n int) {
		if n < 1 || n > 65535 {
			fail(key, "must be 1 to 65535, not %d", n)
		}
	}
	port("PORT", c.Port)
	port("MCP_PORT", c.MCPPort)
	if c.Port == c.MCPPort {
		fail("MCP_PORT", "must differ from %sPORT", prefix)
	}
	if c.MCPClients == "" && c.MCPAgents == "" {
		fail("MCP_AGENTS", "nobody can call: set it or %sMCP_CLIENTS", prefix)
	}
	if c.MaxMachines < 1 {
		fail("MAX_MACHINES", "must be 1 or more, not %d", c.MaxMachines)
	}
	for key, d := range map[string]time.Duration{"IDLE_TIMEOUT": c.IdleTimeout, "RESUME_TTL": c.ResumeTTL, "RETENTION": c.Retention} {
		if d < time.Minute {
			fail(key, "must be a time of 1m or more, such as 15m or 168h, not %s", d)
		}
	}
	var err error
	if c.MemoryBytes, err = units.RAMInBytes(c.MachineMemory); err != nil || c.MemoryBytes < units.GiB {
		fail("MACHINE_MEMORY", "must be 1g or more, not %q", c.MachineMemory)
	}
	if c.MachineCPUs <= 0 {
		fail("MACHINE_CPUS", "must be more than 0, not %g", c.MachineCPUs)
	}
	for i, f := range c.Features {
		if c.Features[i] = strings.TrimSpace(f); c.Features[i] != "" && !slices.Contains(features, c.Features[i]) {
			fail("FEATURES", "unknown feature %q; there are %s", f, strings.Join(features, ", "))
		}
	}
	if u, err := url.Parse(c.PublicURL); err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" || u.Path != "" {
		fail("PUBLIC_URL", "must be an address without a path, such as https://desktop.example.com, not %q", c.PublicURL)
	}
	if u, err := url.Parse(c.VoiceURL); err != nil || u.Hostname() == "" {
		fail("VOICE_URL", "must be an address, not %q", c.VoiceURL)
	}
	if c.VoiceKeyFile != "" {
		if _, err := os.ReadFile(c.VoiceKeyFile); err != nil {
			fail("VOICE_KEY_FILE", "cannot be read: %v", err)
		}
	}
	if _, err := os.Stat(filepath.Join(c.ConsoleDir, "index.html")); err != nil {
		fail("CONSOLE_DIR", "must hold the built console: %v", err)
	}
	if _, err := zapcore.ParseLevel(c.LogLevel); err != nil {
		fail("LOG_LEVEL", "must be debug, info, warn or error, not %q", c.LogLevel)
	}
	return errors.Join(errs...)
}
