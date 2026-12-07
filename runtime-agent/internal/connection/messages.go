package connection

import (
	"encoding/json"
	"fmt"
	"sync/atomic"
	"time"
)

const protocolVersion = "1.0"

var messageSequence atomic.Uint64

type envelope struct {
	ProtocolVersion string          `json:"protocol_version"`
	MessageID       string          `json:"message_id"`
	RequestID       string          `json:"request_id,omitempty"`
	Type            string          `json:"type"`
	Timestamp       time.Time       `json:"timestamp"`
	Payload         json.RawMessage `json:"payload"`
}

type registerPayload struct {
	AgentID      string   `json:"agent_id"`
	AgentVersion string   `json:"agent_version"`
	Hostname     string   `json:"hostname"`
	OS           string   `json:"os"`
	Architecture string   `json:"architecture"`
	Capabilities []string `json:"capabilities"`
}

type registeredPayload struct {
	AgentID                  string `json:"agent_id"`
	Accepted                 bool   `json:"accepted"`
	HeartbeatIntervalSeconds int    `json:"heartbeat_interval_seconds"`
}

type heartbeatPayload struct {
	AgentID       string `json:"agent_id"`
	SessionCount  int    `json:"session_count"`
	UptimeSeconds int64  `json:"uptime_seconds"`
}

type heartbeatAckPayload struct {
	AgentID string `json:"agent_id"`
}

type errorPayload struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

type workspaceValidatePayload struct {
	Path string `json:"path"`
}

type workspaceValidateResult struct {
	Path  string `json:"path"`
	Valid bool   `json:"valid"`
}

type workspaceListResult struct {
	Paths []string `json:"paths"`
}

func newEnvelope(messageType, requestID string, payload any) (envelope, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return envelope{}, fmt.Errorf("marshal payload: %w", err)
	}
	return envelope{
		ProtocolVersion: protocolVersion,
		MessageID:       fmt.Sprintf("msg_%d_%d", time.Now().UnixNano(), messageSequence.Add(1)),
		RequestID:       requestID,
		Type:            messageType,
		Timestamp:       time.Now().UTC(),
		Payload:         encoded,
	}, nil
}

func validateEnvelope(message envelope) error {
	if message.ProtocolVersion != protocolVersion {
		return fmt.Errorf("unsupported protocol version %q", message.ProtocolVersion)
	}
	if message.MessageID == "" || message.Type == "" || message.Timestamp.IsZero() || len(message.Payload) == 0 {
		return fmt.Errorf("missing required envelope fields")
	}
	return nil
}
