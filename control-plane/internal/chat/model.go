package chat

import (
	"encoding/json"
	"time"
)

type EventType string

const (
	EventUserMessage      EventType = "user_message"
	EventAssistantMessage EventType = "assistant_message"
	EventToolCall         EventType = "tool_call"
	EventToolResult       EventType = "tool_result"
	EventStatusChange     EventType = "status_change"
	EventError            EventType = "error"
	EventCompleted        EventType = "completed"
	EventCommandResult    EventType = "command_result"
)

func (t EventType) Valid() bool {
	switch t {
	case EventUserMessage, EventAssistantMessage, EventToolCall, EventToolResult, EventStatusChange, EventError, EventCompleted, EventCommandResult:
		return true
	default:
		return false
	}
}

type Event struct {
	EventID   string          `json:"event_id"`
	SessionID string          `json:"session_id"`
	Type      EventType       `json:"type"`
	Timestamp time.Time       `json:"timestamp"`
	Payload   json.RawMessage `json:"payload"`
	Sequence  uint64          `json:"sequence,omitempty"`
}
