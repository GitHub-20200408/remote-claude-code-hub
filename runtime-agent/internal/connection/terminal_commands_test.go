package connection

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	gorilla "github.com/gorilla/websocket"
	"github.com/remote-claude-code-hub/runtime-agent/internal/session"
	"github.com/remote-claude-code-hub/runtime-agent/internal/terminal"
	"github.com/remote-claude-code-hub/runtime-agent/pkg/logger"
)

type terminalCommandManager struct {
	input  chan terminal.Frame
	resize chan terminal.ResizePayload
	detach chan string
}

func (m *terminalCommandManager) Create(context.Context, string, session.CreatePayload) (session.CreateResult, error) {
	return session.CreateResult{}, nil
}

func (m *terminalCommandManager) Stop(context.Context, string, session.StopPayload) (session.Stopped, error) {
	return session.Stopped{}, nil
}

func (m *terminalCommandManager) Restart(context.Context, string, session.StopPayload) (session.CreateResult, error) {
	return session.CreateResult{}, nil
}

func (m *terminalCommandManager) Delete(context.Context, string, session.DeletePayload) (session.Deleted, error) {
	return session.Deleted{}, nil
}

func (m *terminalCommandManager) List() (session.ListResult, error) {
	return session.ListResult{Sessions: []session.AgentState{}}, nil
}

func (m *terminalCommandManager) AttachTerminal(payload terminal.AttachPayload) (terminal.AttachResult, error) {
	return terminal.AttachResult{
		Response: terminal.Attached{SessionID: payload.SessionID, Reset: true, LatestSequence: 1},
		Replay:   []terminal.Frame{{Type: terminal.FrameOutput, SessionID: payload.SessionID, Sequence: 1, Payload: []byte("replay")}},
	}, nil
}

func (m *terminalCommandManager) InputTerminal(sessionID string, payload []byte) error {
	m.input <- terminal.Frame{Type: terminal.FrameInput, SessionID: sessionID, Payload: append([]byte(nil), payload...)}
	return nil
}

func (m *terminalCommandManager) ResizeTerminal(payload terminal.ResizePayload) error {
	m.resize <- payload
	return nil
}

func (m *terminalCommandManager) DetachTerminal(payload terminal.DetachPayload) error {
	m.detach <- payload.SessionID
	return nil
}

func TestWebSocketManagerRoutesTerminalMessages(t *testing.T) {
	sessions := &terminalCommandManager{
		input: make(chan terminal.Frame, 1), resize: make(chan terminal.ResizePayload, 1), detach: make(chan string, 1),
	}
	flowErrors := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrader := gorilla.Upgrader{}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			flowErrors <- err
			return
		}
		defer conn.Close()
		flowErrors <- runTerminalCommandFlow(conn, sessions)
	}))
	defer server.Close()
	log, _ := logger.New("debug", &bytes.Buffer{})
	manager := NewWebSocketManager(Config{
		URL: "ws" + strings.TrimPrefix(server.URL, "http"), Token: "test-secret", AgentID: "agent-test",
		AgentVersion: "0.1.0", Hostname: "test-host", OS: "linux", Architecture: "amd64",
		InitialReconnect: 10 * time.Millisecond, MaximumReconnect: 20 * time.Millisecond,
	}, log)
	manager.SetSessionManager(sessions)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- manager.Run(ctx) }()
	defer func() {
		cancel()
		manager.Close()
	}()
	select {
	case err := <-flowErrors:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("terminal command flow timed out")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func runTerminalCommandFlow(conn *gorilla.Conn, sessions *terminalCommandManager) error {
	var register envelope
	if err := conn.ReadJSON(&register); err != nil {
		return err
	}
	registered, _ := newEnvelope("agent.registered", register.RequestID, registeredPayload{AgentID: "agent-test", Accepted: true, HeartbeatIntervalSeconds: 1})
	if err := conn.WriteJSON(registered); err != nil {
		return err
	}
	var reconciliation envelope
	if err := conn.ReadJSON(&reconciliation); err != nil || reconciliation.Type != "session.list.result" {
		return fmt.Errorf("missing session reconciliation: %w", err)
	}
	attach, _ := newEnvelope("terminal.attach", "req-attach", terminal.AttachPayload{SessionID: "session-1", Cols: 80, Rows: 24})
	if err := conn.WriteJSON(attach); err != nil {
		return err
	}
	if err := expectSessionMessage(conn, "terminal.attached", "req-attach"); err != nil {
		return err
	}
	messageType, data, err := conn.ReadMessage()
	if err != nil || messageType != gorilla.BinaryMessage {
		return fmt.Errorf("missing terminal replay: %w", err)
	}
	replay, err := terminal.DecodeFrame(data)
	if err != nil || replay.Sequence != 1 || string(replay.Payload) != "replay" {
		return fmt.Errorf("invalid replay frame: %+v, %v", replay, err)
	}
	input, _ := terminal.EncodeFrame(terminal.Frame{Type: terminal.FrameInput, SessionID: "session-1", Payload: []byte("input")})
	if err := conn.WriteMessage(gorilla.BinaryMessage, input); err != nil {
		return err
	}
	select {
	case received := <-sessions.input:
		if received.SessionID != "session-1" || string(received.Payload) != "input" {
			return fmt.Errorf("invalid terminal input: %+v", received)
		}
	case <-time.After(time.Second):
		return fmt.Errorf("terminal input was not delivered")
	}
	resize, _ := newEnvelope("terminal.resize", "req-resize", terminal.ResizePayload{SessionID: "session-1", Cols: 100, Rows: 40})
	if err := conn.WriteJSON(resize); err != nil {
		return err
	}
	select {
	case received := <-sessions.resize:
		if received.Cols != 100 || received.Rows != 40 {
			return fmt.Errorf("invalid resize: %+v", received)
		}
	case <-time.After(time.Second):
		return fmt.Errorf("terminal resize was not delivered")
	}
	detach, _ := newEnvelope("terminal.detach", "req-detach", terminal.DetachPayload{SessionID: "session-1"})
	if err := conn.WriteJSON(detach); err != nil {
		return err
	}
	select {
	case <-sessions.detach:
		return nil
	case <-time.After(time.Second):
		return fmt.Errorf("terminal detach was not delivered")
	}
}
