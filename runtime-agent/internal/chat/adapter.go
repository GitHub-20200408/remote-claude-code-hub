package chat

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"
)

const maxEventBytes = 4 * 1024 * 1024

var eventSequence atomic.Uint64

var ErrSessionMismatch = errors.New("claude session ID mismatch")

type wireMessage struct {
	Type            string          `json:"type"`
	Subtype         string          `json:"subtype"`
	SessionID       string          `json:"session_id"`
	Model           string          `json:"model"`
	Timestamp       time.Time       `json:"timestamp"`
	Message         json.RawMessage `json:"message"`
	Result          string          `json:"result"`
	IsError         bool            `json:"is_error"`
	DurationMS      int64           `json:"duration_ms"`
	NumTurns        int             `json:"num_turns"`
	TotalCostUSD    *float64        `json:"total_cost_usd"`
	Usage           *TokenUsage     `json:"usage"`
	ModelUsage      json.RawMessage `json:"model_usage"`
	ModelUsageCamel json.RawMessage `json:"modelUsage"`
}

type wireBody struct {
	ID      string          `json:"id"`
	Content json.RawMessage `json:"content"`
}

type wireBlock struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Text      string          `json:"text"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

func decodeEvent(data []byte, sessionID, expectedClaudeSessionID string) ([]Event, error) {
	if len(data) > maxEventBytes {
		return nil, fmt.Errorf("chat event exceeds %d bytes", maxEventBytes)
	}
	var message wireMessage
	if err := json.Unmarshal(data, &message); err != nil {
		return nil, fmt.Errorf("decode Claude NDJSON: %w", err)
	}
	newEvent := func(eventType EventType, payload any) Event {
		timestamp := message.Timestamp
		if timestamp.IsZero() {
			timestamp = time.Now().UTC()
		}
		return Event{EventID: newEventID(), SessionID: sessionID, Type: eventType, Timestamp: timestamp.UTC(), Payload: payload}
	}
	validateSession := func() error {
		if message.SessionID == "" || message.SessionID != expectedClaudeSessionID {
			return ErrSessionMismatch
		}
		return nil
	}

	switch message.Type {
	case "system":
		if message.Subtype != "init" {
			return nil, nil
		}
		if err := validateSession(); err != nil {
			return nil, err
		}
		return []Event{newEvent(EventStatusChange, StatusChange{Status: "ready", Model: message.Model})}, nil
	case "assistant":
		if err := validateSession(); err != nil {
			return nil, err
		}
		var body wireBody
		if err := json.Unmarshal(message.Message, &body); err != nil {
			var text string
			if stringErr := json.Unmarshal(message.Message, &text); stringErr != nil {
				return nil, err
			}
			if text == "" {
				return nil, nil
			}
			return []Event{newEvent(EventAssistantMessage, AssistantMessage{
				MessageID: newEventID(), BlockIndex: 0, Text: text,
			})}, nil
		}
		blocks, err := contentBlocks(message.Message)
		if err != nil {
			return nil, err
		}
		events := make([]Event, 0, len(blocks))
		for index, block := range blocks {
			switch block.Type {
			case "text":
				if block.Text != "" {
					events = append(events, newEvent(EventAssistantMessage, AssistantMessage{MessageID: body.ID, BlockIndex: index, Text: block.Text}))
				}
			case "tool_use":
				if block.ID == "" || block.Name == "" {
					return nil, errors.New("tool_use is missing id or name")
				}
				input := block.Input
				if len(input) == 0 {
					input = json.RawMessage(`{}`)
				}
				events = append(events, newEvent(EventToolCall, ToolCall{MessageID: body.ID, BlockIndex: index, ToolUseID: block.ID, Name: block.Name, Input: input}))
			}
		}
		return events, nil
	case "user":
		if err := validateSession(); err != nil {
			return nil, err
		}
		blocks, err := contentBlocks(message.Message)
		if err != nil {
			return nil, nil // User text acknowledgements are not tool results.
		}
		events := make([]Event, 0)
		for _, block := range blocks {
			if block.Type != "tool_result" {
				continue
			}
			if block.ToolUseID == "" {
				return nil, errors.New("tool_result is missing tool_use_id")
			}
			content, err := normalizeToolContent(block.Content)
			if err != nil {
				return nil, err
			}
			events = append(events, newEvent(EventToolResult, ToolResult{ToolUseID: block.ToolUseID, Content: content, IsError: block.IsError}))
		}
		return events, nil
	case "result":
		if err := validateSession(); err != nil {
			return nil, err
		}
		modelUsageRaw := message.ModelUsage
		if len(modelUsageRaw) == 0 {
			modelUsageRaw = message.ModelUsageCamel
		}
		modelUsage, err := decodeModelUsageMap(modelUsageRaw)
		if err != nil {
			return nil, fmt.Errorf("decode result model usage: %w", err)
		}
		return []Event{newEvent(EventCompleted, Completed{
			Subtype: message.Subtype, IsError: message.IsError, DurationMS: message.DurationMS, NumTurns: message.NumTurns,
			TotalCostUSD: message.TotalCostUSD, Usage: message.Usage, ModelUsage: modelUsage,
		})}, nil
	default:
		return nil, nil
	}
}

func contentBlocks(raw json.RawMessage) ([]wireBlock, error) {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, errors.New("message content is missing")
	}
	var body wireBody
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	if len(body.Content) == 0 {
		return nil, errors.New("message content is missing")
	}
	var blocks []wireBlock
	if err := json.Unmarshal(body.Content, &blocks); err != nil {
		return nil, err
	}
	return blocks, nil
}

func normalizeToolContent(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return "", nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text, nil
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return string(raw), nil
	}
	parts := make([]string, 0, len(blocks))
	for _, block := range blocks {
		if block.Type == "text" && block.Text != "" {
			parts = append(parts, block.Text)
		}
	}
	if len(parts) == 0 {
		return string(raw), nil
	}
	return strings.Join(parts, "\n"), nil
}

func newEventID() string {
	data := make([]byte, 16)
	if _, err := rand.Read(data); err == nil {
		return "evt_" + hex.EncodeToString(data)
	}
	return fmt.Sprintf("evt_%d_%d", time.Now().UnixNano(), eventSequence.Add(1))
}
