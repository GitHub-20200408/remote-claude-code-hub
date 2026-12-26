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
	if cfg.Server.Address != ":8080" || cfg.Log.Level != "info" {
		t.Fatalf("Load() returned unexpected defaults: %+v", cfg)
	}
}

func TestLoadFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	data := []byte("server:\n  address: '127.0.0.1:9090'\nlog:\n  level: debug\n")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Server.Address != "127.0.0.1:9090" || cfg.Log.Level != "debug" {
		t.Fatalf("Load() returned unexpected config: %+v", cfg)
	}
	if cfg.Server.ReadHeaderTimeoutSeconds != 5 {
		t.Fatalf("default timeout was not preserved: %+v", cfg.Server)
	}
}

func TestLoadProductionTemplate(t *testing.T) {
	cfg, err := Load(filepath.Join("..", "..", "..", "deploy", "config", "control-plane.yaml"))
	if err != nil {
		t.Fatalf("Load() production template error = %v", err)
	}
	if cfg.Server.Address != "127.0.0.1:8080" || cfg.AgentAuth.TokenFile == cfg.BrowserAuth.TokenFile || !filepath.IsAbs(cfg.Storage.Path) {
		t.Fatalf("unsafe production template: %+v", cfg)
	}
}

func TestLoadRejectsUnknownFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("unknown: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := Load(path); err == nil {
		t.Fatal("Load() accepted an unknown field")
	}
}
