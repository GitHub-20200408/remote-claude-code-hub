package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Agent.ID != "agent-local" || cfg.Session.MaxSessions != 5 {
		t.Fatalf("Load() returned unexpected defaults: %+v", cfg)
	}
}

func TestLoadFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	data := []byte("agent:\n  id: agent-test\n  name: test-host\ncontrol_plane:\n  url: wss://hub.example.com/ws/agent\nsecurity:\n  token_file: /tmp/agent-token\n")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Agent.ID != "agent-test" || cfg.ControlPlane.URL != "wss://hub.example.com/ws/agent" {
		t.Fatalf("Load() returned unexpected config: %+v", cfg)
	}
}

func TestLoadProductionTemplate(t *testing.T) {
	cfg, err := Load(filepath.Join("..", "..", "..", "deploy", "config", "runtime-agent.yaml"))
	if err != nil {
		t.Fatalf("Load() production template error = %v", err)
	}
	if cfg.ControlPlane.AllowInsecure || !filepath.IsAbs(cfg.Security.TokenFile) || !filepath.IsAbs(cfg.Runtime.DataDir) || len(cfg.Workspace.AllowedDirectories) == 0 {
		t.Fatalf("unsafe production template: %+v", cfg)
	}
}

func TestLoadAllowsExplicitInsecureDevelopmentURL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	data := []byte("control_plane:\n  url: ws://localhost:8080/ws/agent\n  allow_insecure: true\nsecurity:\n  token_file: /tmp/agent-token\n")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err != nil {
		t.Fatalf("Load() rejected explicit development WS: %v", err)
	}
}

func TestLoadRejectsInsecureControlPlaneURL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	data := []byte("control_plane:\n  url: ws://localhost:8080/ws/agent\n")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := Load(path); err == nil {
		t.Fatal("Load() accepted a non-WSS URL")
	}
}

func TestValidateRejectsReservedSessionArgs(t *testing.T) {
	reserved := []string{
		"--session-id", "--session-id=11111111-1111-4111-8111-111111111111",
		"--resume", "--resume=11111111-1111-4111-8111-111111111111",
		"--continue", "--continue=true", "--fork-session", "--fork-session=true",
		"-c", "-c=true", "-r", "-r=11111111-1111-4111-8111-111111111111",
		"--print", "--print=true", "-p", "--input-format", "--input-format=stream-json",
		"--output-format", "--output-format=stream-json", "--replay-user-messages", "--replay-user-messages=true",
	}
	for _, arg := range reserved {
		t.Run(arg, func(t *testing.T) {
			cfg := Default()
			cfg.Session.Args = []string{arg}
			if err := cfg.Validate(); err == nil {
				t.Fatalf("Validate() accepted reserved session argument %q", arg)
			}
		})
	}
}

func TestValidateAllowsNonConflictingSessionArgs(t *testing.T) {
	cfg := Default()
	cfg.Session.Args = []string{"--resume-safe", "-random", "--verbose"}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() rejected non-conflicting arguments: %v", err)
	}
}
