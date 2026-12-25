package connection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	gorilla "github.com/gorilla/websocket"
	"github.com/remote-claude-code-hub/runtime-agent/internal/session"
	"github.com/remote-claude-code-hub/runtime-agent/internal/terminal"
	"github.com/remote-claude-code-hub/runtime-agent/internal/workspace"
)

type Config struct {
	URL               string
	Token             string
	AgentID           string
	AgentVersion      string
	Hostname          string
	OS                string
	Architecture      string
	Capabilities      []string
	HeartbeatInterval time.Duration
	InitialReconnect  time.Duration
	MaximumReconnect  time.Duration
	HandshakeTimeout  time.Duration
}

type SessionManager interface {
	Create(ctx context.Context, requestID string, payload session.CreatePayload) (session.CreateResult, error)
	Stop(ctx context.Context, requestID string, payload session.StopPayload) (session.Stopped, error)
	Restart(ctx context.Context, requestID string, payload session.StopPayload) (session.CreateResult, error)
	Delete(ctx context.Context, requestID string, payload session.DeletePayload) (session.Deleted, error)
	SwitchMode(ctx context.Context, requestID string, payload session.SwitchModePayload) (session.SwitchModeAccepted, error)
	List() (session.ListResult, error)
	AttachTerminal(payload terminal.AttachPayload) (terminal.AttachResult, error)
	AttachChat(payload session.ChatAttachPayload) (session.ChatAttached, error)
	SendChat(payload session.ChatSendPayload) (session.ChatSendAccepted, error)
	StopGeneration(payload session.ChatStopPayload) (session.ChatStopAccepted, error)
	ListChatCommands(payload session.ChatCommandsListPayload) (session.ChatCommandsListResult, error)
	ExecuteChatCommand(payload session.ChatCommandPayload) (session.ChatCommandAccepted, error)
	InputTerminal(sessionID string, payload []byte) error
	ResizeTerminal(payload terminal.ResizePayload) error
	DetachTerminal(payload terminal.DetachPayload) error
}

type WorkspaceManager interface {
	Validate(path string) (string, error)
	AllowedDirectories() []string
}

type WebSocketManager struct {
	config     Config
	logger     *slog.Logger
	dialer     *gorilla.Dialer
	startedAt  time.Time
	sessions   SessionManager
	workspaces WorkspaceManager

	mu      sync.Mutex
	conn    *gorilla.Conn
	writeMu sync.Mutex
}

func NewWebSocketManager(config Config, logger *slog.Logger) *WebSocketManager {
	if config.HeartbeatInterval <= 0 {
		config.HeartbeatInterval = 15 * time.Second
	}
	if config.InitialReconnect <= 0 {
		config.InitialReconnect = time.Second
	}
	if config.MaximumReconnect <= 0 {
		config.MaximumReconnect = 30 * time.Second
	}
	if config.HandshakeTimeout <= 0 {
		config.HandshakeTimeout = 10 * time.Second
	}
	if config.Capabilities == nil {
		config.Capabilities = []string{}
	}
	return &WebSocketManager{
		config:    config,
		logger:    logger,
		dialer:    &gorilla.Dialer{HandshakeTimeout: config.HandshakeTimeout},
		startedAt: time.Now(),
	}
}

func (m *WebSocketManager) SetSessionManager(sessions SessionManager) {
	m.sessions = sessions
}

func (m *WebSocketManager) SetWorkspaceManager(workspaces WorkspaceManager) {
	m.workspaces = workspaces
}

func (m *WebSocketManager) Run(ctx context.Context) error {
	backoff := newReconnectBackoff(m.config.InitialReconnect, m.config.MaximumReconnect)
	for ctx.Err() == nil {
		registered, err := m.runConnection(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			m.logger.Warn("control plane connection lost", "error", err)
		}
		if registered {
			backoff.Reset()
		}
		delay := backoff.Next()
		m.logger.Info("waiting to reconnect", "delay", delay)
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}
	return nil
}

