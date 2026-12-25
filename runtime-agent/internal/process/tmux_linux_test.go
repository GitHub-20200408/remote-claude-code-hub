//go:build linux

package process

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestTmuxSessionName(t *testing.T) {
	for _, sessionID := range []string{"session", "Session_01", "session-01"} {
		name, err := tmuxSessionName(sessionID)
		if err != nil {
			t.Fatalf("tmuxSessionName(%q): %v", sessionID, err)
		}
		if want := "rcch-" + sessionID; name != want {
			t.Fatalf("tmuxSessionName(%q) = %q, want %q", sessionID, name, want)
		}
	}

	for _, sessionID := range []string{"", "bad/name", "bad name", "bad;name", "bad:name", "é"} {
		if _, err := tmuxSessionName(sessionID); err == nil {
			t.Errorf("tmuxSessionName(%q) unexpectedly succeeded", sessionID)
		}
	}
}

func TestTmuxShellCommandIncludesExtraArgs(t *testing.T) {
	manager := NewTmuxManager(
		"claude", []string{"--model", "a'b"}, []string{"CLAUDE_CONFIG_DIR=/tmp/a b"}, "socket",
	)
	got := manager.shellCommand([]string{"--session-id", "11111111-1111-4111-8111-111111111111"})
	want := `export 'CLAUDE_CONFIG_DIR=/tmp/a b'; exec 'claude' '--model' 'a'\''b' '--session-id' '11111111-1111-4111-8111-111111111111'`
	if got != want {
		t.Fatalf("shellCommand() = %q, want %q", got, want)
	}
}

func TestTmuxManagerExitRemovesProcessBeforeDone(t *testing.T) {
	manager := NewTmuxManager("", nil, nil, "socket")
	started := &Process{PID: 123, done: make(chan struct{})}
	manager.processes["session"] = started

	manager.mu.Lock()
	finished := make(chan struct{})
	go func() {
		manager.finish("session", started, 23)
		close(finished)
	}()
	waitForExitCode(t, started, 23)
	closedBeforeRemoval := started.isDone()
	manager.mu.Unlock()
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for tmux process cleanup")
	}
	if closedBeforeRemoval {
		t.Fatal("Done closed while the exited tmux process was still registered")
	}
	if current, ok := manager.Get("session"); ok || current != nil {
		t.Fatalf("Get returned an exited tmux process: %#v", current)
	}
}

func TestTmuxManagerRejectsClosedProcess(t *testing.T) {
	newClosedManager := func() (*TmuxManager, *Process) {
		manager := NewTmuxManager("", nil, nil, newTmuxTestSocket(t))
		closed := &Process{PID: 123, done: make(chan struct{})}
		close(closed.done)
		manager.processes["session"] = closed
		return manager, closed
	}

	t.Run("get", func(t *testing.T) {
		manager, _ := newClosedManager()
		if current, ok := manager.Get("session"); ok || current != nil {
			t.Fatalf("Get returned a closed tmux process: %#v", current)
		}
	})

	t.Run("start", func(t *testing.T) {
		manager, closed := newClosedManager()
		started, err := manager.Start("session", t.TempDir(), nil)
		if started == closed {
			t.Fatal("Start reused a closed tmux process")
		}
		if err == nil {
			if started == nil {
				t.Fatal("Start returned neither a new process nor an error")
			}
			if stopped, stopErr := manager.Stop("session"); stopErr == nil {
				waitForProcess(t, stopped)
			}
		}
	})

	t.Run("attach", func(t *testing.T) {
		manager, closed := newClosedManager()
		started, err := manager.Attach("session")
		if started == closed {
			t.Fatal("Attach reused a closed tmux process")
		}
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("Attach error = %v, want ErrNotFound", err)
		}
	})
}

