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

type Event struct {
	EventID   string    `json:"event_id"`
	SessionID string    `json:"session_id"`
	Type      EventType `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Payload   any       `json:"payload"`
}

type UserMessage struct {
	ClientMessageID string `json:"client_message_id"`
	ClaudeMessageID string `json:"claude_message_id"`
	Text            string `json:"text"`
}

type AssistantMessage struct {
	MessageID  string `json:"message_id"`
	BlockIndex int    `json:"block_index"`
	Text       string `json:"text"`
}

type ToolCall struct {
	MessageID  string          `json:"message_id"`
	BlockIndex int             `json:"block_index"`
	ToolUseID  string          `json:"tool_use_id"`
	Name       string          `json:"name"`
	Input      json.RawMessage `json:"input"`
}

type ToolResult struct {
	ToolUseID string `json:"tool_use_id"`
	Content   string `json:"content"`
	IsError   bool   `json:"is_error"`
}

type StatusChange struct {
	Status string `json:"status"`
	Model  string `json:"model,omitempty"`
}

type Error struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

type TokenUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
}

type Completed struct {
	Subtype      string                `json:"subtype"`
	IsError      bool                  `json:"is_error"`
	DurationMS   int64                 `json:"duration_ms"`
	NumTurns     int                   `json:"num_turns"`
	TotalCostUSD *float64              `json:"total_cost_usd,omitempty"`
	Usage        *TokenUsage           `json:"usage,omitempty"`
	ModelUsage   map[string]ModelUsage `json:"model_usage,omitempty"`
}
