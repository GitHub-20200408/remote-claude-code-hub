package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/remote-claude-code-hub/control-plane/internal/host"
	"github.com/remote-claude-code-hub/control-plane/internal/storage/sqlite"
	"github.com/remote-claude-code-hub/control-plane/internal/workspace"
)

type fakeCommandError string

func (e fakeCommandError) Error() string     { return string(e) }
func (e fakeCommandError) ErrorCode() string { return string(e) }

type fakeGateway struct {
	calls              int
	agentIDs           []string
	requestIDs         []string
	messageTypes       []string
	workingDirectories []string
	validationPaths    []string
	workspaceError     error
	switchError        error
	closed             []string
}

func (g *fakeGateway) SendCommand(_ context.Context, requestID, agentID, messageType, _ string, payload any) (json.RawMessage, error) {
	g.calls++
	g.agentIDs = append(g.agentIDs, agentID)
	g.requestIDs = append(g.requestIDs, requestID)
	g.messageTypes = append(g.messageTypes, messageType)
	switch messageType {
	case "workspace.validate":
		encoded, _ := json.Marshal(payload)
		var request struct {
			Path string `json:"path"`
		}
		_ = json.Unmarshal(encoded, &request)
		g.validationPaths = append(g.validationPaths, request.Path)
		if g.workspaceError != nil {
			return nil, g.workspaceError
		}
		return json.Marshal(map[string]any{"path": request.Path, "valid": true})
	case "session.create":
		request := payload.(createPayload)
		g.workingDirectories = append(g.workingDirectories, request.WorkingDirectory)
		return json.Marshal(createAccepted{SessionID: request.SessionID, Accepted: true})
	case "session.stop":
		request := payload.(map[string]string)
		return json.Marshal(stoppedEvent{SessionID: request["session_id"]})
	case "session.restart":
		request := payload.(map[string]string)
		return json.Marshal(createAccepted{SessionID: request["session_id"], Accepted: true})
	case "session.switch_mode":
		request := payload.(switchModePayload)
		if g.switchError != nil {
			return nil, g.switchError
		}
		processID := 4321
		return json.Marshal(switchModeAccepted{SessionID: request.SessionID, Accepted: true, Mode: request.Mode, State: StateRunning, ProcessID: &processID})
	case "session.delete":
		request := payload.(deletePayload)
		return json.Marshal(deletedResult{SessionID: request.SessionID, Deleted: true, HistoryDeleted: request.DeleteHistory})
	default:
		return nil, nil
	}
}

func TestManagerCreateStopAndHTTPIdempotency(t *testing.T) {
	manager, gateway := newTestManager(t)
	request := CreateRequest{HostID: "agent-test", Name: "Demo", WorkspaceID: "workspace-test"}
	created, err := manager.Create(context.Background(), "request-1", request)
	if err != nil {
		t.Fatal(err)
	}
	if created.HostID != "agent-test" || created.WorkspaceID != "workspace-test" || created.WorkingDirectory != "/data/demo" || created.Mode != ModeTerminal {
		t.Fatalf("workspace was not used to create session: %+v", created)
	}
	if len(gateway.workingDirectories) != 1 || gateway.workingDirectories[0] != "/data/demo" {
		t.Fatalf("session.create working directories = %v", gateway.workingDirectories)
	}
	duplicate, err := manager.Create(context.Background(), "request-1", request)
	if err != nil {
		t.Fatal(err)
	}
	if duplicate.ID != created.ID || gateway.calls != 1 {
		t.Fatalf("duplicate request created another command: %+v", duplicate)
	}
	if err := manager.HandleAgentEvent("other-agent", "session.started", mustJSON(startedEvent{SessionID: created.ID, Mode: ModeTerminal, ProcessID: 9999})); err == nil {
		t.Fatal("cross-host session event was accepted")
	}
	if err := manager.HandleAgentEvent("agent-test", "session.started", mustJSON(startedEvent{SessionID: created.ID, Mode: ModeTerminal, ProcessID: 1234})); err != nil {
		t.Fatal(err)
	}
	running, _ := manager.Get(created.ID)
	if running.State != StateRunning || running.ProcessID == nil || *running.ProcessID != 1234 {
		t.Fatalf("running session = %+v", running)
	}
	stopped, err := manager.Stop(context.Background(), "stop-1", created.ID)
	if err != nil || stopped.State != StateStopped {
		t.Fatalf("Stop() = %+v, %v", stopped, err)
	}
	if len(gateway.agentIDs) != 2 || gateway.agentIDs[1] != "agent-test" {
		t.Fatalf("stop command agent IDs = %v", gateway.agentIDs)
	}
}

