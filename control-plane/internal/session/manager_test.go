package session

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/remote-claude-code-hub/control-plane/internal/host"
	"github.com/remote-claude-code-hub/control-plane/internal/storage/sqlite"
)

type fakeGateway struct {
	calls      int
	agentIDs   []string
	requestIDs []string
	closed     []string
}

func (g *fakeGateway) SendCommand(_ context.Context, requestID, agentID, messageType, _ string, payload any) (json.RawMessage, error) {
	g.calls++
	g.agentIDs = append(g.agentIDs, agentID)
	g.requestIDs = append(g.requestIDs, requestID)
	switch messageType {
	case "session.create":
		request := payload.(createPayload)
		return json.Marshal(createAccepted{SessionID: request.SessionID, Accepted: true})
	case "session.stop":
		request := payload.(map[string]string)
		return json.Marshal(stoppedEvent{SessionID: request["session_id"]})
	case "session.restart":
		request := payload.(map[string]string)
		return json.Marshal(createAccepted{SessionID: request["session_id"], Accepted: true})
	case "session.delete":
		request := payload.(deletePayload)
		return json.Marshal(deletedResult{SessionID: request.SessionID, Deleted: true, HistoryDeleted: request.DeleteHistory})
	default:
		return nil, nil
	}
}

func TestManagerCreateStopAndHTTPIdempotency(t *testing.T) {
	manager, gateway := newTestManager(t)
	request := CreateRequest{HostID: "agent-test", Name: "Demo", WorkingDirectory: "/data/demo"}
	created, err := manager.Create(context.Background(), "request-1", request)
	if err != nil {
		t.Fatal(err)
	}
	duplicate, err := manager.Create(context.Background(), "request-1", request)
	if err != nil {
		t.Fatal(err)
	}
	if duplicate.ID != created.ID || gateway.calls != 1 {
		t.Fatalf("duplicate request created another command: %+v", duplicate)
	}
	if err := manager.HandleAgentEvent("other-agent", "session.started", mustJSON(startedEvent{SessionID: created.ID, ProcessID: 9999})); err == nil {
		t.Fatal("cross-host session event was accepted")
	}
	if err := manager.HandleAgentEvent("agent-test", "session.started", mustJSON(startedEvent{SessionID: created.ID, ProcessID: 1234})); err != nil {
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
	created, err := manager.Create(context.Background(), "request-1", CreateRequest{HostID: "agent-test", Name: "Demo", WorkingDirectory: "/data/demo"})
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.HandleAgentEvent("agent-test", "session.started", mustJSON(startedEvent{SessionID: created.ID, ProcessID: 1234})); err != nil {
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
	if err := manager.HandleAgentEvent("agent-test", "session.started", mustJSON(startedEvent{SessionID: created.ID, ProcessID: 5678})); err != nil {
		t.Fatal(err)
	}
	replayed, err := manager.Restart(context.Background(), "restart-1", created.ID)
	if err != nil || replayed.ProcessID == nil || *replayed.ProcessID != 5678 || len(gateway.closed) != 1 {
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
	if len(gateway.closed) != 2 || gateway.closed[0] != created.ID || gateway.closed[1] != created.ID {
		t.Fatalf("terminal close calls = %v", gateway.closed)
	}
	if len(gateway.requestIDs) != 5 || gateway.requestIDs[0] != "request-1" || gateway.requestIDs[1] != "stop-1" || gateway.requestIDs[2] != "restart-1" || gateway.requestIDs[3] != "restart-1" || gateway.requestIDs[4] != "delete-1" {
		t.Fatalf("command request IDs = %v", gateway.requestIDs)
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
	manager := NewManager(NewStore(db), hosts)
	manager.SetGateway(&fakeGateway{})
	created, err := manager.Create(context.Background(), "request-1", CreateRequest{HostID: "agent-test", Name: "Demo", WorkingDirectory: "/data/demo"})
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
	first, err := manager.Create(context.Background(), "request-1", CreateRequest{HostID: "agent-test", Name: "One", WorkingDirectory: "/data/one"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := manager.Create(context.Background(), "request-2", CreateRequest{HostID: "agent-test", Name: "Two", WorkingDirectory: "/data/two"})
	if err != nil {
		t.Fatal(err)
	}
	payload := mustJSON(listResultEvent{Sessions: []AgentState{{SessionID: first.ID, State: StateRunning, WorkingDirectory: "/data/one"}}})
	if err := manager.HandleAgentEvent("agent-test", "session.list.result", payload); err != nil {
		t.Fatal(err)
	}
	current, _ := manager.Get(second.ID)
	if current.State != StateUnknown {
		t.Fatalf("missing session state = %s, want unknown", current.State)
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
	manager := NewManager(NewStore(db), hosts)
	gateway := &fakeGateway{}
	manager.SetGateway(gateway)
	return manager, gateway
}

func mustJSON(value any) json.RawMessage {
	encoded, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return encoded
}
