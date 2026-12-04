package connection

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	gorilla "github.com/gorilla/websocket"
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

type WebSocketManager struct {
	config    Config
	logger    *slog.Logger
	dialer    *gorilla.Dialer
	startedAt time.Time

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

	readErrors := make(chan error, 1)
	go func() { readErrors <- m.readLoop(conn, heartbeatInterval) }()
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

func (m *WebSocketManager) readLoop(conn *gorilla.Conn, heartbeatInterval time.Duration) error {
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
		case "error":
			return protocolError(message)
		default:
			m.logger.Warn("ignoring unsupported control plane message", "type", message.Type)
		}
	}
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
