package connection

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gorilla "github.com/gorilla/websocket"
	"github.com/remote-claude-code-hub/runtime-agent/internal/process"
	"github.com/remote-claude-code-hub/runtime-agent/internal/session"
	"github.com/remote-claude-code-hub/runtime-agent/internal/storage"
	"github.com/remote-claude-code-hub/runtime-agent/internal/workspace"
	"github.com/remote-claude-code-hub/runtime-agent/pkg/logger"
)

func TestConnectionHelperProcess(t *testing.T) {
	if os.Getenv("REMOTE_CLAUDE_CONNECTION_HELPER") != "1" {
		return
	}
	for {
		time.Sleep(time.Second)
	}
}

type connectionSessionRegistry struct {
	store     *session.Store
	processes *process.Manager
}

func (r *connectionSessionRegistry) ActiveSession(processID int, _ string) (string, error) {
	sessions, err := r.store.List()
	if err != nil {
		return "", err
	}
	for _, current := range sessions {
		if current.ProcessID != nil && *current.ProcessID == processID {
			return current.ClaudeSessionID, nil
		}
	}
	return "", fmt.Errorf("no test registry entry for process %d", processID)
}

func TestWebSocketManagerExecutesSessionCommands(t *testing.T) {
	database, err := storage.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	processes := process.NewManager(os.Args[0], []string{"-test.run=TestConnectionHelperProcess", "--"}, []string{"REMOTE_CLAUDE_CONNECTION_HELPER=1"})
	sessions := session.NewManager(session.NewStore(database), processes, "claude", 5)
	validator, err := workspace.NewValidator([]string{os.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	sessions.SetWorkspaceValidator(validator)
	registry := &connectionSessionRegistry{store: session.NewStore(database), processes: processes}
	sessions.SetSessionRegistry(registry)
	commandErrors := make(chan error, 1)
	server := httptest.NewServer(sessionCommandServer(t, commandErrors))
	defer server.Close()
	log, _ := logger.New("debug", &bytes.Buffer{})
	manager := NewWebSocketManager(Config{
		URL: "ws" + strings.TrimPrefix(server.URL, "http"), Token: "test-secret", AgentID: "agent-test",
		AgentVersion: "0.1.0", Hostname: "test-host", OS: "linux", Architecture: "amd64",
		InitialReconnect: 10 * time.Millisecond, MaximumReconnect: 20 * time.Millisecond,
	}, log)
	manager.SetSessionManager(sessions)
	sessions.SetEventSink(manager)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- manager.Run(ctx) }()
	defer func() {
		cancel()
		manager.Close()
	}()

	select {
	case err := <-commandErrors:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("session command flow timed out")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestWebSocketManagerHandlesWorkspaceCommands(t *testing.T) {
	root := t.TempDir()
	allowed := filepath.Join(root, "projects")
	workingDirectory := filepath.Join(allowed, "demo")
	outside := filepath.Join(root, "outside")
	for _, directory := range []string{workingDirectory, outside} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	validator, err := workspace.NewValidator([]string{allowed})
	if err != nil {
		t.Fatal(err)
	}
	commandErrors := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&gorilla.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			commandErrors <- err
			return
		}
		defer conn.Close()
		commandErrors <- runWorkspaceCommandFlow(conn, allowed, workingDirectory, outside)
	}))
	defer server.Close()
	log, _ := logger.New("debug", &bytes.Buffer{})
	manager := NewWebSocketManager(Config{
		URL: "ws" + strings.TrimPrefix(server.URL, "http"), Token: "test-secret", AgentID: "agent-test",
		AgentVersion: "0.1.0", Hostname: "test-host", OS: "linux", Architecture: "amd64",
		InitialReconnect: 10 * time.Millisecond, MaximumReconnect: 20 * time.Millisecond,
	}, log)
	manager.SetWorkspaceManager(validator)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- manager.Run(ctx) }()
	defer func() {
		cancel()
		manager.Close()
	}()

	select {
	case err := <-commandErrors:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("workspace command flow timed out")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func runWorkspaceCommandFlow(conn *gorilla.Conn, allowed, workingDirectory, outside string) error {
	var register envelope
	if err := conn.ReadJSON(&register); err != nil {
		return err
	}
	registered, _ := newEnvelope("agent.registered", register.RequestID, registeredPayload{
		AgentID: "agent-test", Accepted: true, HeartbeatIntervalSeconds: 1,
	})
	if err := conn.WriteJSON(registered); err != nil {
		return err
	}
	list, _ := newEnvelope("workspace.list", "req-workspace-list", struct{}{})
	if err := conn.WriteJSON(list); err != nil {
		return err
	}
	var listed envelope
	if err := conn.ReadJSON(&listed); err != nil {
		return err
	}
	var paths workspaceListResult
	if listed.Type != "workspace.list.result" || listed.RequestID != "req-workspace-list" {
		return fmt.Errorf("unexpected workspace list response %q", listed.Type)
	}
	if err := json.Unmarshal(listed.Payload, &paths); err != nil {
		return err
	}
	if len(paths.Paths) != 1 || paths.Paths[0] != allowed {
		return fmt.Errorf("unexpected workspace list result %+v", paths)
	}
	validate, _ := newEnvelope("workspace.validate", "req-workspace-validate", workspaceValidatePayload{Path: workingDirectory})
	if err := conn.WriteJSON(validate); err != nil {
		return err
	}
	var validated envelope
	if err := conn.ReadJSON(&validated); err != nil {
		return err
	}
	var validation workspaceValidateResult
	if validated.Type != "workspace.validate.result" || validated.RequestID != "req-workspace-validate" {
		return fmt.Errorf("unexpected workspace validation response %q", validated.Type)
	}
	if err := json.Unmarshal(validated.Payload, &validation); err != nil {
		return err
	}
	if !validation.Valid || validation.Path != workingDirectory {
		return fmt.Errorf("unexpected workspace validation result %+v", validation)
	}
	denied, _ := newEnvelope("workspace.validate", "req-workspace-denied", workspaceValidatePayload{Path: outside})
	if err := conn.WriteJSON(denied); err != nil {
		return err
	}
	if err := expectSessionMessage(conn, "error", "req-workspace-denied"); err != nil {
		return err
	}
	return nil
}

func sessionCommandServer(t *testing.T, result chan<- error) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrader := gorilla.Upgrader{}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			result <- err
			return
		}
		defer conn.Close()
		result <- runSessionCommandFlow(conn, t.TempDir())
	})
}

