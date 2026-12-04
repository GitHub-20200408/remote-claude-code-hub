package agent

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/remote-claude-code-hub/control-plane/internal/host"
	transport "github.com/remote-claude-code-hub/control-plane/internal/websocket"
)

type Service struct {
	logger              *slog.Logger
	hosts               *host.Manager
	token               string
	heartbeatInterval   time.Duration
	heartbeatTimeout    time.Duration
	registrationTimeout time.Duration
}

func NewService(logger *slog.Logger, hosts *host.Manager, token string) *Service {
	return &Service{
		logger:              logger,
		hosts:               hosts,
		token:               token,
		heartbeatInterval:   15 * time.Second,
		heartbeatTimeout:    45 * time.Second,
		registrationTimeout: 10 * time.Second,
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
		s.logger.Debug("read agent registration failed", "error", err)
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

	connectionID := s.hosts.Register(host.Registration{
		AgentID:      registration.AgentID,
		AgentVersion: registration.AgentVersion,
		Hostname:     registration.Hostname,
		OS:           registration.OS,
		Architecture: registration.Architecture,
	})
	defer s.hosts.Offline(registration.AgentID, connectionID)

	registered, _ := newEnvelope("agent.registered", message.RequestID, registeredPayload{
		AgentID:                 registration.AgentID,
		Accepted:                true,
		HeartbeatIntervalSecond: int(s.heartbeatInterval / time.Second),
	})
	if err := conn.WriteJSON(time.Now().Add(5*time.Second), registered); err != nil {
		return
	}
	s.logger.Info("agent registered", "agent_id", registration.AgentID, "hostname", registration.Hostname)
	defer s.logger.Info("agent disconnected", "agent_id", registration.AgentID)

	for {
		message = envelope{}
		if err := conn.ReadJSON(time.Now().Add(s.heartbeatTimeout), &message); err != nil {
			s.logger.Debug("agent connection closed", "agent_id", registration.AgentID, "error", err)
			return
		}
		if code, err := validateEnvelope(message); err != nil {
			s.writeError(conn, message.RequestID, code, err.Error(), code != "PROTOCOL_VERSION_UNSUPPORTED")
			if code == "PROTOCOL_VERSION_UNSUPPORTED" {
				return
			}
			continue
		}
		if message.Type != "agent.heartbeat" {
			s.writeError(conn, message.RequestID, "INVALID_MESSAGE", fmt.Sprintf("unsupported message type %q", message.Type), false)
			continue
		}

		var heartbeat heartbeatPayload
		if err := json.Unmarshal(message.Payload, &heartbeat); err != nil || heartbeat.AgentID != registration.AgentID {
			s.writeError(conn, message.RequestID, "UNAUTHORIZED", "heartbeat agent identity mismatch", false)
			return
		}
		if !s.hosts.Heartbeat(registration.AgentID, connectionID) {
			return
		}
		ack, _ := newEnvelope("agent.heartbeat.ack", message.RequestID, heartbeatAckPayload{AgentID: registration.AgentID})
		if err := conn.WriteJSON(time.Now().Add(5*time.Second), ack); err != nil {
			return
		}
	}
}

func validRegistration(registration registerPayload) bool {
	return registration.AgentID != "" &&
		registration.AgentVersion != "" &&
		registration.Hostname != "" &&
		registration.OS == "linux" &&
		registration.Architecture != "" &&
		registration.Capabilities != nil
}

func (s *Service) writeError(conn *transport.Connection, requestID, code, message string, retryable bool) {
	response, _ := newEnvelope("error", requestID, errorPayload{Code: code, Message: message, Retryable: retryable})
	if err := conn.WriteJSON(time.Now().Add(5*time.Second), response); err != nil {
		s.logger.Debug("write protocol error failed", "error", err)
	}
}
