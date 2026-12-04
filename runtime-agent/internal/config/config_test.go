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
