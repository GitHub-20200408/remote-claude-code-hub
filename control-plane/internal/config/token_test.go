package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadToken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent-token")
	if err := os.WriteFile(path, []byte("  secret-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	token, err := LoadToken(path)
	if err != nil || token != "secret-token" {
		t.Fatalf("LoadToken() = %q, %v", token, err)
	}
}

func TestLoadTokenRejectsEmptyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent-token")
	if err := os.WriteFile(path, []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadToken(path); err == nil {
		t.Fatal("LoadToken() accepted an empty token")
	}
}