func (m *WebSocketManager) runConnection(ctx context.Context) (bool, error) {
	header := http.Header{"Authorization": []string{"Bearer " + m.config.Token}}
	conn, _, err := m.dialer.DialContext(ctx, m.config.URL, header)
	if err != nil {
		return false, fmt.Errorf("dial control plane: %w", err)
	}
	conn.SetReadLimit(terminal.MaxFrameSize)
	m.setConnection(conn)
	defer func() {
		conn.Close()
		m.clearConnection(conn)
	}()

	register, _ := newEnvelope("agent.register", "", registerPayload{
		AgentID: m.config.AgentID, AgentVersion: m.config.AgentVersion, Hostname: m.config.Hostname,
		OS: m.config.OS, Architecture: m.config.Architecture, Capabilities: m.config.Capabilities,
	})
	register.RequestID = register.MessageID
	if err := m.writeJSON(conn, register); err != nil {
		return false, fmt.Errorf("send registration: %w", err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(m.config.HandshakeTimeout)); err != nil {
		return false, err
	}
	var response envelope
	if err := conn.ReadJSON(&response); err != nil {
		return false, fmt.Errorf("read registration response: %w", err)
	}
	if err := validateEnvelope(response); err != nil {
		return false, err
	}
	if response.Type == "error" {
		return false, protocolError(response)
	}
	if response.Type != "agent.registered" || response.RequestID != register.MessageID {
		return false, fmt.Errorf("unexpected registration response %q", response.Type)
	}
	var registered registeredPayload
	if err := json.Unmarshal(response.Payload, &registered); err != nil || !registered.Accepted || registered.AgentID != m.config.AgentID {
		return false, fmt.Errorf("registration was not accepted")
	}

	heartbeatInterval := m.config.HeartbeatInterval
	if registered.HeartbeatIntervalSeconds > 0 {
		heartbeatInterval = time.Duration(registered.HeartbeatIntervalSeconds) * time.Second
	}
	m.logger.Info("control plane connection registered", "agent_id", m.config.AgentID)
	if m.sessions != nil {
		sessions, err := m.sessions.List()
		if err != nil {
			return true, fmt.Errorf("list local sessions: %w", err)
		}
		message, _ := newEnvelope("session.list.result", "", sessions)
		if err := m.writeJSON(conn, message); err != nil {
			return true, fmt.Errorf("send session reconciliation: %w", err)
		}
	}

	readErrors := make(chan error, 1)
	go func() { readErrors <- m.readLoop(ctx, conn, heartbeatInterval) }()
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return true, nil
		case err := <-readErrors:
			return true, err
		case <-ticker.C:
			heartbeat, _ := newEnvelope("agent.heartbeat", "", heartbeatPayload{
				AgentID: m.config.AgentID, SessionCount: 0, UptimeSeconds: int64(time.Since(m.startedAt).Seconds()),
			})
			if err := m.writeJSON(conn, heartbeat); err != nil {
				return true, fmt.Errorf("send heartbeat: %w", err)
			}
		}
	}
}

func (m *WebSocketManager) readLoop(ctx context.Context, conn *gorilla.Conn, heartbeatInterval time.Duration) error {
	for {
		if err := conn.SetReadDeadline(time.Now().Add(3 * heartbeatInterval)); err != nil {
			return err
		}
		messageType, data, err := conn.ReadMessage()
		if err != nil {
			return fmt.Errorf("read control plane message: %w", err)
		}
		switch messageType {
		case gorilla.TextMessage:
			var message envelope
			if err := json.Unmarshal(data, &message); err != nil {
				return fmt.Errorf("decode control plane message: %w", err)
			}
			if err := validateEnvelope(message); err != nil {
				return err
			}
			switch message.Type {
			case "agent.heartbeat.ack":
				var ack heartbeatAckPayload
				if err := json.Unmarshal(message.Payload, &ack); err != nil || ack.AgentID != m.config.AgentID {
					return fmt.Errorf("invalid heartbeat acknowledgement")
				}
			case "session.create":
				go m.handleSessionCreate(ctx, conn, message)
			case "session.stop":
				go m.handleSessionStop(ctx, conn, message)
			case "session.restart":
				go m.handleSessionRestart(ctx, conn, message)
			case "session.delete":
				go m.handleSessionDelete(ctx, conn, message)
			case "session.switch_mode":
				go m.handleSessionSwitchMode(ctx, conn, message)
			case "workspace.validate":
				go m.handleWorkspaceValidate(conn, message)
			case "workspace.list":
				go m.handleWorkspaceList(conn, message)
			case "terminal.attach":
				go m.handleTerminalAttach(conn, message)
			case "terminal.resize":
				go m.handleTerminalResize(conn, message)
			case "terminal.detach":
				go m.handleTerminalDetach(conn, message)
			case "chat.attach":
				go m.handleChatAttach(conn, message)
			case "chat.send":
				go m.handleChatSend(conn, message)
			case "chat.stop":
				go m.handleChatStop(conn, message)
			case "chat.commands.list":
				go m.handleChatCommandsList(conn, message)
			case "chat.command":
				go m.handleChatCommand(conn, message)
			case "error":
				return protocolError(message)
			default:
				m.logger.Warn("ignoring unsupported control plane message", "type", message.Type)
			}
		case gorilla.BinaryMessage:
			m.handleTerminalInput(conn, data)
		}
	}
}

