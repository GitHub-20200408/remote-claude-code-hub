package connection

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	gorilla "github.com/gorilla/websocket"
	"github.com/remote-claude-code-hub/runtime-agent/pkg/logger"
)

type testControlPlane struct {
	upgrader    gorilla.Upgrader
	connections atomic.Int32
	heartbeats  atomic.Int32
	registered  chan int32
}

func newTestControlPlane() *testControlPlane {
	return &testControlPlane{registered: make(chan int32, 4)}
}

func (s *testControlPlane) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer test-secret" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	connectionID := s.connections.Add(1)

	var register envelope
	if err := conn.ReadJSON(&register); err != nil || register.Type != "agent.register" || register.RequestID != register.MessageID {
		return
	}
	registered, _ := newEnvelope("agent.registered", register.MessageID, registeredPayload{
		AgentID: "agent-test", Accepted: true, HeartbeatIntervalSeconds: 1,
	})
	if err := conn.WriteJSON(registered); err != nil {
		return
	}
	s.registered <- connectionID

	for {
		var message envelope
		if err := conn.ReadJSON(&message); err != nil {
			return
		}
		if message.Type != "agent.heartbeat" {
			continue
		}
		s.heartbeats.Add(1)
		ack, _ := newEnvelope("agent.heartbeat.ack", message.MessageID, heartbeatAckPayload{AgentID: "agent-test"})
		if err := conn.WriteJSON(ack); err != nil {
			return
		}
		if connectionID == 1 {
			return
		}
	}
}

func TestWebSocketManagerRegistersHeartbeatsAndReconnects(t *testing.T) {
	controlPlane := newTestControlPlane()
	server := httptest.NewTLSServer(controlPlane)
	defer server.Close()
	log, err := logger.New("debug", &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	manager := NewWebSocketManager(Config{
		URL: "wss" + strings.TrimPrefix(server.URL, "https"), Token: "test-secret",
		AgentID: "agent-test", AgentVersion: "0.1.0", Hostname: "test-host", OS: "linux", Architecture: "amd64",
		HeartbeatInterval: time.Second, InitialReconnect: 10 * time.Millisecond, MaximumReconnect: 20 * time.Millisecond,
	}, log)
	// 仅在测试中使用 httptest 自签名证书。
	manager.dialer.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- manager.Run(ctx) }()
	defer func() {
		cancel()
		manager.Close()
	}()

	for expected := int32(1); expected <= 2; expected++ {
		select {
		case connectionID := <-controlPlane.registered:
			if connectionID != expected {
				t.Fatalf("connection ID = %d, want %d", connectionID, expected)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("agent did not complete registration %d", expected)
		}
	}
	if controlPlane.heartbeats.Load() < 1 {
		t.Fatal("agent did not send a heartbeat")
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("manager did not stop after cancellation")
	}
}

func TestRegistrationPayloadMatchesProtocol(t *testing.T) {
	message, err := newEnvelope("agent.register", "req-1", registerPayload{
		AgentID: "agent-test", AgentVersion: "0.1.0", Hostname: "test-host", OS: "linux", Architecture: "amd64", Capabilities: []string{},
	})
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(encoded, []byte(`"protocol_version":"1.0"`)) || !bytes.Contains(encoded, []byte(`"capabilities":[]`)) {
		t.Fatalf("unexpected registration message: %s", encoded)
	}
}
