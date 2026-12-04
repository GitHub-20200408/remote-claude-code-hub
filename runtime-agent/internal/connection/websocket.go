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
	List() (session.ListResult, error)
}

type WebSocketManager struct {
	config    Config
	logger    *slog.Logger
	dialer    *gorilla.Dialer
	startedAt time.Time
	sessions  SessionManager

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
		var message envelope
		if err := conn.ReadJSON(&message); err != nil {
			return fmt.Errorf("read control plane message: %w", err)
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
		case "error":
			return protocolError(message)
		default:
			m.logger.Warn("ignoring unsupported control plane message", "type", message.Type)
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
