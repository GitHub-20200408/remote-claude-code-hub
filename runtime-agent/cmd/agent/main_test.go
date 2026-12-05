package main

import (
	"path/filepath"
	"testing"
)

func TestClaudeConfigDirectoryRejectsRelativeEnvironmentPaths(t *testing.T) {
	for name, environment := range map[string]map[string]string{
		"CLAUDE_CONFIG_DIR": {"CLAUDE_CONFIG_DIR": "relative-claude", "HOME": filepath.Join(t.TempDir(), "home")},
		"configured HOME":   {"HOME": "relative-home"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := claudeConfigDirectory(environment); err == nil {
				t.Fatalf("claudeConfigDirectory() accepted relative environment: %+v", environment)
			}
		})
	}
}

func TestClaudeConfigDirectoryEnvironmentPrecedence(t *testing.T) {
	home := filepath.Join(t.TempDir(), "configured-home")
	configured := filepath.Join(t.TempDir(), "configured-claude")

	t.Run("CLAUDE_CONFIG_DIR takes priority", func(t *testing.T) {
		actual, err := claudeConfigDirectory(map[string]string{"CLAUDE_CONFIG_DIR": configured, "HOME": home})
		if err != nil {
			t.Fatal(err)
		}
		if actual != configured {
			t.Fatalf("claudeConfigDirectory() = %q, want %q", actual, configured)
		}
	})

	t.Run("configured HOME supplies fallback", func(t *testing.T) {
		actual, err := claudeConfigDirectory(map[string]string{"HOME": home})
		if err != nil {
			t.Fatal(err)
		}
		expected := filepath.Join(home, ".claude")
		if actual != expected {
			t.Fatalf("claudeConfigDirectory() = %q, want %q", actual, expected)
		}
	})
}