func (g *fakeGateway) CloseSession(sessionID, _, _ string) {
	g.closed = append(g.closed, sessionID)
}

func TestManagerRestartAndDelete(t *testing.T) {
	manager, gateway := newTestManager(t)
	manager.SetTerminalGateway(gateway)
	chatGateway := &fakeGateway{}
	manager.SetChatGateway(chatGateway)
	created, err := manager.Create(context.Background(), "request-1", CreateRequest{HostID: "agent-test", Name: "Demo", WorkspaceID: "workspace-test"})
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.HandleAgentEvent("agent-test", "session.started", mustJSON(startedEvent{SessionID: created.ID, Mode: ModeTerminal, ProcessID: 1234})); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Stop(context.Background(), "stop-1", created.ID); err != nil {
		t.Fatal(err)
	}
	restarted, err := manager.Restart(context.Background(), "restart-1", created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if restarted.State != StateCreating || restarted.ProcessID != nil || restarted.ExitCode != nil || restarted.ExitedAt != nil {
		t.Fatalf("restart did not reset process fields: %+v", restarted)
	}
	if len(gateway.validationPaths) != 1 || gateway.validationPaths[0] != "/data/demo" || gateway.messageTypes[2] != "workspace.validate" {
		t.Fatalf("restart validation calls = %v, types = %v", gateway.validationPaths, gateway.messageTypes)
	}
	if err := manager.HandleAgentEvent("agent-test", "session.started", mustJSON(startedEvent{SessionID: created.ID, Mode: ModeTerminal, ProcessID: 5678})); err != nil {
		t.Fatal(err)
	}
	replayed, err := manager.Restart(context.Background(), "restart-1", created.ID)
	if err != nil || replayed.ProcessID == nil || *replayed.ProcessID != 5678 || len(gateway.closed) != 3 {
		t.Fatalf("restart replay = %+v, %v, closes = %v", replayed, err, gateway.closed)
	}
	if err := manager.Delete(context.Background(), "delete-1", created.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Get(created.ID); err == nil {
		t.Fatal("deleted session still exists")
	}
	calls := gateway.calls
	if err := manager.Delete(context.Background(), "delete-1", created.ID, true); err != nil || gateway.calls != calls {
		t.Fatalf("idempotent delete = %v, calls %d -> %d", err, calls, gateway.calls)
	}
	if len(gateway.closed) != 4 {
		t.Fatalf("terminal close calls = %v", gateway.closed)
	}
	for _, closed := range gateway.closed {
		if closed != created.ID {
			t.Fatalf("terminal close calls = %v", gateway.closed)
		}
	}
	if len(chatGateway.closed) != len(gateway.closed) {
		t.Fatalf("chat close calls = %v, terminal close calls = %v", chatGateway.closed, gateway.closed)
	}
	if len(gateway.requestIDs) != 7 || gateway.requestIDs[0] != "request-1" || gateway.requestIDs[1] != "stop-1" || gateway.requestIDs[2] != "" || gateway.requestIDs[3] != "restart-1" || gateway.requestIDs[4] != "" || gateway.requestIDs[5] != "restart-1" || gateway.requestIDs[6] != "delete-1" {
		t.Fatalf("command request IDs = %v", gateway.requestIDs)
	}
	if len(gateway.validationPaths) != 2 {
		t.Fatalf("restart validation paths = %v", gateway.validationPaths)
	}
}

func TestManagerSwitchModePersistsAgentResultAndClosesBothGateways(t *testing.T) {
	manager, gateway := newTestManager(t)
	terminalGateway := &fakeGateway{}
	chatGateway := &fakeGateway{}
	manager.SetTerminalGateway(terminalGateway)
	manager.SetChatGateway(chatGateway)
	created, err := manager.Create(context.Background(), "request-1", CreateRequest{HostID: "agent-test", Name: "Demo", WorkspaceID: "workspace-test"})
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.HandleAgentEvent("agent-test", "session.started", mustJSON(startedEvent{SessionID: created.ID, Mode: ModeTerminal, State: StateRunning, ProcessID: 1234})); err != nil {
		t.Fatal(err)
	}
	switched, err := manager.SwitchMode(context.Background(), "switch-1", created.ID, ModeChat)
	if err != nil {
		t.Fatal(err)
	}
	if switched.Mode != ModeChat || switched.State != StateRunning || switched.ProcessID == nil || *switched.ProcessID != 4321 {
		t.Fatalf("switched session = %+v", switched)
	}
	if len(terminalGateway.closed) != 1 || len(chatGateway.closed) != 1 {
		t.Fatalf("switch closes: terminal=%v chat=%v", terminalGateway.closed, chatGateway.closed)
	}
	calls := gateway.calls
	if _, err := manager.SwitchMode(context.Background(), "switch-1", created.ID, ModeChat); err != nil {
		t.Fatal(err)
	}
	if gateway.calls != calls || len(terminalGateway.closed) != 1 || len(chatGateway.closed) != 1 {
		t.Fatal("same-mode switch was not idempotent")
	}
	switched, err = manager.SwitchMode(context.Background(), "switch-2", created.ID, ModeTerminal)
	if err != nil || switched.Mode != ModeTerminal {
		t.Fatalf("switch back = %+v, err=%v", switched, err)
	}
	if len(terminalGateway.closed) != 2 || len(chatGateway.closed) != 2 {
		t.Fatalf("second switch closes: terminal=%v chat=%v", terminalGateway.closed, chatGateway.closed)
	}
	calls = gateway.calls
	var apiErr *APIError
	if _, err := manager.SwitchMode(context.Background(), "switch-invalid", created.ID, Mode("invalid")); !errors.As(err, &apiErr) || apiErr.Code != "INVALID_REQUEST" {
		t.Fatalf("invalid switch mode error = %v", err)
	}
	if gateway.calls != calls {
		t.Fatal("invalid switch mode sent an agent command")
	}
}

func TestManagerSwitchModeStartFailurePersistsTargetModeFailed(t *testing.T) {
	manager, gateway := newTestManager(t)
	created, err := manager.Create(context.Background(), "request-1", CreateRequest{HostID: "agent-test", Name: "Demo", WorkspaceID: "workspace-test"})
	if err != nil {
		t.Fatal(err)
	}
	gateway.switchError = fakeCommandError("PROCESS_START_FAILED")
	if _, err := manager.SwitchMode(context.Background(), "switch-failed", created.ID, ModeChat); err == nil {
		t.Fatal("switch start failure was not returned")
	}
	current, err := manager.Get(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Mode != ModeChat || current.State != StateFailed || current.ProcessID != nil {
		t.Fatalf("failed switch session = %+v", current)
	}
}

func TestManagerRejectsRunningRestartAndOfflineDelete(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	hosts := host.NewManager(db)
	connectionID, err := hosts.Register(host.Registration{AgentID: "agent-test", AgentVersion: "0.1.0", Hostname: "test-host", OS: "linux", Architecture: "amd64"})
	if err != nil {
		t.Fatal(err)
	}
	workspaces := newTestWorkspaceManager(t, db, hosts)
	manager := NewManager(NewStore(db), hosts, workspaces)
	gateway := &fakeGateway{}
	workspaces.SetGateway(gateway)
	manager.SetGateway(gateway)
	created, err := manager.Create(context.Background(), "request-1", CreateRequest{HostID: "agent-test", Name: "Demo", WorkspaceID: "workspace-test"})
	if err != nil {
		t.Fatal(err)
	}
	var apiErr *APIError
	if _, err := manager.Restart(context.Background(), "restart-1", created.ID); !errors.As(err, &apiErr) || apiErr.Code != "SESSION_NOT_RESTARTABLE" {
		t.Fatalf("running restart error = %v", err)
	}
	if err := hosts.Offline("agent-test", connectionID); err != nil {
		t.Fatal(err)
	}
	if err := manager.Delete(context.Background(), "delete-1", created.ID, true); !errors.As(err, &apiErr) || apiErr.Code != "HOST_OFFLINE" {
		t.Fatalf("offline delete error = %v", err)
	}
	if _, err := manager.Get(created.ID); err != nil {
		t.Fatalf("offline delete removed the record: %v", err)
	}
}

func TestManagerReconcilesMissingSessionAsUnknown(t *testing.T) {
	manager, _ := newTestManager(t)
	first, err := manager.Create(context.Background(), "request-1", CreateRequest{HostID: "agent-test", Name: "One", WorkspaceID: "workspace-test"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := manager.Create(context.Background(), "request-2", CreateRequest{HostID: "agent-test", Name: "Two", WorkspaceID: "workspace-test"})
	if err != nil {
		t.Fatal(err)
	}
	payload := mustJSON(listResultEvent{Sessions: []AgentState{{SessionID: first.ID, Mode: ModeChat, State: StateRunning, WorkingDirectory: "/data/demo"}}})
	if err := manager.HandleAgentEvent("agent-test", "session.list.result", payload); err != nil {
		t.Fatal(err)
	}
	reconciled, _ := manager.Get(first.ID)
	if reconciled.Mode != ModeChat {
		t.Fatalf("reconciled session mode = %s, want chat", reconciled.Mode)
	}
	current, _ := manager.Get(second.ID)
	if current.State != StateUnknown {
		t.Fatalf("missing session state = %s, want unknown", current.State)
	}
}

func TestManagerCreateRejectsWorkspaceMismatchAndInvalidState(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	hosts := host.NewManager(db)
	for _, agentID := range []string{"agent-test", "agent-other"} {
		if _, err := hosts.Register(host.Registration{AgentID: agentID, AgentVersion: "0.1.0", Hostname: agentID, OS: "linux", Architecture: "amd64"}); err != nil {
			t.Fatal(err)
		}
	}
	workspaces := newTestWorkspaceManager(t, db, hosts)
	manager := NewManager(NewStore(db), hosts, workspaces)
	gateway := &fakeGateway{}
	manager.SetGateway(gateway)
	workspaces.SetGateway(gateway)

	var apiErr *APIError
	if _, err := manager.Create(context.Background(), "request-1", CreateRequest{HostID: "agent-other", Name: "Demo", WorkspaceID: "workspace-test"}); !errors.As(err, &apiErr) || apiErr.Code != "WORKSPACE_HOST_MISMATCH" {
		t.Fatalf("host mismatch error = %v", err)
	}
	if _, err := manager.Create(context.Background(), "request-2", CreateRequest{HostID: "agent-test", Name: "Demo", WorkspaceID: "missing"}); !errors.As(err, &apiErr) || apiErr.Code != "WORKSPACE_NOT_FOUND" {
		t.Fatalf("missing workspace error = %v", err)
	}
	if err := workspace.NewStore(db).SetValidationError("workspace-test", "directory unavailable", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Create(context.Background(), "request-3", CreateRequest{HostID: "agent-test", Name: "Demo", WorkspaceID: "workspace-test"}); !errors.As(err, &apiErr) || apiErr.Code != "WORKSPACE_INVALID" {
		t.Fatalf("invalid workspace error = %v", err)
	}
	if gateway.calls != 0 {
		t.Fatalf("rejected creates sent %d agent commands", gateway.calls)
	}
}

func TestManagerRestartValidationFailureAndLegacySession(t *testing.T) {
	manager, gateway := newTestManager(t)
	created, err := manager.Create(context.Background(), "request-1", CreateRequest{HostID: "agent-test", Name: "Demo", WorkspaceID: "workspace-test"})
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.HandleAgentEvent("agent-test", "session.started", mustJSON(startedEvent{SessionID: created.ID, Mode: ModeTerminal, ProcessID: 1234})); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Stop(context.Background(), "stop-1", created.ID); err != nil {
		t.Fatal(err)
	}
	gateway.workspaceError = errors.New("directory unavailable")
	calls := gateway.calls
	var apiErr *APIError
	if _, err := manager.Restart(context.Background(), "restart-1", created.ID); !errors.As(err, &apiErr) || apiErr.Code != "AGENT_COMMAND_FAILED" {
		t.Fatalf("restart validation error = %v", err)
	}
	current, err := manager.Get(created.ID)
	if err != nil || current.State != StateStopped {
		t.Fatalf("failed validation changed session: %+v, %v", current, err)
	}
	if gateway.calls != calls+1 || gateway.messageTypes[len(gateway.messageTypes)-1] != "workspace.validate" {
		t.Fatalf("restart command was sent after failed validation: %v", gateway.messageTypes)
	}
	validated, err := manager.workspaces.Get("workspace-test")
	if err != nil || validated.LastValidationError == nil || *validated.LastValidationError != "directory unavailable" {
		t.Fatalf("validation error was not persisted: %+v, %v", validated, err)
	}

	now := time.Now().UTC()
	legacy := Session{ID: "legacy", RequestID: "legacy-request", HostID: "agent-test", Name: "Legacy", State: StateStopped, WorkingDirectory: "/data/legacy", CreatedAt: now, UpdatedAt: now}
	if err := manager.store.Create(legacy); err != nil {
		t.Fatal(err)
	}
	calls = gateway.calls
	if _, err := manager.Restart(context.Background(), "restart-legacy", legacy.ID); !errors.As(err, &apiErr) || apiErr.Code != "WORKSPACE_NOT_FOUND" {
		t.Fatalf("legacy restart error = %v", err)
	}
	if gateway.calls != calls {
		t.Fatal("legacy restart sent an agent command without a workspace")
	}
}

func newTestManager(t *testing.T) (*Manager, *fakeGateway) {
	t.Helper()
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	hosts := host.NewManager(db)
	if _, err := hosts.Register(host.Registration{AgentID: "agent-test", AgentVersion: "0.1.0", Hostname: "test-host", OS: "linux", Architecture: "amd64"}); err != nil {
		t.Fatal(err)
	}
	workspaces := newTestWorkspaceManager(t, db, hosts)
	manager := NewManager(NewStore(db), hosts, workspaces)
	gateway := &fakeGateway{}
	workspaces.SetGateway(gateway)
	manager.SetGateway(gateway)
	return manager, gateway
}

func newTestWorkspaceManager(t *testing.T, db *sql.DB, hosts *host.Manager) *workspace.Manager {
	t.Helper()
	now := time.Now().UTC()
	store := workspace.NewStore(db)
	if err := store.Create(workspace.Workspace{
		ID: "workspace-test", HostID: "agent-test", Name: "Demo", Path: "/data/demo",
		CreatedAt: now, UpdatedAt: now, LastValidatedAt: &now,
	}); err != nil {
		t.Fatal(err)
	}
	return workspace.NewManager(store, hosts)
}

func mustJSON(value any) json.RawMessage {
	encoded, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return encoded
}