func runSessionCommandFlow(conn *gorilla.Conn, workingDirectory string) error {
	var register envelope
	if err := conn.ReadJSON(&register); err != nil {
		return err
	}
	registered, _ := newEnvelope("agent.registered", register.RequestID, registeredPayload{
		AgentID: "agent-test", Accepted: true, HeartbeatIntervalSeconds: 1,
	})
	if err := conn.WriteJSON(registered); err != nil {
		return err
	}
	var reconciliation envelope
	if err := conn.ReadJSON(&reconciliation); err != nil || reconciliation.Type != "session.list.result" {
		return fmt.Errorf("missing session reconciliation: %w", err)
	}
	create, _ := newEnvelope("session.create", "req-create", session.CreatePayload{
		SessionID: "session-test", WorkingDirectory: workingDirectory, Command: "claude",
	})
	if err := conn.WriteJSON(create); err != nil {
		return err
	}
	if err := expectSessionMessage(conn, "session.create.accepted", "req-create"); err != nil {
		return err
	}
	if err := expectSessionMessage(conn, "session.started", ""); err != nil {
		return err
	}
	stop, _ := newEnvelope("session.stop", "req-stop", session.StopPayload{SessionID: "session-test"})
	if err := conn.WriteJSON(stop); err != nil {
		return err
	}
	if err := expectSessionMessage(conn, "session.stopped", "req-stop"); err != nil {
		return err
	}
	restart, _ := newEnvelope("session.restart", "req-restart", session.StopPayload{SessionID: "session-test"})
	if err := conn.WriteJSON(restart); err != nil {
		return err
	}
	if err := expectSessionMessage(conn, "session.restart.accepted", "req-restart"); err != nil {
		return err
	}
	if err := expectSessionMessage(conn, "session.started", ""); err != nil {
		return err
	}
	deleteCommand, _ := newEnvelope("session.delete", "req-delete", session.DeletePayload{SessionID: "session-test"})
	if err := conn.WriteJSON(deleteCommand); err != nil {
		return err
	}
	return expectSessionMessage(conn, "session.deleted", "req-delete")
}

func expectSessionMessage(conn *gorilla.Conn, expectedType, expectedRequestID string) error {
	var message envelope
	if err := conn.ReadJSON(&message); err != nil {
		return err
	}
	if message.Type != expectedType || message.RequestID != expectedRequestID {
		encoded, _ := json.Marshal(message)
		return fmt.Errorf("unexpected message %s", encoded)
	}
	return nil
}
