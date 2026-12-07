package terminal

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	gorilla "github.com/gorilla/websocket"
	"github.com/remote-claude-code-hub/control-plane/internal/host"
	"github.com/remote-claude-code-hub/control-plane/internal/session"
	"github.com/remote-claude-code-hub/control-plane/internal/storage/sqlite"
)

type fakeAgentGateway struct {
	mu       sync.Mutex
	binary   [][]byte
	events   []string
	onAttach func()
}

func (f *fakeAgentGateway) SendCommand(_ context.Context, _, agentID, messageType, responseType string, payload any) (json.RawMessage, error) {
	if agentID != "agent-1" || messageType != "terminal.attach" || responseType != "terminal.attached" {
		return nil, context.Canceled
	}
	if f.onAttach != nil {
		f.onAttach()
	}
	attach := payload.(attachPayload)
	return json.Marshal(attachedPayload{SessionID: attach.SessionID, LatestSequence: 3})
}

func (f *fakeAgentGateway) SendEvent(_, messageType string, _ any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, messageType)
	return nil
}

func (f *fakeAgentGateway) SendBinary(_ string, data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.binary = append(f.binary, append([]byte(nil), data...))
	return nil
}

func TestGatewayRejectsInvalidToken(t *testing.T) {
	gateway, _ := newTestGateway(t, "secret")
	server := httptest.NewServer(gateway)
	defer server.Close()
	conn := dialTerminal(t, server.URL)
	defer conn.Close()
	message, _ := newEnvelope("terminal.attach", "req-1", attachPayload{SessionID: "session-1", Cols: 80, Rows: 24, Token: "wrong"})
	if err := conn.WriteJSON(message); err != nil {
		t.Fatal(err)
	}
	var response envelope
	if err := conn.ReadJSON(&response); err != nil {
		t.Fatal(err)
	}
	var payload errorPayload
	_ = json.Unmarshal(response.Payload, &payload)
	if response.Type != "error" || payload.Code != "UNAUTHORIZED" {
		t.Fatalf("response = %+v payload=%+v", response, payload)
	}
}

