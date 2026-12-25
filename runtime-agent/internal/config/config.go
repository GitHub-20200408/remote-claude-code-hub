package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Agent        AgentConfig        `yaml:"agent"`
	ControlPlane ControlPlaneConfig `yaml:"control_plane"`
	Security     SecurityConfig     `yaml:"security"`
	Runtime      RuntimeConfig      `yaml:"runtime"`
	Workspace    WorkspaceConfig    `yaml:"workspace"`
	Session      SessionConfig      `yaml:"session"`
	Log          LogConfig          `yaml:"log"`
}

type AgentConfig struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
}

type ControlPlaneConfig struct {
	URL           string `yaml:"url"`
	AllowInsecure bool   `yaml:"allow_insecure"`
}

type SecurityConfig struct {
	TokenFile string `yaml:"token_file"`
}

type RuntimeConfig struct {
	DataDir string `yaml:"data_dir"`
	LogDir  string `yaml:"log_dir"`
}

type WorkspaceConfig struct {
	AllowedDirectories []string `yaml:"allowed_directories"`
}

type SessionConfig struct {
	MaxSessions int               `yaml:"max_sessions"`
	Command     string            `yaml:"command"`
	Args        []string          `yaml:"args"`
	Environment map[string]string `yaml:"environment"`
}

type LogConfig struct {
	Level string `yaml:"level"`
}

func Default() Config {
	return Config{
		Agent: AgentConfig{ID: "agent-local", Name: "local-development"},
		Runtime: RuntimeConfig{
			DataDir: "./data",
			LogDir:  "./logs",
		},
		Session: SessionConfig{MaxSessions: 5, Command: "claude", Args: []string{}, Environment: map[string]string{}},
		Log:     LogConfig{Level: "info"},
	}
}

func Load(path string) (Config, error) {
	cfg := Default()
	if path == "" {
		return cfg, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}

	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil && !errors.Is(err, io.EOF) {
		return Config{}, fmt.Errorf("decode config: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func reservedSessionArg(arg string) bool {
	for _, option := range []string{"--session-id", "--resume", "--continue", "--fork-session", "-c", "-r", "--print", "-p", "--input-format", "--output-format", "--replay-user-messages"} {
		if arg == option || strings.HasPrefix(arg, option+"=") {
			return true
		}
	}
	return false
}

func (c Config) Validate() error {
	if c.Agent.ID == "" {
		return fmt.Errorf("agent.id is required")
	}
	if c.Agent.Name == "" {
		return fmt.Errorf("agent.name is required")
	}
	if c.ControlPlane.URL != "" {
		parsed, err := url.Parse(c.ControlPlane.URL)
		validScheme := parsed != nil && (parsed.Scheme == "wss" || (c.ControlPlane.AllowInsecure && parsed.Scheme == "ws"))
		if err != nil || !validScheme || parsed.Host == "" {
			return fmt.Errorf("control_plane.url must be an absolute wss URL, or ws with explicit allow_insecure")
		}
		if c.Security.TokenFile == "" {
			return fmt.Errorf("security.token_file is required when control_plane.url is configured")
		}
	}
	if c.Runtime.DataDir == "" || c.Runtime.LogDir == "" {
		return fmt.Errorf("runtime data_dir and log_dir are required")
	}
	if c.Session.MaxSessions <= 0 {
		return fmt.Errorf("session.max_sessions must be positive")
	}
	if c.Session.Command == "" {
		return fmt.Errorf("session.command is required")
	}
	for _, arg := range c.Session.Args {
		if reservedSessionArg(arg) {
			return fmt.Errorf("session.args contains reserved Claude session option %q", arg)
		}
	}
	switch c.Log.Level {
	case "debug", "info", "warn", "error":
		return nil
	default:
		return fmt.Errorf("unsupported log.level %q", c.Log.Level)
	}
}
