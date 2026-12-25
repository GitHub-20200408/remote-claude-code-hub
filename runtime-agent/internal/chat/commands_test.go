package chat

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestChatCommandProcessHelper(t *testing.T) {
	if os.Getenv("REMOTE_CLAUDE_COMMAND_HELPER") != "1" {
		return
	}
	if os.Getenv("CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING") != "true" || !commandLineContains("--replay-user-messages") {
		os.Exit(3)
	}
	claudeSessionID := ""
	for index, arg := range os.Args {
		if (arg == "--resume" || arg == "--session-id") && index+1 < len(os.Args) {
			claudeSessionID = os.Args[index+1]
		}
	}
	reader := bufio.NewReader(os.Stdin)
	encoder := json.NewEncoder(os.Stdout)
	success := func(requestID string, result any) error {
		return encoder.Encode(map[string]any{"type": "control_response", "response": map[string]any{
			"request_id": requestID, "subtype": "success", "response": result,
		}})
	}
	lateResponses := []map[string]any{}
	repeatedModel := false
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			return
		}
		var message struct {
			Type      string `json:"type"`
			RequestID string `json:"request_id"`
			UUID      string `json:"uuid"`
			Request   struct {
				Subtype       string `json:"subtype"`
				Model         string `json:"model"`
				UserMessageID string `json:"user_message_id"`
				DryRun        bool   `json:"dry_run"`
			} `json:"request"`
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(bytes.TrimSpace(line), &message) != nil {
			os.Exit(2)
		}
		if message.Type == "user" {
			_ = encoder.Encode(map[string]any{"type": "user", "uuid": message.UUID, "session_id": claudeSessionID, "message": map[string]any{"role": "user", "content": message.Message.Content}})
			_ = encoder.Encode(map[string]any{"type": "assistant", "session_id": claudeSessionID, "message": map[string]any{"id": "reply", "content": []map[string]any{{"type": "text", "text": "uuid:" + message.UUID}}}})
			_ = encoder.Encode(map[string]any{
				"type": "result", "subtype": "success", "is_error": false, "session_id": claudeSessionID, "duration_ms": 12, "num_turns": 1, "total_cost_usd": 0.25,
				"usage":      map[string]any{"input_tokens": 11, "output_tokens": 12, "cache_read_input_tokens": 13, "cache_creation_input_tokens": 14},
				"modelUsage": map[string]any{"claude-test": map[string]any{"inputTokens": 11, "outputTokens": 12, "cacheReadInputTokens": 13, "cacheCreationInputTokens": 14, "webSearchRequests": 2, "costUSD": 0.25, "contextWindow": 200000}},
			})
			continue
		}
		if message.Type != "control_request" {
			continue
		}
		if message.Request.Subtype == "interrupt" {
			_ = success(message.RequestID, map[string]any{})
			continue
		}
		if message.Request.Subtype == "initialize" {
			for _, late := range lateResponses {
				_ = encoder.Encode(late)
			}
			lateResponses = nil
			if os.Getenv("REMOTE_CLAUDE_COMMAND_TIMEOUT_INIT") == "1" {
				continue
			}
			commands := []map[string]any{
				{"name": "model", "description": "Change model", "argument_hint": "<model>"},
				{"name": "compact", "description": "Not supported by the Hub"},
			}
			if os.Getenv("REMOTE_CLAUDE_COMMAND_NO_USAGE") != "1" {
				commands = append(commands, map[string]any{"name": "usage", "description": "Show usage"})
			}
			_ = success(message.RequestID, map[string]any{
				"commands": commands,
				"models":   []map[string]any{{"value": "sonnet", "resolved_model": "claude-sonnet-test", "display_name": "Sonnet", "description": "Official model"}},
			})
			continue
		}
		if message.Request.Subtype == "set_model" {
			switch message.Request.Model {
			case "fail":
				_ = encoder.Encode(map[string]any{"type": "control_response", "response": map[string]any{
					"request_id": message.RequestID, "subtype": "error", "error": "unknown model", "error_code": "invalid_model",
				}})
			case "timeout":
				lateResponses = append(lateResponses, map[string]any{"type": "control_response", "response": map[string]any{
					"request_id": message.RequestID, "subtype": "success", "response": map[string]any{"model": "too-late"},
				}})
			case "exit":
				os.Exit(0)
			case "repeat":
				if repeatedModel {
					_ = encoder.Encode(map[string]any{"type": "control_response", "response": map[string]any{
						"request_id": message.RequestID, "subtype": "error", "error": "model command was executed twice",
					}})
				} else {
					repeatedModel = true
					_ = success(message.RequestID, map[string]any{"model": "resolved-repeat"})
				}
			default:
				if message.Request.Model == "slow" {
					time.Sleep(100 * time.Millisecond)
				}
				_ = success(message.RequestID, map[string]any{"model": "resolved-" + message.Request.Model})
			}
			continue
		}
		if message.Request.Subtype == "get_usage" {
			_ = success(message.RequestID, map[string]any{
				"session": map[string]any{
					"total_cost_usd": 1.5, "total_api_duration_ms": 1200, "total_duration_ms": 1500, "total_lines_added": 8, "total_lines_removed": 3,
					"model_usage": map[string]any{"claude-test": map[string]any{
						"inputTokens": 100, "outputTokens": 50, "cacheReadInputTokens": 40, "cacheCreationInputTokens": 30,
						"webSearchRequests": 2, "costUSD": 1.5, "contextWindow": 200000,
					}},
				},
				"subscription_type": "pro", "rate_limits_available": true, "rate_limits": map[string]any{"remaining": 42},
			})
			continue
		}
		if message.Request.Subtype == "rewind_files" {
			if message.Request.DryRun {
				_ = success(message.RequestID, map[string]any{"canRewind": true, "filesChanged": []string{"a.txt"}, "insertions": 2, "deletions": 1})
				continue
			}
			_ = encoder.Encode(map[string]any{"type": "system", "subtype": "init", "session_id": claudeSessionID, "model": "rewind-started"})
			time.Sleep(100 * time.Millisecond)
			_ = success(message.RequestID, map[string]any{"canRewind": true, "skippedLinks": 1})
			continue
		}
	}
}

