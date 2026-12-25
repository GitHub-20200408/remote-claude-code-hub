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

func TestManagerExitRemovesProcessBeforeDone(t *testing.T) {
	manager := NewManager(
		os.Args[0], []string{"-test.run=TestProcessLifecycleHelper"}, []string{"REMOTE_CLAUDE_PROCESS_LIFECYCLE=exit"},
	)
	started, err := manager.Start("session", t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}

	manager.mu.Lock()
	waitForExitCode(t, started, 42)
	closedBeforeRemoval := started.isDone()
	manager.mu.Unlock()
	waitForManagerProcess(t, started)
	if closedBeforeRemoval {
		t.Fatal("Done closed while the exited process was still registered")
	}
	if current, ok := manager.Get("session"); ok || current != nil {
		t.Fatalf("Get returned an exited process: %#v", current)
	}
}

func TestManagerRejectsClosedProcess(t *testing.T) {
	t.Run("get", func(t *testing.T) {
		manager := NewManager("", nil, nil)
		closed := &Process{PID: 1, done: make(chan struct{})}
		close(closed.done)
		manager.processes["session"] = closed
		if current, ok := manager.Get("session"); ok || current != nil {
			t.Fatalf("Get returned a closed process: %#v", current)
		}
		if _, ok := manager.processes["session"]; ok {
			t.Fatal("Get retained a closed process")
		}
	})

	t.Run("start", func(t *testing.T) {
		manager := NewManager(
			os.Args[0], []string{"-test.run=TestProcessLifecycleHelper"}, []string{"REMOTE_CLAUDE_PROCESS_LIFECYCLE=block"},
		)
		closed := &Process{PID: 1, done: make(chan struct{})}
		close(closed.done)
		manager.processes["session"] = closed
		started, err := manager.Start("session", t.TempDir(), nil)
		if started == closed {
			t.Fatal("Start reused a closed process")
		}
		if err != nil {
			t.Fatal(err)
		}
		stopped, err := manager.Stop("session")
		if err != nil {
			t.Fatal(err)
		}
		waitForManagerProcess(t, stopped)
	})
}

func TestManagerStartImmediatelyAfterStop(t *testing.T) {
	manager := NewManager(
		os.Args[0], []string{"-test.run=TestProcessLifecycleHelper"}, []string{"REMOTE_CLAUDE_PROCESS_LIFECYCLE=block"},
	)
	first, err := manager.Start("session", t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if started, err := manager.Stop("session"); err == nil {
			waitForManagerProcess(t, started)
		}
	})

	stopped, err := manager.Stop("session")
	if err != nil {
		t.Fatal(err)
	}
	if stopped != first {
		t.Fatal("Stop returned a different process")
	}
	waitForManagerProcess(t, stopped)
	replacement, err := manager.Start("session", t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if replacement == first {
		t.Fatal("Start reused the stopped process")
	}
	select {
	case <-replacement.Done():
		t.Fatal("replacement process exited early")
	default:
	}
	if current, ok := manager.Get("session"); !ok || current != replacement {
		t.Fatal("Get did not return the replacement process")
	}
}

func TestProcessLifecycleHelper(t *testing.T) {
	switch os.Getenv("REMOTE_CLAUDE_PROCESS_LIFECYCLE") {
	case "":
		return
	case "exit":
		os.Exit(42)
	case "block":
		for {
			time.Sleep(time.Second)
		}
	default:
		os.Exit(2)
	}
}

func waitForExitCode(t *testing.T, started *Process, expected int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for started.ExitCode() != expected {
		if time.Now().After(deadline) {
			t.Fatalf("ExitCode = %d, want %d", started.ExitCode(), expected)
		}
		time.Sleep(time.Millisecond)
	}
}

func waitForManagerProcess(t *testing.T, started *Process) {
	t.Helper()
	select {
	case <-started.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for process exit")
	}
}
