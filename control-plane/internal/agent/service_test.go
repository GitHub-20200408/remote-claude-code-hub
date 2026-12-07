package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	gorilla "github.com/gorilla/websocket"
	"github.com/remote-claude-code-hub/control-plane/internal/host"
	"github.com/remote-claude-code-hub/control-plane/internal/session"
	"github.com/remote-claude-code-hub/control-plane/internal/storage/sqlite"
	"github.com/remote-claude-code-hub/control-plane/internal/workspace"
	"github.com/remote-claude-code-hub/control-plane/pkg/logger"
)

func TestServiceRejectsInvalidToken(t *testing.T) {
	service := newTestService(t)
	server := httptest.NewServer(service)
	defer server.Close()

	conn, response, err := gorilla.DefaultDialer.Dial(websocketURL(server.URL), nil)
	if err == nil {
		conn.Close()
		t.Fatal("connection without a token was accepted")
	}
	if response == nil || response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("response = %+v, want 401", response)
	}
}

func TestServiceRegistersAndHandlesHeartbeat(t *testing.T) {
	service := newTestService(t)
	server := httptest.NewServer(service)
	defer server.Close()

	conn := dialAuthenticated(t, server.URL)
	defer conn.Close()
	register, _ := newEnvelope("agent.register", "req-register", registerPayload{
		AgentID: "agent-test", AgentVersion: "0.1.0", Hostname: "test-host", OS: "linux", Architecture: "amd64", Capabilities: []string{},
	})
	if err := conn.WriteJSON(register); err != nil {
		t.Fatal(err)
	}

	var response envelope
	if err := conn.ReadJSON(&response); err != nil {
		t.Fatal(err)
	}
	if response.Type != "agent.registered" || response.RequestID != "req-register" {
		t.Fatalf("unexpected registration response: %+v", response)
	}
	current, err := service.hosts.Get("agent-test")
	if err != nil || current.Status != host.StatusOnline {
		t.Fatalf("host was not registered online: %+v", current)
	}

	unknown, _ := newEnvelope("session.create", "req-unknown", map[string]any{})
	if err := conn.WriteJSON(unknown); err != nil {
		t.Fatal(err)
	}
	if err := conn.ReadJSON(&response); err != nil {
		t.Fatal(err)
	}
	assertErrorCode(t, response, "INVALID_MESSAGE")

	asyncError, _ := newEnvelope("error", "req-resize", errorPayload{Code: "TERMINAL_UNAVAILABLE", Message: "resize failed", Retryable: true})
	if err := conn.WriteJSON(asyncError); err != nil {
		t.Fatal(err)
	}
	heartbeat, _ := newEnvelope("agent.heartbeat", "", heartbeatPayload{AgentID: "agent-test"})
	if err := conn.WriteJSON(heartbeat); err != nil {
		t.Fatal(err)
	}
	response = envelope{}
	if err := conn.ReadJSON(&response); err != nil {
		t.Fatal(err)
	}
	if response.Type != "agent.heartbeat.ack" || response.RequestID != "" {
		t.Fatalf("unexpected heartbeat response: %+v", response)
	}

	conn.Close()
	deadline := time.Now().Add(time.Second)
	for {
		current, _ = service.hosts.Get("agent-test")
		if current.Status == host.StatusOffline {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("host was not marked offline after disconnect")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestServiceRoutesSessionCreateCommand(t *testing.T) {
	service := newTestService(t)
	service.sessions.SetGateway(service)
	server := httptest.NewServer(service)
	defer server.Close()
	conn := dialAuthenticated(t, server.URL)
	defer conn.Close()
	register, _ := newEnvelope("agent.register", "req-register", registerPayload{
		AgentID: "agent-test", AgentVersion: "0.1.0", Hostname: "test-host", OS: "linux", Architecture: "amd64", Capabilities: []string{"session"},
	})
	if err := conn.WriteJSON(register); err != nil {
		t.Fatal(err)
	}
	var registered envelope
	if err := conn.ReadJSON(&registered); err != nil {
		t.Fatal(err)
	}
	go func() {
		var command envelope
		if err := conn.ReadJSON(&command); err != nil || command.Type != "session.create" {
			return
		}
		var create map[string]any
		_ = json.Unmarshal(command.Payload, &create)
		accepted, _ := newEnvelope("session.create.accepted", command.RequestID, map[string]any{
			"session_id": create["session_id"], "accepted": true,
		})
		_ = conn.WriteJSON(accepted)
	}()
	created, err := service.sessions.Create(context.Background(), "http-request-1", session.CreateRequest{
		HostID: "agent-test", Name: "Demo", WorkspaceID: "workspace-test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || created.State != session.StateCreating {
		t.Fatalf("created session = %+v", created)
	}
}

func newTestService(t *testing.T) *Service {
	t.Helper()
	log, err := logger.New("debug", &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	database, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	hosts := host.NewManager(database)
	if _, err := hosts.Register(host.Registration{AgentID: "agent-test", AgentVersion: "0.1.0", Hostname: "test-host", OS: "linux", Architecture: "amd64"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	workspaceStore := workspace.NewStore(database)
	if err := workspaceStore.Create(workspace.Workspace{
		ID: "workspace-test", HostID: "agent-test", Name: "Demo", Path: "/data/demo",
		CreatedAt: now, UpdatedAt: now, LastValidatedAt: &now,
	}); err != nil {
		t.Fatal(err)
	}
	workspaces := workspace.NewManager(workspaceStore, hosts)
	sessions := session.NewManager(session.NewStore(database), hosts, workspaces)
	service := NewService(log, hosts, "test-secret", sessions)
	workspaces.SetGateway(service)
	service.heartbeatTimeout = time.Second
	return service
}

func dialAuthenticated(t *testing.T, serverURL string) *gorilla.Conn {
	t.Helper()
	header := http.Header{"Authorization": []string{"Bearer test-secret"}}
	conn, _, err := gorilla.DefaultDialer.Dial(websocketURL(serverURL), header)
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

func websocketURL(serverURL string) string {
	return "ws" + strings.TrimPrefix(serverURL, "http")
}

func assertErrorCode(t *testing.T, message envelope, expected string) {
	t.Helper()
	if message.Type != "error" {
		t.Fatalf("message type = %s, want error", message.Type)
	}
	var payload errorPayload
	if err := json.Unmarshal(message.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Code != expected {
		t.Fatalf("error code = %s, want %s", payload.Code, expected)
	}
}
