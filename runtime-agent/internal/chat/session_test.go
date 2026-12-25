package chat

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestChatProcessHelper(t *testing.T) {
	if os.Getenv("REMOTE_CLAUDE_CHAT_HELPER") != "1" {
		return
	}
	claudeSessionID := ""
	identityOption := ""
	for index, arg := range os.Args {
		if (arg == "--resume" || arg == "--session-id") && index+1 < len(os.Args) {
			identityOption = arg
			claudeSessionID = os.Args[index+1]
		}
	}
	reader := bufio.NewReader(os.Stdin)
	encoder := json.NewEncoder(os.Stdout)
	initialized := false
	longRunning := false
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			os.Exit(0)
		}
		var message struct {
			Type    string `json:"type"`
			Request struct {
				Subtype string `json:"subtype"`
			} `json:"request"`
			RequestID string `json:"request_id"`
			Message   struct {
				Content string `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(bytes.TrimSpace(line), &message) != nil {
			os.Exit(2)
		}
		if message.Type == "control_request" && message.Request.Subtype == "interrupt" {
			_ = encoder.Encode(map[string]any{"type": "control_response", "response": map[string]any{"request_id": message.RequestID, "subtype": "success"}})
			_ = encoder.Encode(map[string]any{"type": "result", "subtype": "error_during_execution", "is_error": true, "session_id": claudeSessionID})
			longRunning = false
			continue
		}
		if message.Type != "user" {
			continue
		}
		if !initialized {
			_ = encoder.Encode(map[string]any{"type": "system", "subtype": "init", "session_id": claudeSessionID, "model": identityOption})
			initialized = true
		}
		if message.Message.Content == "LONG" {
			_ = encoder.Encode(map[string]any{"type": "assistant", "session_id": claudeSessionID, "message": map[string]any{"id": "long", "content": []map[string]any{{"type": "text", "text": "working"}}}})
			longRunning = true
			continue
		}
		if longRunning {
			continue
		}
		_ = encoder.Encode(map[string]any{"type": "assistant", "session_id": claudeSessionID, "message": map[string]any{"id": "reply", "content": []map[string]any{{"type": "text", "text": "echo:" + message.Message.Content}}}})
		_ = encoder.Encode(map[string]any{"type": "result", "subtype": "success", "is_error": false, "session_id": claudeSessionID})
	}
}

func TestManagerSupportsPersistentTurnsAndInterrupt(t *testing.T) {
	manager := NewManager(os.Args[0], []string{"-test.run=TestChatProcessHelper", "--"}, []string{"REMOTE_CLAUDE_CHAT_HELPER=1"}, nil)
	events := make(chan Event, 128)
	exited := make(chan int, 1)
	started, err := manager.Start("session-1", t.TempDir(), testClaudeSessionID, true, Callbacks{
		OnEvent: func(_ *Session, event Event) { events <- event },
		OnExit:  func(_ *Session, code int) { exited <- code },
	})
	if err != nil {
		t.Fatal(err)
	}
	started.Activate()
	defer started.Stop()
	pid := started.PID()
	if err := started.Send("client-1", "hello"); err != nil {
		t.Fatal(err)
	}
	first := waitForEvent(t, events, EventCompleted)
	if first.Payload.(Completed).Subtype != "success" {
		t.Fatalf("first completion = %#v", first.Payload)
	}
	if err := started.Send("client-2", "second"); err != nil {
		t.Fatal(err)
	}
	second := waitForEvent(t, events, EventCompleted)
	if second.Payload.(Completed).Subtype != "success" || started.PID() != pid {
		t.Fatalf("second turn did not reuse the process: %#v", second.Payload)
	}

	if err := started.Send("client-3", "LONG"); err != nil {
		t.Fatal(err)
	}
	waitForEvent(t, events, EventAssistantMessage)
	if err := started.StopGeneration(); err != nil {
		t.Fatal(err)
	}
	interrupted := waitForEvent(t, events, EventCompleted)
	if interrupted.Payload.(Completed).Subtype != "error_during_execution" || started.PID() != pid {
		t.Fatalf("interrupt = %#v", interrupted.Payload)
	}
	if err := started.Send("client-4", "after-interrupt"); err != nil {
		t.Fatal(err)
	}
	if got := waitForEvent(t, events, EventCompleted).Payload.(Completed).Subtype; got != "success" {
		t.Fatalf("post-interrupt completion = %s", got)
	}
	manager.Close()
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Fatal("chat process did not exit after Close")
	}
}

func TestManagerStartsNewConversationWithSessionID(t *testing.T) {
	manager := NewManager(os.Args[0], []string{"-test.run=TestChatProcessHelper", "--"}, []string{"REMOTE_CLAUDE_CHAT_HELPER=1"}, nil)
	events := make(chan Event, 32)
	started, err := manager.Start("session-new", t.TempDir(), testClaudeSessionID, false, Callbacks{
		OnEvent: func(_ *Session, event Event) { events <- event },
	})
	if err != nil {
		t.Fatal(err)
	}
	started.Activate()
	defer manager.Close()
	if err := started.Send("client-new", "hello"); err != nil {
		t.Fatal(err)
	}
	var ready StatusChange
	for {
		ready = waitForEvent(t, events, EventStatusChange).Payload.(StatusChange)
		if ready.Status == "ready" {
			break
		}
	}
	if ready.Model != "--session-id" {
		t.Fatalf("new conversation identity option = %#v", ready)
	}
	if completed := waitForEvent(t, events, EventCompleted); completed.Payload.(Completed).Subtype != "success" {
		t.Fatalf("new conversation completion = %#v", completed.Payload)
	}
}

func TestManagerRejectsConcurrentGeneration(t *testing.T) {
	manager := NewManager(os.Args[0], []string{"-test.run=TestChatProcessHelper", "--"}, []string{"REMOTE_CLAUDE_CHAT_HELPER=1"}, nil)
	started, err := manager.Start("session-1", t.TempDir(), testClaudeSessionID, true, Callbacks{})
	if err != nil {
		t.Fatal(err)
	}
	started.Activate()
	defer manager.Close()
	if err := started.Send("client-1", "LONG"); err != nil {
		t.Fatal(err)
	}
	if err := started.Send("client-2", "busy"); !errorsIs(err, ErrBusy) {
		t.Fatalf("concurrent Send error = %v", err)
	}
	if err := started.StopGeneration(); err != nil {
		t.Fatal(err)
	}
}

func waitForEvent(t *testing.T, events <-chan Event, eventType EventType) Event {
	t.Helper()
	for {
		select {
		case event := <-events:
			if event.Type == eventType {
				return event
			}
			if event.Type == EventError {
				t.Fatalf("unexpected chat error: %#v", event.Payload)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for %s", eventType)
		}
	}
}

func errorsIs(err, target error) bool {
	return err != nil && (err == target || strings.Contains(err.Error(), target.Error()))
}
