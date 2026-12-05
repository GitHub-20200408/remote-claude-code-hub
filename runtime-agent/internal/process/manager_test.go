package process

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestManagerAttachReturnsNotFound(t *testing.T) {
	manager := NewManager("", nil, nil)
	started, err := manager.Attach("session")
	if started != nil {
		t.Fatalf("Attach returned a process: %#v", started)
	}
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Attach error = %v, want ErrNotFound", err)
	}
}

func TestManagerStartAppendsExtraArgs(t *testing.T) {
	workingDirectory := t.TempDir()
	output := filepath.Join(workingDirectory, "args")
	manager := NewManager(os.Args[0], []string{"-test.run=TestProcessStartHelper", "--"}, []string{"REMOTE_CLAUDE_PROCESS_ARGS=" + output})
	started, err := manager.Start("session", workingDirectory, []string{"--session-id", "11111111-1111-4111-8111-111111111111"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("process start helper did not exit")
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	want := "-test.run=TestProcessStartHelper\n--\n--session-id\n11111111-1111-4111-8111-111111111111"
	if string(data) != want {
		t.Fatalf("process arguments = %q, want %q", data, want)
	}
}

func TestProcessStartHelper(t *testing.T) {
	output := os.Getenv("REMOTE_CLAUDE_PROCESS_ARGS")
	if output == "" {
		return
	}
	if err := os.WriteFile(output, []byte(strings.Join(os.Args[1:], "\n")), 0o600); err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}
