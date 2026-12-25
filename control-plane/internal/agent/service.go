package agent

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	gorilla "github.com/gorilla/websocket"
	"github.com/remote-claude-code-hub/control-plane/internal/host"
	"github.com/remote-claude-code-hub/control-plane/internal/session"
	transport "github.com/remote-claude-code-hub/control-plane/internal/websocket"
)

type commandResult struct {
	messageType string
	payload     json.RawMessage
	err         error
}

type CommandError struct {
	Code      string
	Message   string
	Retryable bool
}

func (e *CommandError) Error() string     { return e.Message }
func (e *CommandError) ErrorCode() string { return e.Code }

type peer struct {
	conn *transport.Connection

	mu      sync.Mutex
	pending map[string]chan commandResult
}

func newPeer(conn *transport.Connection) *peer {
	return &peer{conn: conn, pending: make(map[string]chan commandResult)}
}

func (p *peer) deliver(message envelope) bool {
	p.mu.Lock()
	response, ok := p.pending[message.RequestID]
	delete(p.pending, message.RequestID)
	p.mu.Unlock()
	if !ok {
		return false
	}
	result := commandResult{messageType: message.Type, payload: message.Payload}
	if message.Type == "error" {
		var payload errorPayload
		if err := json.Unmarshal(message.Payload, &payload); err != nil {
			result.err = fmt.Errorf("invalid agent error response")
		} else {
			result.err = &CommandError{Code: payload.Code, Message: payload.Message, Retryable: payload.Retryable}
		}
	}
	response <- result
	return true
}

func (p *peer) failAll(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for requestID, response := range p.pending {
		response <- commandResult{err: err}
		delete(p.pending, requestID)
	}
}

type TerminalHandler interface {
	HandleAgentTerminal(agentID string, data []byte) error
	AgentDisconnected(agentID string)
}

type ChatHandler interface {
	HandleAgentChatEvent(agentID string, payload json.RawMessage) error
	AgentDisconnected(agentID string)
}

type Service struct {
	logger              *slog.Logger
	hosts               *host.Manager
	sessions            *session.Manager
	token               string
	heartbeatInterval   time.Duration
	heartbeatTimeout    time.Duration
	registrationTimeout time.Duration
	terminalHandler     TerminalHandler
	chatHandler         ChatHandler

	mu          sync.Mutex
	connections map[string]*peer
}

func NewService(logger *slog.Logger, hosts *host.Manager, token string, sessions *session.Manager) *Service {
	return &Service{
		logger: logger, hosts: hosts, token: token, sessions: sessions,
		heartbeatInterval: 15 * time.Second, heartbeatTimeout: 45 * time.Second, registrationTimeout: 10 * time.Second,
		connections: make(map[string]*peer),
	}
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.token == "" {
		http.Error(w, "agent authentication is not configured", http.StatusServiceUnavailable)
		return
	}
	if !s.authenticated(r) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	conn, err := transport.Upgrade(w, r)
	if err != nil {
		s.logger.Debug("upgrade agent connection failed", "error", err)
		return
	}
	defer conn.Close()
	s.handle(conn)
}

func (s *Service) SetTerminalHandler(handler TerminalHandler) {
	s.terminalHandler = handler
}

func (s *Service) SetChatHandler(handler ChatHandler) {
	s.chatHandler = handler
}

func (s *Service) SendCommand(ctx context.Context, requestID, agentID, messageType, responseType string, payload any) (json.RawMessage, error) {
	s.mu.Lock()
	current := s.connections[agentID]
	s.mu.Unlock()
	if current == nil {
		return nil, fmt.Errorf("agent is not connected")
	}
	message, _ := newEnvelope(messageType, "", payload)
	message.RequestID = requestID
	if message.RequestID == "" {
		message.RequestID = newRequestID()
	}

	response := make(chan commandResult, 1)
	current.mu.Lock()
	current.pending[message.RequestID] = response
	current.mu.Unlock()
	defer func() {
		current.mu.Lock()
		delete(current.pending, message.RequestID)
		current.mu.Unlock()
	}()
	if err := current.conn.WriteJSON(time.Now().Add(5*time.Second), message); err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-response:
		if result.err != nil {
			return nil, result.err
		}
		if result.messageType != responseType {
			return nil, fmt.Errorf("unexpected agent response %q", result.messageType)
		}
		return result.payload, nil
	}
}

func (s *Service) SendEvent(agentID, messageType string, payload any) error {
	s.mu.Lock()
	current := s.connections[agentID]
	s.mu.Unlock()
	if current == nil {
		return fmt.Errorf("agent is not connected")
	}
	message, err := newEnvelope(messageType, "", payload)
	if err != nil {
		return err
	}
	return current.conn.WriteJSON(time.Now().Add(5*time.Second), message)
}

func (s *Service) SendBinary(agentID string, data []byte) error {
	s.mu.Lock()
	current := s.connections[agentID]
	s.mu.Unlock()
	if current == nil {
		return fmt.Errorf("agent is not connected")
	}
	return current.conn.WriteBinary(time.Now().Add(5*time.Second), data)
}

func (s *Service) authenticated(r *http.Request) bool {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" {
		return false
	}
	expectedHash := sha256.Sum256([]byte(s.token))
	providedHash := sha256.Sum256([]byte(token))
	return subtle.ConstantTimeCompare(expectedHash[:], providedHash[:]) == 1
}

