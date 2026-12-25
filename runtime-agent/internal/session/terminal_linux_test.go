//go:build linux

package session

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/remote-claude-code-hub/runtime-agent/internal/process"
	"github.com/remote-claude-code-hub/runtime-agent/internal/storage"
	"github.com/remote-claude-code-hub/runtime-agent/internal/terminal"
)

type terminalEvents struct {
	output chan terminal.Frame
}

func (e *terminalEvents) SendSessionEvent(string, any) error {
	return nil
}

func (e *terminalEvents) SendTerminalOutput(sessionID string, sequence uint64, payload []byte) error {
	encoded, err := terminal.EncodeFrame(terminal.Frame{Type: terminal.FrameOutput, SessionID: sessionID, Sequence: sequence, Payload: payload})
	if err != nil {
		return err
	}
	frame, _ := terminal.DecodeFrame(encoded)
	e.output <- frame
	return nil
}

func TestTmuxTerminalLifecycleAndManagerRestart(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	socket := fmt.Sprintf("rcch-session-test-%d", os.Getpid())
	t.Cleanup(func() { _ = exec.Command("tmux", "-L", socket, "kill-server").Run() })
	database, err := storage.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	store := NewStore(database)
	manager, terminalManager, events := newTmuxSessionManager(t, store, socket)
	ctx := context.Background()
	if _, err := manager.Create(ctx, "request-1", CreatePayload{SessionID: "session-1", WorkingDirectory: t.TempDir(), Command: "claude"}); err != nil {
		t.Fatal(err)
	}
	attached, err := manager.AttachTerminal(terminal.AttachPayload{SessionID: "session-1", Cols: 80, Rows: 24})
	if err != nil || !attached.Response.Reset {
		t.Fatalf("attach = %+v, %v", attached, err)
	}
	readTerminalUntil(t, events.output, "READY")
	if err := manager.InputTerminal("session-1", []byte("emit:before-restart\n")); err != nil {
		t.Fatal(err)
	}
	readTerminalUntil(t, events.output, "EVENT:before-restart")
	if err := manager.ResizeTerminal(terminal.ResizePayload{SessionID: "session-1", Cols: 100, Rows: 40}); err != nil {
		t.Fatal(err)
	}
	if err := manager.InputTerminal("session-1", []byte("size\n")); err != nil {
		t.Fatal(err)
	}
	readTerminalUntil(t, events.output, "SIZE:40 100")
	if err := terminalManager.Close("session-1"); err != nil {
		t.Fatal(err)
	}

	restarted, _, restartedEvents := newTmuxSessionManager(t, store, socket)
	reattached, err := restarted.AttachTerminal(terminal.AttachPayload{SessionID: "session-1", AfterSequence: 99, Cols: 100, Rows: 40})
	if err != nil || !reattached.Response.Reset {
		t.Fatalf("reattach after manager restart = %+v, %v", reattached, err)
	}
	readTerminalUntil(t, restartedEvents.output, "READY")
	if err := restarted.InputTerminal("session-1", []byte("emit:after-restart\n")); err != nil {
		t.Fatal(err)
	}
	readTerminalUntil(t, restartedEvents.output, "EVENT:after-restart")
	restarted.Close()
	if output, err := exec.Command("tmux", "-L", socket, "has-session", "-t", "rcch-session-1").CombinedOutput(); err != nil {
		t.Fatalf("Manager Close destroyed the Terminal tmux session: %v: %s", err, output)
	}
	stopCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if _, err := restarted.Stop(stopCtx, "stop-1", StopPayload{SessionID: "session-1"}); err != nil {
		t.Fatal(err)
	}
	if exec.Command("tmux", "-L", socket, "has-session", "-t", "rcch-session-1").Run() == nil {
		t.Fatal("tmux session remained after stop")
	}
}

