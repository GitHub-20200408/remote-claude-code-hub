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

type recordingChatHandler struct {
	events       chan json.RawMessage
	disconnected chan string
}

func (h *recordingChatHandler) HandleAgentChatEvent(_ string, payload json.RawMessage) error {
	h.events <- payload
	return nil
}

func (h *recordingChatHandler) AgentDisconnected(agentID string) {
	h.disconnected <- agentID
}

func TestServiceHandlesChatEventBeforeCommandCorrelation(t *testing.T) {
	service := newTestService(t)
	handler := &recordingChatHandler{events: make(chan json.RawMessage, 1), disconnected: make(chan string, 1)}
	service.SetChatHandler(handler)
	server := httptest.NewServer(service)
	defer server.Close()
	conn := dialAuthenticated(t, server.URL)
	defer conn.Close()
	register, _ := newEnvelope("agent.register", "req-register", registerPayload{
		AgentID: "agent-test", AgentVersion: "0.1.0", Hostname: "test-host", OS: "linux", Architecture: "amd64", Capabilities: []string{"chat"},
	})
	if err := conn.WriteJSON(register); err != nil {
		t.Fatal(err)
	}
	var registered envelope
	if err := conn.ReadJSON(&registered); err != nil {
		t.Fatal(err)
	}

	type commandResponse struct {
		payload json.RawMessage
		err     error
	}
	result := make(chan commandResponse, 1)
	go func() {
		payload, err := service.SendCommand(context.Background(), "req-chat-send", "agent-test", "chat.send", "chat.send.accepted", map[string]any{
			"session_id": "session-1", "client_message_id": "client-1", "text": "hello",
		})
		result <- commandResponse{payload: payload, err: err}
	}()
	var command envelope
	if err := conn.ReadJSON(&command); err != nil {
		t.Fatal(err)
	}
	if command.Type != "chat.send" || command.RequestID != "req-chat-send" {
		t.Fatalf("command = %+v", command)
	}
	chatEvent, _ := newEnvelope("chat.event", "", map[string]any{
		"event_id": "event-1", "session_id": "session-1", "type": "user_message",
		"timestamp": time.Now().UTC(), "payload": map[string]any{"client_message_id": "client-1", "text": "hello"},
	})
	if err := conn.WriteJSON(chatEvent); err != nil {
		t.Fatal(err)
	}
	accepted, _ := newEnvelope("chat.send.accepted", command.RequestID, map[string]any{
		"session_id": "session-1", "accepted": true, "client_message_id": "client-1",
	})
	if err := conn.WriteJSON(accepted); err != nil {
		t.Fatal(err)
	}
	select {
	case payload := <-handler.events:
		var event map[string]any
		if err := json.Unmarshal(payload, &event); err != nil || event["event_id"] != "event-1" {
			t.Fatalf("handled chat event = %s, err=%v", payload, err)
		}
	case <-time.After(time.Second):
		t.Fatal("chat.event was not routed to the chat handler")
	}
	select {
	case response := <-result:
		if response.err != nil {
			t.Fatal(response.err)
		}
		var payload map[string]any
		if err := json.Unmarshal(response.payload, &payload); err != nil || payload["accepted"] != true || payload["client_message_id"] != "client-1" {
			t.Fatalf("accepted response = %s, err=%v", response.payload, err)
		}
	case <-time.After(time.Second):
		t.Fatal("chat.event stole the chat.send.accepted correlation")
	}
}

func TestServiceRejectsChatEventWithRequestID(t *testing.T) {
	service := newTestService(t)
	handler := &recordingChatHandler{events: make(chan json.RawMessage, 1), disconnected: make(chan string, 1)}
	service.SetChatHandler(handler)
	server := httptest.NewServer(service)
	defer server.Close()
	conn := dialAuthenticated(t, server.URL)
	defer conn.Close()
	register, _ := newEnvelope("agent.register", "req-register", registerPayload{
		AgentID: "agent-test", AgentVersion: "0.1.0", Hostname: "test-host", OS: "linux", Architecture: "amd64", Capabilities: []string{"chat"},
	})
	if err := conn.WriteJSON(register); err != nil {
		t.Fatal(err)
	}
	var registered envelope
	if err := conn.ReadJSON(&registered); err != nil {
		t.Fatal(err)
	}
	event, _ := newEnvelope("chat.event", "req-not-async", map[string]any{
		"event_id": "event-1", "session_id": "session-1", "type": "completed", "timestamp": time.Now().UTC(), "payload": map[string]any{},
	})
	if err := conn.WriteJSON(event); err != nil {
		t.Fatal(err)
	}
	var response envelope
	if err := conn.ReadJSON(&response); err != nil {
		t.Fatal(err)
	}
	assertErrorCode(t, response, "INVALID_MESSAGE")
	select {
	case payload := <-handler.events:
		t.Fatalf("chat.event with request_id reached handler: %s", payload)
	default:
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