func TestTmuxManagerIntegration(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}

	t.Run("start and duplicate start", func(t *testing.T) {
		socket := newTmuxTestSocket(t)
		workingDirectory := t.TempDir()
		environmentValue := "value with spaces and ' quote"
		manager := NewTmuxManager(
			"/bin/sh",
			[]string{"-c", `printf '%s' "$RCCH_PROCESS_TEST" > result; exec sleep 60`},
			[]string{"RCCH_PROCESS_TEST=" + environmentValue},
			socket,
		)

		started, err := manager.Start("session_A-1", workingDirectory, nil)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		if started.PID <= 0 {
			t.Fatalf("Start PID = %d, want a positive pane PID", started.PID)
		}
		assertProcessRunning(t, started)
		waitForFileContent(t, filepath.Join(workingDirectory, "result"), environmentValue)

		output, err := manager.run("display-message", "-p", "-t", "rcch-session_A-1", "#{session_name}")
		if err != nil {
			t.Fatalf("query tmux session name: %v", err)
		}
		if output != "rcch-session_A-1" {
			t.Fatalf("tmux session name = %q, want %q", output, "rcch-session_A-1")
		}

		duplicate, err := manager.Start("session_A-1", t.TempDir(), nil)
		if err != nil {
			t.Fatalf("duplicate Start: %v", err)
		}
		if duplicate != started {
			t.Fatal("duplicate Start returned a different Process")
		}
		if _, err := manager.Stop("session_A-1"); err != nil {
			t.Fatalf("Stop: %v", err)
		}
	})

	t.Run("start immediately after stop", func(t *testing.T) {
		socket := newTmuxTestSocket(t)
		manager := NewTmuxManager("/bin/sh", []string{"-c", "exec sleep 60"}, nil, socket)
		first, err := manager.Start("immediate_restart", t.TempDir(), nil)
		if err != nil {
			t.Fatalf("Start first process: %v", err)
		}
		stopped, err := manager.Stop("immediate_restart")
		if err != nil {
			t.Fatalf("Stop first process: %v", err)
		}
		waitForProcess(t, stopped)

		replacement, err := manager.Start("immediate_restart", t.TempDir(), nil)
		if err != nil {
			t.Fatalf("Start replacement: %v", err)
		}
		if replacement == first {
			t.Fatal("Start reused the stopped tmux process")
		}
		assertProcessRunning(t, replacement)
		if current, ok := manager.Get("immediate_restart"); !ok || current != replacement {
			t.Fatal("Get did not return the replacement tmux process")
		}
		stopped, err = manager.Stop("immediate_restart")
		if err != nil {
			t.Fatalf("Stop replacement: %v", err)
		}
		waitForProcess(t, stopped)
	})

	t.Run("attach after manager restart", func(t *testing.T) {
		socket := newTmuxTestSocket(t)
		firstManager := NewTmuxManager("/bin/sh", []string{"-c", "exec sleep 60"}, nil, socket)
		started, err := firstManager.Start("attach_session", t.TempDir(), nil)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}

		restartedManager := NewTmuxManager("/bin/sh", []string{"-c", "exec sleep 60"}, nil, socket)
		attached, err := restartedManager.Attach("attach_session")
		if err != nil {
			t.Fatalf("Attach: %v", err)
		}
		if attached.PID != started.PID {
			t.Fatalf("Attach PID = %d, original PID = %d", attached.PID, started.PID)
		}
		assertProcessRunning(t, attached)
		if got, ok := restartedManager.Get("attach_session"); !ok || got != attached {
			t.Fatal("Get did not return the attached Process")
		}

		if _, err := restartedManager.Stop("attach_session"); err != nil {
			t.Fatalf("Stop attached session: %v", err)
		}
		waitForProcess(t, started)
	})

	t.Run("stop after manager restart without attach", func(t *testing.T) {
		socket := newTmuxTestSocket(t)
		firstManager := NewTmuxManager("/bin/sh", []string{"-c", "exec sleep 60"}, nil, socket)
		started, err := firstManager.Start("orphaned_session", t.TempDir(), nil)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}

		restartedManager := NewTmuxManager("/bin/sh", []string{"-c", "exec sleep 60"}, nil, socket)
		stopped, err := restartedManager.Stop("orphaned_session")
		if err != nil {
			t.Fatalf("Stop orphaned session: %v", err)
		}
		if stopped.PID != started.PID {
			t.Fatalf("Stop PID = %d, original PID = %d", stopped.PID, started.PID)
		}
		waitForProcess(t, started)
		if _, err := restartedManager.Stop("missing_session"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Stop missing session error = %v, want ErrNotFound", err)
		}
	})

	t.Run("stop is isolated", func(t *testing.T) {
		socket := newTmuxTestSocket(t)
		manager := NewTmuxManager("/bin/sh", []string{"-c", "exec sleep 60"}, nil, socket)
		first, err := manager.Start("first_session", t.TempDir(), nil)
		if err != nil {
			t.Fatalf("Start first session: %v", err)
		}
		second, err := manager.Start("second_session", t.TempDir(), nil)
		if err != nil {
			t.Fatalf("Start second session: %v", err)
		}

		stopped, err := manager.Stop("first_session")
		if err != nil {
			t.Fatalf("Stop first session: %v", err)
		}
		if stopped != first {
			t.Fatal("Stop returned a different Process")
		}
		assertProcessRunning(t, second)
		if got, ok := manager.Get("second_session"); !ok || got != second {
			t.Fatal("stopping one session removed the other session")
		}
		if _, err := manager.Stop("second_session"); err != nil {
			t.Fatalf("Stop second session: %v", err)
		}
	})

	t.Run("natural exit", func(t *testing.T) {
		socket := newTmuxTestSocket(t)
		manager := NewTmuxManager("/bin/sh", []string{"-c", "exit 42"}, nil, socket)
		started, err := manager.Start("natural_exit", t.TempDir(), nil)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		waitForProcess(t, started)
		if got := started.ExitCode(); got != 42 {
			t.Fatalf("ExitCode = %d, want 42", got)
		}
		waitForRemoval(t, manager, "natural_exit")
	})

	t.Run("attach missing session", func(t *testing.T) {
		manager := NewTmuxManager("/bin/sh", []string{"-c", "exec sleep 60"}, nil, newTmuxTestSocket(t))
		if _, err := manager.Start("existing_session", t.TempDir(), nil); err != nil {
			t.Fatalf("Start existing session: %v", err)
		}
		defer func() {
			if _, err := manager.Stop("existing_session"); err != nil {
				t.Errorf("Stop existing session: %v", err)
			}
		}()
		if _, err := manager.Attach("missing_session"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Attach error = %v, want ErrNotFound", err)
		}
	})
}

func newTmuxTestSocket(t *testing.T) string {
	t.Helper()
	socket := fmt.Sprintf("rcch-process-test-%d-%d", os.Getpid(), time.Now().UnixNano())
	t.Cleanup(func() {
		_ = exec.Command("tmux", "-L", socket, "kill-server").Run()
	})
	return socket
}

func assertProcessRunning(t *testing.T, started *Process) {
	t.Helper()
	select {
	case <-started.Done():
		t.Fatalf("process exited early with code %d", started.ExitCode())
	default:
	}
}

func waitForProcess(t *testing.T, started *Process) {
	t.Helper()
	select {
	case <-started.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for process exit")
	}
}

func waitForFileContent(t *testing.T, path, expected string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		content, err := os.ReadFile(path)
		if err == nil && string(content) == expected {
			return
		}
		if err != nil && !os.IsNotExist(err) {
			t.Fatalf("read result file: %v", err)
		}
		if time.Now().After(deadline) {
			if err == nil {
				t.Fatalf("file content = %q, want %q", content, expected)
			}
			t.Fatalf("timed out waiting for %s", path)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitForRemoval(t *testing.T, manager *TmuxManager, sessionID string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, ok := manager.Get(sessionID); !ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("process remained in the manager after exit")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