func TestLateProcessExitDoesNotCloseReplacementTerminal(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	socket := fmt.Sprintf("rcch-session-stale-exit-%d-%d", os.Getpid(), time.Now().UnixNano())
	t.Cleanup(func() { _ = exec.Command("tmux", "-L", socket, "kill-server").Run() })
	const sessionID = "stale-exit"
	output, err := exec.Command("tmux", "-L", socket, "new-session", "-d", "-s", "rcch-"+sessionID, "exec sleep 60").CombinedOutput()
	if err != nil {
		t.Fatalf("start replacement tmux session: %v: %s", err, output)
	}

	database, err := storage.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	store := NewStore(database)
	processes := process.NewManager(
		os.Args[0], []string{"-test.run=TestHelperProcess"}, []string{"REMOTE_CLAUDE_TEST_HELPER=1"},
	)
	oldProcess, err := processes.Start(sessionID, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	stopped, err := processes.Stop(sessionID)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the old process")
	}

	terminals := terminal.NewManager(socket)
	if _, err := terminals.Attach(terminal.AttachPayload{SessionID: sessionID, Cols: 80, Rows: 24}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = terminals.Close(sessionID) })
	manager := NewManager(store, nil, "claude", 1)
	manager.SetTerminalManager(terminals)
	events := &managerEvents{}
	manager.SetEventSink(events)
	now := time.Now().UTC()
	if err := store.Create(Session{
		ID: sessionID, State: StateRunning, WorkingDirectory: t.TempDir(), ClaudeSessionID: "11111111-1111-4111-8111-111111111111",
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	replacementPID := oldProcess.PID + 1
	if err := store.UpdateState(sessionID, StateRunning, &replacementPID, nil); err != nil {
		t.Fatal(err)
	}

	manager.waitForExit(sessionID, oldProcess)

	if err := manager.InputTerminal(sessionID, []byte("still-open\n")); err != nil {
		t.Fatalf("late exit closed the replacement terminal: %v", err)
	}
	current, err := store.Get(sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if current.State != StateRunning || current.ProcessID == nil || *current.ProcessID != replacementPID {
		t.Fatalf("late exit changed the replacement state: %+v", current)
	}
	for _, event := range events.snapshot() {
		if event.messageType == "session.exited" {
			t.Fatalf("late exit emitted an exit event for the replacement: %+v", event.payload)
		}
	}
}

func TestTerminalHelperProcess(t *testing.T) {
	if os.Getenv("REMOTE_CLAUDE_TERMINAL_HELPER") != "1" {
		return
	}
	fmt.Println("READY")
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		switch command := scanner.Text(); {
		case command == "size":
			cmd := exec.Command("stty", "size")
			cmd.Stdin = os.Stdin
			output, err := cmd.Output()
			if err != nil {
				os.Exit(2)
			}
			fields := strings.Fields(string(output))
			fmt.Printf("SIZE:%s %s\n", fields[0], fields[1])
		case strings.HasPrefix(command, "emit:"):
			fmt.Printf("EVENT:%s\n", strings.TrimPrefix(command, "emit:"))
		default:
			os.Exit(2)
		}
	}
	os.Exit(0)
}

func newTmuxSessionManager(t *testing.T, store *Store, socket string) (*Manager, *terminal.Manager, *terminalEvents) {
	processes := process.NewTmuxManager(
		os.Args[0], []string{"-test.run=TestTerminalHelperProcess", "--"}, []string{"REMOTE_CLAUDE_TERMINAL_HELPER=1"}, socket,
	)
	terminals := terminal.NewManager(socket)
	manager := newTestManager(t, store, processes, "claude", 5)
	manager.SetTerminalManager(terminals)
	events := &terminalEvents{output: make(chan terminal.Frame, 256)}
	manager.SetEventSink(events)
	manager.SetTerminalEventSink(events)
	return manager, terminals, events
}

func readTerminalUntil(t *testing.T, output <-chan terminal.Frame, token string) {
	t.Helper()
	var received strings.Builder
	deadline := time.After(5 * time.Second)
	for !strings.Contains(received.String(), token) {
		select {
		case frame := <-output:
			received.Write(frame.Payload)
		case <-deadline:
			t.Fatalf("terminal output did not contain %q: %q", token, received.String())
		}
	}
}