func (s *Service) handle(conn *transport.Connection) {
	var message envelope
	if err := conn.ReadJSON(time.Now().Add(s.registrationTimeout), &message); err != nil {
		return
	}
	if code, err := validateEnvelope(message); err != nil {
		s.writeError(conn, message.RequestID, code, err.Error(), false)
		return
	}
	if message.Type != "agent.register" {
		s.writeError(conn, message.RequestID, "INVALID_MESSAGE", "first message must be agent.register", false)
		return
	}
	var registration registerPayload
	if err := json.Unmarshal(message.Payload, &registration); err != nil || !validRegistration(registration) {
		s.writeError(conn, message.RequestID, "INVALID_MESSAGE", "invalid agent registration payload", false)
		return
	}

	connectionID, err := s.hosts.Register(host.Registration{
		AgentID: registration.AgentID, AgentVersion: registration.AgentVersion, Hostname: registration.Hostname,
		OS: registration.OS, Architecture: registration.Architecture,
	})
	if err != nil {
		s.writeError(conn, message.RequestID, "INTERNAL_ERROR", "failed to persist host registration", true)
		return
	}
	current := newPeer(conn)
	s.mu.Lock()
	previous := s.connections[registration.AgentID]
	s.connections[registration.AgentID] = current
	s.mu.Unlock()
	if previous != nil {
		previous.conn.Close()
	}
	defer func() {
		s.mu.Lock()
		if s.connections[registration.AgentID] == current {
			delete(s.connections, registration.AgentID)
		}
		s.mu.Unlock()
		current.failAll(fmt.Errorf("agent disconnected"))
		if s.terminalHandler != nil {
			s.terminalHandler.AgentDisconnected(registration.AgentID)
		}
		if s.chatHandler != nil {
			s.chatHandler.AgentDisconnected(registration.AgentID)
		}
		if err := s.hosts.Offline(registration.AgentID, connectionID); err != nil {
			s.logger.Warn("mark host offline failed", "agent_id", registration.AgentID, "error", err)
		}
	}()

	registered, _ := newEnvelope("agent.registered", message.RequestID, registeredPayload{
		AgentID: registration.AgentID, Accepted: true, HeartbeatIntervalSecond: int(s.heartbeatInterval / time.Second),
	})
	if err := conn.WriteJSON(time.Now().Add(5*time.Second), registered); err != nil {
		return
	}
	s.logger.Info("agent registered", "agent_id", registration.AgentID, "hostname", registration.Hostname)

	for {
		messageType, data, err := conn.ReadMessage(time.Now().Add(s.heartbeatTimeout))
		if err != nil {
			return
		}
		if messageType == gorilla.BinaryMessage {
			if s.terminalHandler == nil {
				continue
			}
			if err := s.terminalHandler.HandleAgentTerminal(registration.AgentID, data); err != nil {
				s.logger.Warn("handle agent terminal frame failed", "error", err)
			}
			continue
		}
		if messageType != gorilla.TextMessage {
			continue
		}
		message = envelope{}
		if err := json.Unmarshal(data, &message); err != nil {
			s.writeError(conn, "", "INVALID_MESSAGE", "invalid JSON message", false)
			continue
		}
		if code, err := validateEnvelope(message); err != nil {
			s.writeError(conn, message.RequestID, code, err.Error(), code != "PROTOCOL_VERSION_UNSUPPORTED")
			if code == "PROTOCOL_VERSION_UNSUPPORTED" {
				return
			}
			continue
		}
		if message.Type == "chat.event" {
			if message.RequestID != "" {
				s.writeError(conn, message.RequestID, "INVALID_MESSAGE", "chat.event must not include request_id", false)
				continue
			}
			if s.chatHandler != nil {
				if err := s.chatHandler.HandleAgentChatEvent(registration.AgentID, message.Payload); err != nil {
					s.logger.Warn("handle chat event failed", "error", err)
				}
			}
			continue
		}
		if current.deliver(message) {
			continue
		}
		if message.Type == "error" {
			s.logger.Warn("ignoring unmatched agent error", "request_id", message.RequestID)
			continue
		}
		if message.Type == "agent.heartbeat" {
			if !s.handleHeartbeat(conn, registration.AgentID, connectionID, message) {
				return
			}
			continue
		}
		if s.sessions != nil && (message.Type == "session.started" || message.Type == "session.stopped" ||
			message.Type == "session.exited" || message.Type == "session.list.result") {
			if err := s.sessions.HandleAgentEvent(registration.AgentID, message.Type, message.Payload); err != nil {
				s.logger.Warn("handle session event failed", "type", message.Type, "error", err)
			}
			continue
		}
		s.writeError(conn, message.RequestID, "INVALID_MESSAGE", fmt.Sprintf("unsupported message type %q", message.Type), false)
	}
}

func (s *Service) handleHeartbeat(conn *transport.Connection, agentID string, connectionID uint64, message envelope) bool {
	var heartbeat heartbeatPayload
	if err := json.Unmarshal(message.Payload, &heartbeat); err != nil || heartbeat.AgentID != agentID {
		s.writeError(conn, message.RequestID, "UNAUTHORIZED", "heartbeat agent identity mismatch", false)
		return false
	}
	if !s.hosts.Heartbeat(agentID, connectionID) {
		return false
	}
	ack, _ := newEnvelope("agent.heartbeat.ack", message.RequestID, heartbeatAckPayload{AgentID: agentID})
	return conn.WriteJSON(time.Now().Add(5*time.Second), ack) == nil
}

func validRegistration(registration registerPayload) bool {
	return registration.AgentID != "" && registration.AgentVersion != "" && registration.Hostname != "" &&
		registration.OS == "linux" && registration.Architecture != "" && registration.Capabilities != nil
}

func (s *Service) writeError(conn *transport.Connection, requestID, code, message string, retryable bool) {
	response, _ := newEnvelope("error", requestID, errorPayload{Code: code, Message: message, Retryable: retryable})
	_ = conn.WriteJSON(time.Now().Add(5*time.Second), response)
}