func (m *WebSocketManager) handleSessionCreate(ctx context.Context, conn *gorilla.Conn, message envelope) {
	var payload session.CreatePayload
	if err := json.Unmarshal(message.Payload, &payload); err != nil {
		m.writeSessionError(conn, message.RequestID, err)
		return
	}
	if m.sessions == nil {
		m.writeSessionError(conn, message.RequestID, &session.ProtocolError{Code: "INTERNAL_ERROR", Message: "session manager is unavailable", Retryable: true})
		return
	}
	result, err := m.sessions.Create(ctx, message.RequestID, payload)
	if err != nil {
		m.writeSessionError(conn, message.RequestID, err)
		return
	}
	response, _ := newEnvelope("session.create.accepted", message.RequestID, result.Accepted)
	if err := m.writeJSON(conn, response); err != nil {
		return
	}
	if result.Started != nil {
		started, _ := newEnvelope("session.started", "", result.Started)
		_ = m.writeJSON(conn, started)
	}
}

func (m *WebSocketManager) handleSessionStop(ctx context.Context, conn *gorilla.Conn, message envelope) {
	var payload session.StopPayload
	if err := json.Unmarshal(message.Payload, &payload); err != nil {
		m.writeSessionError(conn, message.RequestID, err)
		return
	}
	if m.sessions == nil {
		m.writeSessionError(conn, message.RequestID, &session.ProtocolError{Code: "INTERNAL_ERROR", Message: "session manager is unavailable", Retryable: true})
		return
	}
	stopped, err := m.sessions.Stop(ctx, message.RequestID, payload)
	if err != nil {
		m.writeSessionError(conn, message.RequestID, err)
		return
	}
	response, _ := newEnvelope("session.stopped", message.RequestID, stopped)
	_ = m.writeJSON(conn, response)
}

func (m *WebSocketManager) handleSessionRestart(ctx context.Context, conn *gorilla.Conn, message envelope) {
	var payload session.StopPayload
	if err := json.Unmarshal(message.Payload, &payload); err != nil {
		m.writeSessionError(conn, message.RequestID, err)
		return
	}
	if m.sessions == nil {
		m.writeSessionError(conn, message.RequestID, &session.ProtocolError{Code: "INTERNAL_ERROR", Message: "session manager is unavailable", Retryable: true})
		return
	}
	result, err := m.sessions.Restart(ctx, message.RequestID, payload)
	if err != nil {
		m.writeSessionError(conn, message.RequestID, err)
		return
	}
	response, _ := newEnvelope("session.restart.accepted", message.RequestID, result.Accepted)
	if err := m.writeJSON(conn, response); err != nil {
		return
	}
	if result.Started != nil {
		started, _ := newEnvelope("session.started", "", result.Started)
		_ = m.writeJSON(conn, started)
	}
}

