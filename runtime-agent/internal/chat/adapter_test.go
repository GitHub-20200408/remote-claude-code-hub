package chat

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"testing"
)

const testClaudeSessionID = "11111111-1111-4111-8111-111111111111"

func TestDecodeEventMapsStableContentBlocks(t *testing.T) {
	input := []byte(`{"type":"assistant","session_id":"` + testClaudeSessionID + `","message":{"id":"message-1","content":[{"type":"text","text":"before"},{"type":"thinking","thinking":"private"},{"type":"tool_use","id":"tool-1","name":"Read","input":{"file_path":"/tmp/a"}}]}}`)
	events, err := decodeEvent(input, "session-1", testClaudeSessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].Type != EventAssistantMessage || events[1].Type != EventToolCall {
		t.Fatalf("events = %#v", events)
	}
	assistant := events[0].Payload.(AssistantMessage)
	if assistant.MessageID != "message-1" || assistant.BlockIndex != 0 || assistant.Text != "before" {
		t.Fatalf("assistant payload = %#v", assistant)
	}
	tool := events[1].Payload.(ToolCall)
	if tool.ToolUseID != "tool-1" || tool.BlockIndex != 2 || tool.Name != "Read" {
		t.Fatalf("tool payload = %#v", tool)
	}
	if !json.Valid(tool.Input) {
		t.Fatalf("tool input is invalid JSON: %s", tool.Input)
	}
}

func TestDecodeEventMapsToolResultAndCompletion(t *testing.T) {
	toolResult := []byte(`{"type":"user","session_id":"` + testClaudeSessionID + `","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tool-1","content":"file contents"}]}}`)
	events, err := decodeEvent(toolResult, "session-1", testClaudeSessionID)
	if err != nil || len(events) != 1 {
		t.Fatalf("decode tool result = %#v, %v", events, err)
	}
	result := events[0].Payload.(ToolResult)
	if result.ToolUseID != "tool-1" || result.Content != "file contents" || result.IsError {
		t.Fatalf("tool result = %#v", result)
	}
	completion, err := decodeEvent([]byte(`{"type":"result","subtype":"success","session_id":"`+testClaudeSessionID+`","is_error":false,"duration_ms":12,"num_turns":2}`), "session-1", testClaudeSessionID)
	if err != nil || len(completion) != 1 {
		t.Fatalf("decode completion = %#v, %v", completion, err)
	}
	if got := completion[0].Payload.(Completed); got.Subtype != "success" || got.DurationMS != 12 || got.NumTurns != 2 {
		t.Fatalf("completion = %#v", got)
	}
}

func TestDecodeEventMapsInitStatus(t *testing.T) {
	events, err := decodeEvent([]byte(`{"type":"system","subtype":"init","session_id":"`+testClaudeSessionID+`","model":"claude-test"}`), "session-1", testClaudeSessionID)
	if err != nil || len(events) != 1 {
		t.Fatalf("decode init = %#v, %v", events, err)
	}
	status, ok := events[0].Payload.(StatusChange)
	if events[0].Type != EventStatusChange || !ok || status.Status != "ready" || status.Model != "claude-test" {
		t.Fatalf("init status = %#v", events[0])
	}
}

func TestDecodeEventIgnoresPermissionDeniedStringMessage(t *testing.T) {
	frames := []string{
		`{"type":"assistant","session_id":"` + testClaudeSessionID + `","message":{"id":"message-edit","content":[{"type":"tool_use","id":"tool-edit","name":"Edit","input":{"file_path":"/tmp/tracked.txt","old_string":"BASE","new_string":"ONE"}}]}}`,
		`{"type":"system","subtype":"permission_denied","session_id":"` + testClaudeSessionID + `","tool_name":"Edit","tool_use_id":"tool-edit","message":"Claude requested permissions to write to /tmp/tracked.txt, but you haven't granted it yet."}`,
		`{"type":"user","session_id":"` + testClaudeSessionID + `","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tool-edit","content":"Permission denied","is_error":true}]}}`,
	}
	var eventTypes []EventType
	for _, frame := range frames {
		events, err := decodeEvent([]byte(frame), "session-1", testClaudeSessionID)
		if err != nil {
			t.Fatalf("decode frame failed: %v", err)
		}
		for _, event := range events {
			eventTypes = append(eventTypes, event.Type)
		}
	}
	if len(eventTypes) != 2 || eventTypes[0] != EventToolCall || eventTypes[1] != EventToolResult {
		t.Fatalf("event types = %v", eventTypes)
	}
}

func TestDecodeEventMapsAssistantStringMessage(t *testing.T) {
	const text = "Claude requested permissions to write to /tmp/tracked.txt, but you haven't granted it yet."
	input := []byte(`{"type":"assistant","session_id":"` + testClaudeSessionID + `","message":"` + text + `"}`)
	events, err := decodeEvent(input, "session-1", testClaudeSessionID)
	if err != nil || len(events) != 1 {
		t.Fatalf("decode assistant string message = %#v, %v", events, err)
	}
	assistant, ok := events[0].Payload.(AssistantMessage)
	if events[0].Type != EventAssistantMessage || !ok || assistant.MessageID == "" || assistant.BlockIndex != 0 || assistant.Text != text {
		t.Fatalf("assistant string payload = %#v", events[0])
	}
}

func TestChatInputIsBounded(t *testing.T) {
	oversized := bytes.Repeat([]byte{' '}, maxEventBytes+1)
	if _, err := decodeEvent(oversized, "session-1", testClaudeSessionID); err == nil {
		t.Fatal("oversized event was accepted")
	}
	reader := bufio.NewReaderSize(bytes.NewReader(oversized), 64*1024)
	if _, err := readLine(reader); err == nil {
		t.Fatal("oversized NDJSON line was accepted")
	}
}

func TestDecodeEventFiltersNoiseAndRejectsInvalidProtocol(t *testing.T) {
	for _, input := range []string{
		`{"type":"system","subtype":"thinking_tokens","session_id":"` + testClaudeSessionID + `"}`,
		`{"type":"user","session_id":"` + testClaudeSessionID + `","message":{"role":"user","content":"acknowledgement"}}`,
		`{"type":"control_response","response":{"subtype":"success"}}`,
	} {
		events, err := decodeEvent([]byte(input), "session-1", testClaudeSessionID)
		if err != nil || len(events) != 0 {
			t.Fatalf("decode noise = %#v, %v", events, err)
		}
	}
	if _, err := decodeEvent([]byte(`not-json`), "session-1", testClaudeSessionID); err == nil {
		t.Fatal("malformed NDJSON was accepted")
	}
	_, err := decodeEvent([]byte(`{"type":"result","session_id":"22222222-2222-4222-8222-222222222222"}`), "session-1", testClaudeSessionID)
	if !errors.Is(err, ErrSessionMismatch) {
		t.Fatalf("session mismatch error = %v", err)
	}
}
