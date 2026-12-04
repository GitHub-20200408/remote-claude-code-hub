package session

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/remote-claude-code-hub/control-plane/internal/host"
	"github.com/remote-claude-code-hub/control-plane/internal/storage/sqlite"
)

type fakeGateway struct {
	calls int
}

func (g *fakeGateway) SendCommand(_ context.Context, _, messageType, _ string, payload any) (json.RawMessage, error) {
	g.calls++
	switch messageType {
	case "session.create":
		request := payload.(createPayload)
		return json.Marshal(createAccepted{SessionID: request.SessionID, Accepted: true})
	case "session.stop":
		request := payload.(map[string]string)
		return json.Marshal(stoppedEvent{SessionID: request["session_id"]})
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