func (m *WebSocketManager) handleSessionDelete(ctx context.Context, conn *gorilla.Conn, message envelope) {
	var payload session.DeletePayload
	if err := json.Unmarshal(message.Payload, &payload); err != nil {
		m.writeSessionError(conn, message.RequestID, err)
		return
	}
	if m.sessions == nil {
		m.writeSessionError(conn, message.RequestID, &session.ProtocolError{Code: "INTERNAL_ERROR", Message: "session manager is unavailable", Retryable: true})
		return
	}
	deleted, err := m.sessions.Delete(ctx, message.RequestID, payload)
	if err != nil {
		m.writeSessionError(conn, message.RequestID, err)
		return
	}
	response, _ := newEnvelope("session.deleted", message.RequestID, deleted)
	_ = m.writeJSON(conn, response)
}

func (m *WebSocketManager) handleSessionSwitchMode(ctx context.Context, conn *gorilla.Conn, message envelope) {
	var payload session.SwitchModePayload
	if err := json.Unmarshal(message.Payload, &payload); err != nil {
		m.writeSessionError(conn, message.RequestID, err)
		return
	}
	if m.sessions == nil {
		m.writeSessionError(conn, message.RequestID, &session.ProtocolError{Code: "INTERNAL_ERROR", Message: "session manager is unavailable", Retryable: true})
		return
	}
	accepted, err := m.sessions.SwitchMode(ctx, message.RequestID, payload)
	if err != nil {
		m.writeSessionError(conn, message.RequestID, err)
		return
	}
	response, _ := newEnvelope("session.switch_mode.accepted", message.RequestID, accepted)
	_ = m.writeJSON(conn, response)
}

func (m *WebSocketManager) handleChatAttach(conn *gorilla.Conn, message envelope) {
	var payload session.ChatAttachPayload
	if err := json.Unmarshal(message.Payload, &payload); err != nil {
		m.writeSessionError(conn, message.RequestID, err)
		return
	}
	if m.sessions == nil {
		m.writeSessionError(conn, message.RequestID, &session.ProtocolError{Code: "CHAT_UNAVAILABLE", Message: "session manager is unavailable", Retryable: true})
		return
	}
	attached, err := m.sessions.AttachChat(payload)
	if err != nil {
		m.writeSessionError(conn, message.RequestID, err)
		return
	}
	response, _ := newEnvelope("chat.attached", message.RequestID, attached)
	_ = m.writeJSON(conn, response)
}

func (m *WebSocketManager) handleChatSend(conn *gorilla.Conn, message envelope) {
	var payload session.ChatSendPayload
	if err := json.Unmarshal(message.Payload, &payload); err != nil {
		m.writeSessionError(conn, message.RequestID, err)
		return
	}
	if m.sessions == nil {
		m.writeSessionError(conn, message.RequestID, &session.ProtocolError{Code: "CHAT_UNAVAILABLE", Message: "session manager is unavailable", Retryable: true})
		return
	}
	accepted, err := m.sessions.SendChat(payload)
	if err != nil {
		m.writeSessionError(conn, message.RequestID, err)
		return
	}
	response, _ := newEnvelope("chat.send.accepted", message.RequestID, accepted)
	_ = m.writeJSON(conn, response)
}

func (m *WebSocketManager) handleChatStop(conn *gorilla.Conn, message envelope) {
	var payload session.ChatStopPayload
	if err := json.Unmarshal(message.Payload, &payload); err != nil {
		m.writeSessionError(conn, message.RequestID, err)
		return
	}
	if m.sessions == nil {
		m.writeSessionError(conn, message.RequestID, &session.ProtocolError{Code: "CHAT_UNAVAILABLE", Message: "session manager is unavailable", Retryable: true})
		return
	}
	accepted, err := m.sessions.StopGeneration(payload)
	if err != nil {
		m.writeSessionError(conn, message.RequestID, err)
		return
	}
	response, _ := newEnvelope("chat.stop.accepted", message.RequestID, accepted)
	_ = m.writeJSON(conn, response)
}

