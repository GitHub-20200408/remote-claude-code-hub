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
	"github.com/remote-claude-code-hub/runtime-agent/internal/chat"
	"github.com/remote-claude-code-hub/runtime-agent/internal/session"
	"github.com/remote-claude-code-hub/runtime-agent/internal/terminal"
	"github.com/remote-claude-code-hub/runtime-agent/pkg/logger"
)

type terminalCommandManager struct {
	input  chan terminal.Frame
	resize chan terminal.ResizePayload
	detach chan string
	events session.EventSink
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

func (m *terminalCommandManager) SwitchMode(_ context.Context, _ string, payload session.SwitchModePayload) (session.SwitchModeAccepted, error) {
	processID := 123
	return session.SwitchModeAccepted{SessionID: payload.SessionID, Accepted: true, Mode: payload.Mode, State: session.StateRunning, ProcessID: &processID}, nil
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

func (m *terminalCommandManager) AttachChat(payload session.ChatAttachPayload) (session.ChatAttached, error) {
	return session.ChatAttached{SessionID: payload.SessionID}, nil
}

func (m *terminalCommandManager) SendChat(payload session.ChatSendPayload) (session.ChatSendAccepted, error) {
	if m.events != nil {
		if err := m.events.SendSessionEvent("chat.event", chat.Event{
			EventID: "event-1", SessionID: payload.SessionID, Type: chat.EventUserMessage, Timestamp: time.Now().UTC(),
			Payload: chat.UserMessage{ClientMessageID: payload.ClientMessageID, Text: payload.Text},
		}); err != nil {
			return session.ChatSendAccepted{}, err
		}
	}
	return session.ChatSendAccepted{SessionID: payload.SessionID, Accepted: true, ClientMessageID: payload.ClientMessageID}, nil
}

func (m *terminalCommandManager) StopGeneration(payload session.ChatStopPayload) (session.ChatStopAccepted, error) {
	return session.ChatStopAccepted{SessionID: payload.SessionID, Accepted: true}, nil
}

func (m *terminalCommandManager) ListChatCommands(payload session.ChatCommandsListPayload) (session.ChatCommandsListResult, error) {
	return session.ChatCommandsListResult{SessionID: payload.SessionID, Commands: []chat.CommandDescriptor{}, Models: []chat.ModelDescriptor{}}, nil
}

func (m *terminalCommandManager) ExecuteChatCommand(payload session.ChatCommandPayload) (session.ChatCommandAccepted, error) {
	return session.ChatCommandAccepted{SessionID: payload.SessionID, Accepted: true, ClientCommandID: payload.ClientCommandID}, nil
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

func TestWebSocketManagerRoutesChatMessages(t *testing.T) {
	sessions := &terminalCommandManager{}
	flowErrors := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&gorilla.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			flowErrors <- err
			return
		}
		defer conn.Close()
		flowErrors <- runChatCommandFlow(conn)
	}))
	defer server.Close()
	log, _ := logger.New("debug", &bytes.Buffer{})
	manager := NewWebSocketManager(Config{
		URL: "ws" + strings.TrimPrefix(server.URL, "http"), Token: "test-secret", AgentID: "agent-test",
		AgentVersion: "0.1.0", Hostname: "test-host", OS: "linux", Architecture: "amd64",
		InitialReconnect: 10 * time.Millisecond, MaximumReconnect: 20 * time.Millisecond,
	}, log)
	manager.SetSessionManager(sessions)
	sessions.events = manager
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
		t.Fatal("chat command flow timed out")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func runChatCommandFlow(conn *gorilla.Conn) error {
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
	switchMode, _ := newEnvelope("session.switch_mode", "req-switch", session.SwitchModePayload{SessionID: "session-1", Mode: session.ModeChat})
	if err := conn.WriteJSON(switchMode); err != nil {
		return err
	}
	if err := expectSessionMessage(conn, "session.switch_mode.accepted", "req-switch"); err != nil {
		return err
	}
	attach, _ := newEnvelope("chat.attach", "req-chat-attach", session.ChatAttachPayload{SessionID: "session-1"})
	if err := conn.WriteJSON(attach); err != nil {
		return err
	}
	if err := expectSessionMessage(conn, "chat.attached", "req-chat-attach"); err != nil {
		return err
	}
	list, _ := newEnvelope("chat.commands.list", "req-chat-list", session.ChatCommandsListPayload{SessionID: "session-1"})
	if err := conn.WriteJSON(list); err != nil {
		return err
	}
	if err := expectSessionMessage(conn, "chat.commands.list.result", "req-chat-list"); err != nil {
		return err
	}
	command, _ := newEnvelope("chat.command", "req-chat-command", session.ChatCommandPayload{SessionID: "session-1", ClientCommandID: "command-1", Name: "model", Arguments: map[string]any{"model": "sonnet"}})
	if err := conn.WriteJSON(command); err != nil {
		return err
	}
	if err := expectSessionMessage(conn, "chat.command.accepted", "req-chat-command"); err != nil {
		return err
	}
	send, _ := newEnvelope("chat.send", "req-chat-send", session.ChatSendPayload{SessionID: "session-1", ClientMessageID: "client-1", Text: "hello"})
	if err := conn.WriteJSON(send); err != nil {
		return err
	}
	var event envelope
	if err := conn.ReadJSON(&event); err != nil {
		return err
	}
	if event.Type != "chat.event" || event.RequestID != "" {
		return fmt.Errorf("chat event has invalid correlation: %+v", event)
	}
	if err := expectSessionMessage(conn, "chat.send.accepted", "req-chat-send"); err != nil {
		return err
	}
	stop, _ := newEnvelope("chat.stop", "req-chat-stop", session.ChatStopPayload{SessionID: "session-1"})
	if err := conn.WriteJSON(stop); err != nil {
		return err
	}
	return expectSessionMessage(conn, "chat.stop.accepted", "req-chat-stop")
}