func commandLineContains(want string) bool {
	for _, arg := range os.Args {
		if arg == want {
			return true
		}
	}
	return false
}

func startCommandTestSession(t *testing.T, extraEnvironment ...string) (*Manager, *Session, chan Event) {
	t.Helper()
	environment := append([]string{"REMOTE_CLAUDE_COMMAND_HELPER=1"}, extraEnvironment...)
	manager := NewManager(os.Args[0], []string{"-test.run=^TestChatCommandProcessHelper$", "--"}, environment, nil)
	events := make(chan Event, 256)
	started, err := manager.Start("commands", t.TempDir(), testClaudeSessionID, true, Callbacks{OnEvent: func(_ *Session, event Event) { events <- event }})
	if err != nil {
		t.Fatal(err)
	}
	started.controlTimeout = time.Second
	started.Activate()
	t.Cleanup(manager.Close)
	return manager, started, events
}

func TestListCommandsFiltersOfficialCatalogAndAlwaysDescribesRewind(t *testing.T) {
	_, started, _ := startCommandTestSession(t, "CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING=false")
	catalog, err := started.ListCommands()
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(catalog.Commands))
	for _, command := range catalog.Commands {
		names = append(names, command.Name)
		if command.Aliases == nil || !command.Builtin {
			t.Fatalf("descriptor is not protocol-complete: %#v", command)
		}
	}
	if !reflect.DeepEqual(names, []string{"model", "usage", "rewind"}) {
		t.Fatalf("command names = %v", names)
	}
	if !strings.Contains(catalog.Commands[2].Description, "files") || !strings.Contains(catalog.Commands[2].Description, "not reverted") {
		t.Fatalf("rewind description = %q", catalog.Commands[2].Description)
	}
	if len(catalog.Models) != 1 || catalog.Models[0].ResolvedModel != "claude-sonnet-test" || catalog.Models[0].DisplayName != "Sonnet" {
		t.Fatalf("models = %#v", catalog.Models)
	}
	encoded, err := json.Marshal(catalog)
	if err != nil || !bytes.Contains(encoded, []byte(`"argument_hint"`)) || !bytes.Contains(encoded, []byte(`"resolved_model"`)) {
		t.Fatalf("catalog JSON = %s, %v", encoded, err)
	}
}