func (m *WebSocketManager) handleChatCommandsList(conn *gorilla.Conn, message envelope) {
	var payload session.ChatCommandsListPayload
	if err := json.Unmarshal(message.Payload, &payload); err != nil {
		m.writeSessionError(conn, message.RequestID, &session.ProtocolError{Code: "INVALID_MESSAGE", Message: "invalid chat.commands.list payload", Retryable: false})
		return
	}
	if m.sessions == nil {
		m.writeSessionError(conn, message.RequestID, &session.ProtocolError{Code: "CHAT_UNAVAILABLE", Message: "session manager is unavailable", Retryable: true})
		return
	}
	result, err := m.sessions.ListChatCommands(payload)
	if err != nil {
		m.writeSessionError(conn, message.RequestID, err)
		return
	}
	response, _ := newEnvelope("chat.commands.list.result", message.RequestID, result)
	_ = m.writeJSON(conn, response)
}

func (m *WebSocketManager) handleChatCommand(conn *gorilla.Conn, message envelope) {
	var payload session.ChatCommandPayload
	if err := json.Unmarshal(message.Payload, &payload); err != nil {
		m.writeSessionError(conn, message.RequestID, &session.ProtocolError{Code: "INVALID_MESSAGE", Message: "invalid chat.command payload", Retryable: false})
		return
	}
	if m.sessions == nil {
		m.writeSessionError(conn, message.RequestID, &session.ProtocolError{Code: "CHAT_UNAVAILABLE", Message: "session manager is unavailable", Retryable: true})
		return
	}
	accepted, err := m.sessions.ExecuteChatCommand(payload)
	if err != nil {
		m.writeSessionError(conn, message.RequestID, err)
		return
	}
	response, _ := newEnvelope("chat.command.accepted", message.RequestID, accepted)
	_ = m.writeJSON(conn, response)
}

func (m *WebSocketManager) handleWorkspaceValidate(conn *gorilla.Conn, message envelope) {
	var payload workspaceValidatePayload
	if err := json.Unmarshal(message.Payload, &payload); err != nil || payload.Path == "" {
		m.writeSessionError(conn, message.RequestID, &session.ProtocolError{Code: "INVALID_MESSAGE", Message: "workspace path is required", Retryable: false})
		return
	}
	if m.workspaces == nil {
		m.writeSessionError(conn, message.RequestID, &session.ProtocolError{Code: "WORKSPACE_ACCESS_DENIED", Message: "workspace validator is not configured", Retryable: false})
		return
	}
	canonical, err := m.workspaces.Validate(payload.Path)
	if err != nil {
		code := workspace.CodeAccessDenied
		var validationErr *workspace.ValidationError
		if errors.As(err, &validationErr) {
			code = validationErr.Code
		}
		m.writeSessionError(conn, message.RequestID, &session.ProtocolError{Code: code, Message: err.Error(), Retryable: false})
		return
	}
	response, _ := newEnvelope("workspace.validate.result", message.RequestID, workspaceValidateResult{Path: canonical, Valid: true})
	_ = m.writeJSON(conn, response)
}

func (m *WebSocketManager) handleWorkspaceList(conn *gorilla.Conn, message envelope) {
	paths := []string{}
	if m.workspaces != nil {
		paths = m.workspaces.AllowedDirectories()
	}
	response, _ := newEnvelope("workspace.list.result", message.RequestID, workspaceListResult{Paths: paths})
	_ = m.writeJSON(conn, response)
}

func (m *WebSocketManager) handleTerminalAttach(conn *gorilla.Conn, message envelope) {
	var payload terminal.AttachPayload
	if err := json.Unmarshal(message.Payload, &payload); err != nil {
		m.writeSessionError(conn, message.RequestID, err)
		return
	}
	if m.sessions == nil {
		m.writeSessionError(conn, message.RequestID, &session.ProtocolError{Code: "TERMINAL_UNAVAILABLE", Message: "session manager is unavailable", Retryable: true})
		return
	}
	result, err := m.sessions.AttachTerminal(payload)
	if err != nil {
		m.writeSessionError(conn, message.RequestID, err)
		return
	}
	response, _ := newEnvelope("terminal.attached", message.RequestID, result.Response)
	if err := m.writeJSON(conn, response); err != nil {
		return
	}
	for _, frame := range result.Replay {
		_ = m.SendTerminalOutput(frame.SessionID, frame.Sequence, frame.Payload)
	}
}