func TestGatewayRoutesOrdersAndDeduplicatesTerminalFrames(t *testing.T) {
	gateway, agents := newTestGateway(t, "secret")
	server := httptest.NewServer(gateway)
	defer server.Close()
	agents.onAttach = func() {
		for _, sequence := range []uint64{3, 2} {
			encoded, _ := EncodeFrame(Frame{Type: FrameOutput, SessionID: "session-1", Sequence: sequence, Payload: []byte{byte(sequence)}})
			if err := gateway.HandleAgentTerminal("agent-1", encoded); err != nil {
				t.Errorf("queue output: %v", err)
			}
		}
	}
	conn := dialTerminal(t, server.URL)
	defer conn.Close()
	attach, _ := newEnvelope("terminal.attach", "req-attach", attachPayload{SessionID: "session-1", AfterSequence: 1, Cols: 80, Rows: 24, Token: "secret"})
	if err := conn.WriteJSON(attach); err != nil {
		t.Fatal(err)
	}
	var attached envelope
	if err := conn.ReadJSON(&attached); err != nil {
		t.Fatal(err)
	}
	if attached.Type != "terminal.attached" {
		t.Fatalf("attach response = %+v", attached)
	}
	for _, expected := range []uint64{2, 3} {
		frame := readTerminalFrame(t, conn)
		if frame.Sequence != expected {
			t.Fatalf("sequence = %d, want %d", frame.Sequence, expected)
		}
	}
	duplicate, _ := EncodeFrame(Frame{Type: FrameOutput, SessionID: "session-1", Sequence: 2, Payload: []byte{2}})
	if err := gateway.HandleAgentTerminal("agent-1", duplicate); err != nil {
		t.Fatal(err)
	}
	four, _ := EncodeFrame(Frame{Type: FrameOutput, SessionID: "session-1", Sequence: 4, Payload: []byte{4}})
	if err := gateway.HandleAgentTerminal("agent-1", four); err != nil {
		t.Fatal(err)
	}
	if frame := readTerminalFrame(t, conn); frame.Sequence != 4 {
		t.Fatalf("duplicate output was forwarded: %+v", frame)
	}
	wrongHost, _ := EncodeFrame(Frame{Type: FrameOutput, SessionID: "session-1", Sequence: 5})
	if err := gateway.HandleAgentTerminal("agent-2", wrongHost); err == nil {
		t.Fatal("cross-host output was accepted")
	}
	wrongInput, _ := EncodeFrame(Frame{Type: FrameInput, SessionID: "session-other"})
	if err := conn.WriteMessage(gorilla.BinaryMessage, wrongInput); err != nil {
		t.Fatal(err)
	}
	var errorMessage envelope
	if err := conn.ReadJSON(&errorMessage); err != nil {
		t.Fatal(err)
	}
	if errorMessage.Type != "error" {
		t.Fatalf("wrong Session input response = %+v", errorMessage)
	}
	input, _ := EncodeFrame(Frame{Type: FrameInput, SessionID: "session-1", Payload: []byte("ls\n")})
	if err := conn.WriteMessage(gorilla.BinaryMessage, input); err != nil {
		t.Fatal(err)
	}
	resize, _ := newEnvelope("terminal.resize", "req-resize", resizePayload{SessionID: "session-1", Cols: 100, Rows: 40})
	if err := conn.WriteJSON(resize); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for {
		agents.mu.Lock()
		binaryCount, events := len(agents.binary), append([]string(nil), agents.events...)
		agents.mu.Unlock()
		if binaryCount == 1 && len(events) == 1 && events[0] == "terminal.resize" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("input/resize not routed: binary=%d events=%v", binaryCount, events)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestGatewayCloseSessionIsFinal(t *testing.T) {
	gateway, _ := newTestGateway(t, "secret")
	server := httptest.NewServer(gateway)
	defer server.Close()
	conn := dialTerminal(t, server.URL)
	attach, _ := newEnvelope("terminal.attach", "req-attach", attachPayload{SessionID: "session-1", Cols: 80, Rows: 24, Token: "secret"})
	if err := conn.WriteJSON(attach); err != nil {
		t.Fatal(err)
	}
	var attached envelope
	if err := conn.ReadJSON(&attached); err != nil {
		t.Fatal(err)
	}
	gateway.CloseSession("session-1", "SESSION_DELETED", "session was deleted")
	var response envelope
	if err := conn.ReadJSON(&response); err != nil {
		t.Fatal(err)
	}
	var payload errorPayload
	_ = json.Unmarshal(response.Payload, &payload)
	if response.Type != "error" || payload.Code != "SESSION_DELETED" || payload.Retryable {
		t.Fatalf("close response = %+v payload = %+v", response, payload)
	}
	if err := conn.ReadJSON(&response); err == nil {
		t.Fatal("deleted session connection remains open")
	}
}

func newTestGateway(t *testing.T, token string) (*Gateway, *fakeAgentGateway) {
	t.Helper()
	database, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	hosts := host.NewManager(database)
	if _, err := hosts.Register(host.Registration{AgentID: "agent-1", AgentVersion: "1", Hostname: "test", OS: "linux", Architecture: "amd64"}); err != nil {
		t.Fatal(err)
	}
	store := session.NewStore(database)
	now := time.Now().UTC()
	if err := store.Create(session.Session{ID: "session-1", RequestID: "request-1", HostID: "agent-1", Name: "Demo", State: session.StateRunning, WorkingDirectory: "/tmp", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	agents := &fakeAgentGateway{}
	return NewGateway(session.NewManager(store, hosts, nil), agents, token), agents
}

func dialTerminal(t *testing.T, serverURL string) *gorilla.Conn {
	t.Helper()
	conn, _, err := gorilla.DefaultDialer.Dial("ws"+strings.TrimPrefix(serverURL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

func readTerminalFrame(t *testing.T, conn *gorilla.Conn) Frame {
	t.Helper()
	messageType, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	if messageType != gorilla.BinaryMessage {
		t.Fatalf("message type = %d, want binary", messageType)
	}
	frame, err := DecodeFrame(data)
	if err != nil {
		t.Fatal(err)
	}
	return frame
}
