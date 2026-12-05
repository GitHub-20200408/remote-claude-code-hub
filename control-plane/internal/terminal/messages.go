package terminal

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
	Cols          int    `json:"cols"`
	Rows          int    `json:"rows"`
	Token         string `json:"token,omitempty"`
}

type attachedPayload struct {
	SessionID      string `json:"session_id"`
	Reset          bool   `json:"reset"`
	LatestSequence uint64 `json:"latest_sequence"`
}

type resizePayload struct {
	SessionID string `json:"session_id"`
	Cols      int    `json:"cols"`
	Rows      int    `json:"rows"`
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
		ProtocolVersion: "1.0", MessageID: fmt.Sprintf("msg_terminal_%d_%d", time.Now().UnixNano(), messageSequence.Add(1)),
		RequestID: requestID, Type: messageType, Timestamp: time.Now().UTC(), Payload: encoded,
	}, nil
}

func validEnvelope(message envelope) bool {
	return message.ProtocolVersion == "1.0" && message.MessageID != "" && message.Type != "" &&
		!message.Timestamp.IsZero() && len(message.Payload) > 0
}

func validTerminalSize(cols, rows int) bool {
	return cols > 0 && cols <= 500 && rows > 0 && rows <= 200
}