func TestListCommandsHidesUsageWhenOfficialCatalogOmitsIt(t *testing.T) {
	_, started, events := startCommandTestSession(t, "REMOTE_CLAUDE_COMMAND_NO_USAGE=1")
	catalog, err := started.ListCommands()
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Commands) != 2 || catalog.Commands[0].Name != "model" || catalog.Commands[1].Name != "rewind" {
		t.Fatalf("commands = %#v", catalog.Commands)
	}
	if err := started.ExecuteCommand("usage-unsupported", "usage", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	result := waitForCommandResult(t, events, "usage-unsupported")
	if result.Status != "error" || result.Error == nil || result.Error.Code != "COMMAND_UNSUPPORTED" || result.Result != nil {
		t.Fatalf("unsupported usage result = %#v", result)
	}
}

func TestModelCommandSuccessFailureAndIdempotency(t *testing.T) {
	_, started, events := startCommandTestSession(t)
	if _, err := started.ListCommands(); err != nil {
		t.Fatal(err)
	}
	arguments := map[string]any{"model": "slow"}
	if err := started.ExecuteCommand("model-1", "model", arguments); err != nil {
		t.Fatal(err)
	}
	if err := started.ExecuteCommand("model-1", "model", arguments); err != nil {
		t.Fatalf("idempotent duplicate = %v", err)
	}
	if err := started.ExecuteCommand("model-1", "model", map[string]any{"model": "other"}); !errors.Is(err, ErrInvalidMessage) {
		t.Fatalf("different duplicate content error = %v", err)
	}
	result := waitForCommandResult(t, events, "model-1")
	if result.Status != "success" || result.Error != nil || result.Result.(ModelCommandResult).Model != "resolved-slow" {
		t.Fatalf("model result = %#v", result)
	}
	status := waitForEvent(t, events, EventStatusChange).Payload.(StatusChange)
	if status.Model != "resolved-slow" {
		t.Fatalf("model status = %#v", status)
	}
	if err := started.ExecuteCommand("model-failure", "model", map[string]any{"model": "fail"}); err != nil {
		t.Fatal(err)
	}
	failed := waitForCommandResult(t, events, "model-failure")
	if failed.Status != "error" || failed.Error == nil || failed.Error.Code != "CHAT_COMMAND_FAILED" || failed.Result != nil || !strings.Contains(failed.Error.Message, "unknown model") {
		t.Fatalf("model failure = %#v", failed)
	}
	if err := started.ExecuteCommand("model-1", "model", arguments); err != nil {
		t.Fatal(err)
	}
	if err := started.ExecuteCommand("usage-after-model", "usage", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	waitForCommandResult(t, events, "usage-after-model")
	deadline := time.After(150 * time.Millisecond)
	for {
		select {
		case event := <-events:
			if event.Type == EventCommandResult && event.Payload.(CommandResult).ClientCommandID == "model-1" {
				t.Fatal("idempotent model command executed more than once")
			}
		case <-deadline:
			return
		}
	}
}

func TestCompletedCommandDuplicateReplaysCachedResult(t *testing.T) {
	_, started, events := startCommandTestSession(t)
	arguments := map[string]any{"model": "repeat"}
	if err := started.ExecuteCommand("model-repeat", "model", arguments); err != nil {
		t.Fatal(err)
	}
	first := waitForCommandResult(t, events, "model-repeat")
	if first.Status != "success" || first.Result.(ModelCommandResult).Model != "resolved-repeat" {
		t.Fatalf("first model result = %#v", first)
	}
	if err := started.ExecuteCommand("model-repeat", "model", arguments); err != nil {
		t.Fatal(err)
	}
	second := waitForCommandResult(t, events, "model-repeat")
	if second.Status != "success" || second.Result.(ModelCommandResult).Model != "resolved-repeat" {
		t.Fatalf("cached duplicate result = %#v", second)
	}
}

func TestUsageCommandNormalizesOfficialFields(t *testing.T) {
	_, started, events := startCommandTestSession(t)
	if err := started.ExecuteCommand("usage-1", "usage", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	result := waitForCommandResult(t, events, "usage-1")
	if result.Status != "success" {
		t.Fatalf("usage result = %#v", result)
	}
	usage := result.Result.(UsageCommandResult)
	if usage.Session.TotalCostUSD != 1.5 || usage.Session.TotalAPIDurationMS != 1200 || usage.Session.TotalDurationMS != 1500 || usage.Session.TotalLinesAdded != 8 || usage.Session.TotalLinesRemoved != 3 {
		t.Fatalf("session usage = %#v", usage.Session)
	}
	model := usage.Session.ModelUsage["claude-test"]
	if model.InputTokens != 100 || model.OutputTokens != 50 || model.CacheReadInputTokens != 40 || model.CacheCreationInputTokens != 30 || model.WebSearchRequests != 2 || model.CostUSD != 1.5 || model.ContextWindow != 200000 {
		t.Fatalf("model usage = %#v", model)
	}
	if usage.SubscriptionType != "pro" || !usage.RateLimitsAvailable || !json.Valid(usage.RateLimits) {
		t.Fatalf("subscription usage = %#v", usage)
	}
}

func TestSendWritesCheckpointUUIDAndCompletionUsage(t *testing.T) {
	_, started, events := startCommandTestSession(t)
	if err := started.Send("client-uuid", "hello"); err != nil {
		t.Fatal(err)
	}
	user := waitForEvent(t, events, EventUserMessage).Payload.(UserMessage)
	parsed, err := uuid.Parse(user.ClaudeMessageID)
	if err != nil || parsed.String() != user.ClaudeMessageID {
		t.Fatalf("Claude message UUID = %q, %v", user.ClaudeMessageID, err)
	}
	assistant := waitForEvent(t, events, EventAssistantMessage).Payload.(AssistantMessage)
	if assistant.Text != "uuid:"+user.ClaudeMessageID {
		t.Fatalf("wire UUID acknowledgement = %#v", assistant)
	}
	completed := waitForEvent(t, events, EventCompleted).Payload.(Completed)
	if completed.TotalCostUSD == nil || *completed.TotalCostUSD != 0.25 || completed.Usage == nil || completed.Usage.InputTokens != 11 || completed.Usage.CacheCreationInputTokens != 14 {
		t.Fatalf("completion usage = %#v", completed)
	}
	if completed.ModelUsage["claude-test"].OutputTokens != 12 || completed.ModelUsage["claude-test"].CostUSD != 0.25 {
		t.Fatalf("completion model usage = %#v", completed.ModelUsage)
	}
	for {
		select {
		case event := <-events:
			if event.Type == EventUserMessage {
				t.Fatal("replayed user text acknowledgement emitted a duplicate user_message")
			}
		default:
			return
		}
	}
}

func TestRewindRunsDryAndActualAndBlocksGeneration(t *testing.T) {
	_, started, events := startCommandTestSession(t)
	userMessageID := uuid.NewString()
	arguments := map[string]any{"user_message_id": userMessageID, "confirmed": true}
	if err := started.ExecuteCommand("rewind-1", "rewind", arguments); err != nil {
		t.Fatal(err)
	}
	for {
		status := waitForEvent(t, events, EventStatusChange).Payload.(StatusChange)
		if status.Model == "rewind-started" {
			break
		}
	}
	if err := started.Send("busy-during-rewind", "not allowed"); !errors.Is(err, ErrBusy) {
		t.Fatalf("Send during rewind = %v", err)
	}
	if err := started.ExecuteCommand("rewind-2", "rewind", map[string]any{"user_message_id": uuid.NewString(), "confirmed": true}); !errors.Is(err, ErrBusy) {
		t.Fatalf("second rewind = %v", err)
	}
	if err := started.ExecuteCommand("rewind-1", "rewind", arguments); err != nil {
		t.Fatalf("same in-flight rewind was not idempotent: %v", err)
	}
	result := waitForCommandResult(t, events, "rewind-1")
	if result.Status != "success" {
		t.Fatalf("rewind result = %#v", result)
	}
	rewind := result.Result.(RewindResult)
	if rewind.UserMessageID != userMessageID || !rewind.CanRewind || !reflect.DeepEqual(rewind.FilesChanged, []string{"a.txt"}) || rewind.Insertions != 2 || rewind.Deletions != 1 || rewind.SkippedLinks != 1 {
		t.Fatalf("merged rewind result = %#v", rewind)
	}
	if err := started.ExecuteCommand("rewind-invalid", "rewind", map[string]any{"user_message_id": "not-a-uuid", "confirmed": true}); !errors.Is(err, ErrInvalidMessage) {
		t.Fatalf("invalid rewind UUID = %v", err)
	}
	if err := started.ExecuteCommand("rewind-noncanonical", "rewind", map[string]any{"user_message_id": strings.ReplaceAll(userMessageID, "-", ""), "confirmed": true}); !errors.Is(err, ErrInvalidMessage) {
		t.Fatalf("noncanonical rewind UUID = %v", err)
	}
	if err := started.ExecuteCommand("rewind-unconfirmed", "rewind", map[string]any{"user_message_id": userMessageID, "confirmed": false}); !errors.Is(err, ErrInvalidMessage) {
		t.Fatalf("unconfirmed rewind = %v", err)
	}
	if err := started.ExecuteCommand("usage-with-argument", "usage", map[string]any{"model": "unexpected"}); !errors.Is(err, ErrInvalidMessage) {
		t.Fatalf("usage argument = %v", err)
	}
	if err := started.Send("after-rewind", "allowed"); err != nil {
		t.Fatal(err)
	}
	waitForEvent(t, events, EventCompleted)
}

func TestControlRequestTimeoutAndLateResponseAreContained(t *testing.T) {
	_, started, events := startCommandTestSession(t)
	started.controlTimeout = 50 * time.Millisecond
	if _, err := started.ListCommands(); err != nil {
		t.Fatal(err)
	}
	if err := started.ExecuteCommand("model-timeout", "model", map[string]any{"model": "timeout"}); err != nil {
		t.Fatal(err)
	}
	result := waitForCommandResult(t, events, "model-timeout")
	if result.Status != "error" || result.Error == nil || result.Error.Code != "CHAT_COMMAND_TIMEOUT" || result.Result != nil {
		t.Fatalf("timeout result = %#v", result)
	}
	started.pendingMu.Lock()
	pending := len(started.pending)
	started.pendingMu.Unlock()
	if pending != 0 {
		t.Fatalf("pending requests after timeout = %d", pending)
	}
	started.handleControlResponse([]byte(`{"type":"control_response","response":{"request_id":"unknown","subtype":"success","response":{}}}`))
	if _, err := started.ListCommands(); err != nil {
		t.Fatalf("late response disrupted the next request: %v", err)
	}
	select {
	case event := <-events:
		if event.Type == EventCommandResult {
			t.Fatalf("late/unknown control response emitted a command result: %#v", event.Payload)
		}
	case <-time.After(50 * time.Millisecond):
	}
}

func TestListCommandsTimeout(t *testing.T) {
	_, started, _ := startCommandTestSession(t, "REMOTE_CLAUDE_COMMAND_TIMEOUT_INIT=1")
	started.controlTimeout = 50 * time.Millisecond
	if _, err := started.ListCommands(); !errors.Is(err, ErrCommandTimeout) {
		t.Fatalf("initialize timeout = %v", err)
	}
	started.pendingMu.Lock()
	defer started.pendingMu.Unlock()
	if len(started.pending) != 0 {
		t.Fatalf("initialize pending requests = %d", len(started.pending))
	}
}

func TestProcessExitFailsPendingCommandWithoutRetry(t *testing.T) {
	_, started, events := startCommandTestSession(t, "GORACE=atexit_sleep_ms=0")
	if _, err := started.ListCommands(); err != nil {
		t.Fatal(err)
	}
	pid := started.PID()
	if err := started.ExecuteCommand("model-exit", "model", map[string]any{"model": "exit"}); err != nil {
		t.Fatal(err)
	}
	result := waitForCommandResult(t, events, "model-exit")
	if result.Status != "error" || result.Error == nil || result.Error.Code != "CHAT_COMMAND_FAILED" || result.Result != nil {
		t.Fatalf("exit result = %#v, error = %#v", result, result.Error)
	}
	select {
	case <-started.Done():
	case <-time.After(time.Second):
		t.Fatal("process did not exit")
	}
	if started.PID() != pid {
		t.Fatal("command was retried in a new process")
	}
	started.pendingMu.Lock()
	defer started.pendingMu.Unlock()
	if len(started.pending) != 0 {
		t.Fatalf("pending requests after process exit = %d", len(started.pending))
	}
}

func waitForCommandResult(t *testing.T, events <-chan Event, clientCommandID string) CommandResult {
	t.Helper()
	for {
		select {
		case event := <-events:
			if event.Type != EventCommandResult {
				continue
			}
			result := event.Payload.(CommandResult)
			if result.ClientCommandID == clientCommandID {
				return result
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for command %s", clientCommandID)
		}
	}
}
