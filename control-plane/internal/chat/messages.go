package chat

import (
	"encoding/json"
	"fmt"
	"sync/atomic"
	"time"
)

var messageSequence atomic.Uint64

type envelope struct {
	ProtocolVersion string          `json:"protocol_version"`
	MessageID       string          `json:"message_id"`
	RequestID       string          `json:"request_id,omitempty"`
	Type            string          `json:"type"`
	Timestamp       time.Time       `json:"timestamp"`
	Payload         json.RawMessage `json:"payload"`
}

type attachPayload struct {
	SessionID     string `json:"session_id"`
	AfterSequence uint64 `json:"after_sequence"`
	Token         string `json:"token,omitempty"`
}

type agentAttachPayload struct {
	SessionID string `json:"session_id"`
}

type attachedPayload struct {
	SessionID      string `json:"session_id"`
	Reset          bool   `json:"reset"`
	LatestSequence uint64 `json:"latest_sequence"`
}

type sendPayload struct {
	SessionID       string `json:"session_id"`
	ClientMessageID string `json:"client_message_id"`
	Text            string `json:"text"`
}

type sendAcceptedPayload struct {
	SessionID       string `json:"session_id"`
	Accepted        bool   `json:"accepted"`
	ClientMessageID string `json:"client_message_id"`
}

type stopPayload struct {
	SessionID string `json:"session_id"`
}

type stopAcceptedPayload struct {
	SessionID string `json:"session_id"`
	Accepted  bool   `json:"accepted"`
}

type commandsListPayload struct {
	SessionID string `json:"session_id"`
}

type commandsListResultPayload struct {
	SessionID string            `json:"session_id"`
	Commands  []json.RawMessage `json:"commands"`
	Models    []json.RawMessage `json:"models"`
}

type commandPayload struct {
	SessionID       string          `json:"session_id"`
	ClientCommandID string          `json:"client_command_id"`
	Name            string          `json:"name"`
	Arguments       json.RawMessage `json:"arguments"`
}

type commandAcceptedPayload struct {
	SessionID       string `json:"session_id"`
	Accepted        bool   `json:"accepted"`
	ClientCommandID string `json:"client_command_id"`
}

type detachPayload struct {
	SessionID string `json:"session_id"`
}

type errorPayload struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

func newEnvelope(messageType, requestID string, payload any) (envelope, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return envelope{}, err
	}
	return envelope{
		ProtocolVersion: "1.0", MessageID: fmt.Sprintf("msg_chat_%d_%d", time.Now().UnixNano(), messageSequence.Add(1)),
		RequestID: requestID, Type: messageType, Timestamp: time.Now().UTC(), Payload: encoded,
	}, nil
}

func validEnvelope(message envelope) bool {
	return message.ProtocolVersion == "1.0" && message.MessageID != "" && message.Type != "" &&
		!message.Timestamp.IsZero() && len(message.Payload) > 0
}

func decodeAttachPayload(data json.RawMessage) (attachPayload, error) {
	var wire struct {
		SessionID     string  `json:"session_id"`
		AfterSequence *uint64 `json:"after_sequence"`
		Token         string  `json:"token,omitempty"`
	}
	if err := json.Unmarshal(data, &wire); err != nil || wire.SessionID == "" || wire.AfterSequence == nil {
		return attachPayload{}, fmt.Errorf("invalid chat.attach payload")
	}
	return attachPayload{SessionID: wire.SessionID, AfterSequence: *wire.AfterSequence, Token: wire.Token}, nil
}