func (m *WebSocketManager) handleTerminalResize(conn *gorilla.Conn, message envelope) {
	var payload terminal.ResizePayload
	if err := json.Unmarshal(message.Payload, &payload); err != nil {
		m.writeSessionError(conn, message.RequestID, err)
		return
	}
	if m.sessions == nil {
		m.writeSessionError(conn, message.RequestID, &session.ProtocolError{Code: "TERMINAL_UNAVAILABLE", Message: "session manager is unavailable", Retryable: true})
		return
	}
	if err := m.sessions.ResizeTerminal(payload); err != nil {
		m.writeSessionError(conn, message.RequestID, err)
	}
}

func (m *WebSocketManager) handleTerminalDetach(conn *gorilla.Conn, message envelope) {
	var payload terminal.DetachPayload
	if err := json.Unmarshal(message.Payload, &payload); err != nil {
		m.writeSessionError(conn, message.RequestID, err)
		return
	}
	if m.sessions != nil {
		_ = m.sessions.DetachTerminal(payload)
	}
}

func (m *WebSocketManager) handleTerminalInput(conn *gorilla.Conn, data []byte) {
	frame, err := terminal.DecodeFrame(data)
	if err == nil && frame.Type != terminal.FrameInput {
		err = fmt.Errorf("agent only accepts terminal input frames")
	}
	if err != nil {
		m.writeSessionError(conn, "", &session.ProtocolError{Code: "INVALID_MESSAGE", Message: err.Error(), Retryable: false})
		return
	}
	if m.sessions == nil {
		m.writeSessionError(conn, "", &session.ProtocolError{Code: "TERMINAL_UNAVAILABLE", Message: "session manager is unavailable", Retryable: true})
		return
	}
	if err := m.sessions.InputTerminal(frame.SessionID, frame.Payload); err != nil {
		m.writeSessionError(conn, "", err)
	}
}

func (m *WebSocketManager) SendTerminalOutput(sessionID string, sequence uint64, payload []byte) error {
	encoded, err := terminal.EncodeFrame(terminal.Frame{Type: terminal.FrameOutput, SessionID: sessionID, Sequence: sequence, Payload: payload})
	if err != nil {
		return err
	}
	m.mu.Lock()
	conn := m.conn
	m.mu.Unlock()
	if conn == nil {
		return fmt.Errorf("control plane is not connected")
	}
	return m.writeBinary(conn, encoded)
}

func (m *WebSocketManager) SendSessionEvent(messageType string, payload any) error {
	m.mu.Lock()
	conn := m.conn
	m.mu.Unlock()
	if conn == nil {
		return fmt.Errorf("control plane is not connected")
	}
	message, _ := newEnvelope(messageType, "", payload)
	return m.writeJSON(conn, message)
}

func (m *WebSocketManager) writeSessionError(conn *gorilla.Conn, requestID string, err error) {
	code, message, retryable := "INTERNAL_ERROR", err.Error(), true
	var protocolErr *session.ProtocolError
	if errors.As(err, &protocolErr) {
		code, message, retryable = protocolErr.Code, protocolErr.Message, protocolErr.Retryable
	}
	response, _ := newEnvelope("error", requestID, errorPayload{Code: code, Message: message, Retryable: retryable})
	_ = m.writeJSON(conn, response)
}

func (m *WebSocketManager) writeJSON(conn *gorilla.Conn, value any) error {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	if err := conn.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	return conn.WriteJSON(value)
}

func (m *WebSocketManager) writeBinary(conn *gorilla.Conn, data []byte) error {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	if err := conn.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	return conn.WriteMessage(gorilla.BinaryMessage, data)
}

func (m *WebSocketManager) setConnection(conn *gorilla.Conn) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.conn = conn
}

func (m *WebSocketManager) clearConnection(conn *gorilla.Conn) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.conn == conn {
		m.conn = nil
	}
}

func (m *WebSocketManager) Close() error {
	m.mu.Lock()
	conn := m.conn
	m.mu.Unlock()
	if conn == nil {
		return nil
	}
	return conn.Close()
}

func protocolError(message envelope) error {
	var payload errorPayload
	if err := json.Unmarshal(message.Payload, &payload); err != nil {
		return fmt.Errorf("invalid protocol error payload")
	}
	return fmt.Errorf("control plane error %s: %s", payload.Code, payload.Message)
}
