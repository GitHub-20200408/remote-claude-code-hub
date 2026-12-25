package session

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/remote-claude-code-hub/runtime-agent/internal/chat"
	"github.com/remote-claude-code-hub/runtime-agent/internal/process"
	"github.com/remote-claude-code-hub/runtime-agent/internal/storage"
	"github.com/remote-claude-code-hub/runtime-agent/internal/terminal"
)

func TestSessionChatHelperProcess(t *testing.T) {
	if os.Getenv("REMOTE_CLAUDE_SESSION_CHAT_HELPER") != "1" {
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
	encoder := json.NewEncoder(os.Stdout)
	_ = encoder.Encode(map[string]any{"type": "system", "subtype": "init", "session_id": claudeSessionID, "model": identityOption})
	reader := bufio.NewReader(os.Stdin)
	longRunning := false
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			return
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
		if json.Unmarshal(line, &message) != nil {
			os.Exit(2)
		}
		if message.Type == "control_request" && message.Request.Subtype == "interrupt" {
			_ = encoder.Encode(map[string]any{"type": "control_response", "response": map[string]any{"request_id": message.RequestID, "subtype": "success"}})
			_ = encoder.Encode(map[string]any{"type": "result", "subtype": "error_during_execution", "is_error": true, "session_id": claudeSessionID})
			longRunning = false
			continue
		}
		if message.Type == "control_request" && message.Request.Subtype == "initialize" {
			_ = encoder.Encode(map[string]any{"type": "control_response", "response": map[string]any{
				"request_id": message.RequestID, "subtype": "success", "response": map[string]any{
					"commands": []map[string]any{{"name": "model", "description": "Change model"}, {"name": "usage", "description": "Show usage"}},
					"models":   []map[string]any{{"value": "sonnet", "resolved_model": "claude-sonnet-test", "display_name": "Sonnet"}},
				},
			}})
			continue
		}
		if message.Type == "control_request" && message.Request.Subtype == "set_model" {
			time.Sleep(100 * time.Millisecond)
			_ = encoder.Encode(map[string]any{"type": "control_response", "response": map[string]any{
				"request_id": message.RequestID, "subtype": "success", "response": map[string]any{"model": "claude-sonnet-test"},
			}})
			continue
		}
		if message.Type != "user" {
			continue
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

type chatModeEvents struct {
	mu     sync.Mutex
	all    []chat.Event
	events chan chat.Event
}

func newChatModeEvents() *chatModeEvents {
	return &chatModeEvents{events: make(chan chat.Event, 256)}
}

func (e *chatModeEvents) SendSessionEvent(messageType string, payload any) error {
	if messageType != "chat.event" {
		return nil
	}
	event, ok := payload.(chat.Event)
	if !ok {
		return errors.New("invalid chat event payload")
	}
	e.mu.Lock()
	e.all = append(e.all, event)
	e.mu.Unlock()
	e.events <- event
	return nil
}

func (e *chatModeEvents) contains(eventID string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, event := range e.all {
		if event.EventID == eventID {
			return true
		}
	}
	return false
}

type chatModeFixture struct {
	store     *Store
	processes *testProcessManager
	chats     *chat.Manager
	manager   *Manager
	registry  *fakeSessionRegistry
	inspector *fakeHistoryInspector
	events    *chatModeEvents
}

func newChatModeFixture(t *testing.T) *chatModeFixture {
	t.Helper()
	database, err := storage.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	fixture := &chatModeFixture{
		store: NewStore(database), processes: newTestProcessManager(),
		registry: &fakeSessionRegistry{sessions: make(map[int]string)}, inspector: &fakeHistoryInspector{has: true}, events: newChatModeEvents(),
	}
	fixture.chats = chat.NewManager(os.Args[0], []string{"-test.run=TestSessionChatHelperProcess", "--"}, []string{"REMOTE_CLAUDE_SESSION_CHAT_HELPER=1"}, nil)
	fixture.manager = newTestManager(t, fixture.store, fixture.processes, "claude", 5)
	fixture.manager.SetChatManager(fixture.chats)
	fixture.manager.SetSessionRegistry(fixture.registry)
	fixture.manager.SetHistoryInspector(fixture.inspector)
	fixture.manager.SetEventSink(fixture.events)
	t.Cleanup(func() {
		fixture.manager.Close()
		sessions, _ := fixture.store.List()
		for _, current := range sessions {
			fixture.manager.stopTracker(current.ID)
			started, err := fixture.processes.Manager.Stop(current.ID)
			if err == nil {
				select {
				case <-started.Done():
				case <-time.After(5 * time.Second):
					t.Errorf("timed out cleaning up terminal process for %s", current.ID)
				}
			}
		}
		if err := database.Close(); err != nil {
			t.Errorf("close test database: %v", err)
		}
	})
	return fixture
}

func (f *chatModeFixture) create(t *testing.T, sessionID string) Session {
	t.Helper()
	created, err := f.manager.Create(context.Background(), "create-"+sessionID, CreatePayload{SessionID: sessionID, WorkingDirectory: t.TempDir(), Command: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if created.Started == nil || created.Started.Mode != ModeTerminal {
		t.Fatalf("Create mode = %+v, want terminal", created.Started)
	}
	current, err := f.store.Get(sessionID)
	if err != nil {
		t.Fatal(err)
	}
	f.registry.set(*current.ProcessID, current.ClaudeSessionID)
	return current
}

func (f *chatModeFixture) switchMode(t *testing.T, sessionID string, mode Mode) SwitchModeAccepted {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	accepted, err := f.manager.SwitchMode(ctx, "switch-"+sessionID+"-"+string(mode)+"-"+time.Now().UTC().Format(time.RFC3339Nano), SwitchModePayload{SessionID: sessionID, Mode: mode})
	if err != nil {
		t.Fatal(err)
	}
	if !accepted.Accepted || accepted.Mode != mode {
		t.Fatalf("SwitchMode accepted = %+v", accepted)
	}
	return accepted
}

func TestManagerChatSwitchesModesSupportsTurnsAndFiltersOldGeneration(t *testing.T) {
	fixture := newChatModeFixture(t)
	const sessionID = "chat-mode-lifecycle"
	created := fixture.create(t, sessionID)
	oldTerminal, ok := fixture.processes.Get(sessionID)
	if !ok {
		t.Fatal("terminal process was not registered")
	}
	if _, err := fixture.manager.AttachChat(ChatAttachPayload{SessionID: sessionID}); protocolErrorCode(err) != "SESSION_MODE_MISMATCH" {
		t.Fatalf("chat.attach in terminal mode error = %v", err)
	}
	if len(fixture.processes.starts) != 1 {
		t.Fatal("mode-mismatched chat.attach started a process")
	}

	toChat := fixture.switchMode(t, sessionID, ModeChat)
	if toChat.ProcessID == nil || *toChat.ProcessID == oldTerminal.PID || toChat.State != StateRunning {
		t.Fatalf("Terminal to Chat result = %+v", toChat)
	}
	select {
	case <-oldTerminal.Done():
	default:
		t.Fatal("Terminal to Chat returned before the old process exited")
	}
	current, err := fixture.store.Get(sessionID)
	if err != nil || current.Mode != ModeChat || current.State != StateRunning || current.ClaudeSessionID != created.ClaudeSessionID {
		t.Fatalf("Chat session after switch = %+v, %v", current, err)
	}
	fixture.manager.trackerMu.Lock()
	_, tracked := fixture.manager.trackers[sessionID]
	fixture.manager.trackerMu.Unlock()
	if tracked {
		t.Fatal("Chat started a Terminal registry tracker")
	}
	if ready := waitChatModeEvent(t, fixture.events, chat.EventStatusChange); ready.Payload.(chat.StatusChange).Status != "ready" || ready.Payload.(chat.StatusChange).Model != "--resume" {
		t.Fatalf("initial Chat event = %+v", ready)
	}

	fixture.manager.chatMu.RLock()
	firstChat := fixture.manager.chatSessions[sessionID].session
	fixture.manager.chatMu.RUnlock()
	beforeAttach, _ := fixture.store.Get(sessionID)
	if _, err := fixture.manager.AttachChat(ChatAttachPayload{SessionID: sessionID}); err != nil {
		t.Fatal(err)
	}
	afterAttach, _ := fixture.store.Get(sessionID)
	if beforeAttach.UpdatedAt != afterAttach.UpdatedAt || *beforeAttach.ProcessID != *afterAttach.ProcessID {
		t.Fatal("chat.attach mutated the persisted session")
	}
	if _, err := fixture.manager.AttachTerminal(terminal.AttachPayload{SessionID: sessionID}); protocolErrorCode(err) != "SESSION_MODE_MISMATCH" {
		t.Fatalf("terminal.attach in Chat mode error = %v", err)
	}

	sameChat := fixture.switchMode(t, sessionID, ModeChat)
	if sameChat.ProcessID == nil || *sameChat.ProcessID != *toChat.ProcessID {
		t.Fatalf("same-mode Chat switch replaced the process: %+v", sameChat)
	}
	for index, text := range []string{"first", "second"} {
		accepted, err := fixture.manager.SendChat(ChatSendPayload{SessionID: sessionID, ClientMessageID: "client-" + text, Text: text})
		if err != nil || !accepted.Accepted {
			t.Fatalf("SendChat(%d) = %+v, %v", index, accepted, err)
		}
		completed := waitChatModeEvent(t, fixture.events, chat.EventCompleted)
		if completed.Payload.(chat.Completed).Subtype != "success" {
			t.Fatalf("turn %d completion = %+v", index, completed)
		}
		if current, _ := fixture.store.Get(sessionID); *current.ProcessID != *toChat.ProcessID {
			t.Fatal("persistent Chat turns changed the PID")
		}
	}

	if _, err := fixture.manager.SendChat(ChatSendPayload{SessionID: sessionID, ClientMessageID: "client-long", Text: "LONG"}); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.manager.SendChat(ChatSendPayload{SessionID: sessionID, ClientMessageID: "client-busy", Text: "busy"}); protocolErrorCode(err) != "CHAT_BUSY" {
		t.Fatalf("concurrent chat.send error = %v", err)
	}
	beforeInterrupt, _ := fixture.store.Get(sessionID)
	if _, err := fixture.manager.StopGeneration(ChatStopPayload{SessionID: sessionID}); err != nil {
		t.Fatal(err)
	}
	afterInterrupt, _ := fixture.store.Get(sessionID)
	if beforeInterrupt.State != afterInterrupt.State || *beforeInterrupt.ProcessID != *afterInterrupt.ProcessID || beforeInterrupt.UpdatedAt != afterInterrupt.UpdatedAt {
		t.Fatal("chat.stop changed Session state or process identity")
	}
	if completed := waitChatModeEvent(t, fixture.events, chat.EventCompleted); completed.Payload.(chat.Completed).Subtype != "error_during_execution" {
		t.Fatalf("interrupt completion = %+v", completed)
	}
	if _, err := fixture.manager.SendChat(ChatSendPayload{SessionID: sessionID, ClientMessageID: "client-after-interrupt", Text: "after-interrupt"}); err != nil {
		t.Fatal(err)
	}
	waitChatModeEvent(t, fixture.events, chat.EventCompleted)

	toTerminal := fixture.switchMode(t, sessionID, ModeTerminal)
	if toTerminal.ProcessID == nil || *toTerminal.ProcessID == *toChat.ProcessID {
		t.Fatalf("Chat to Terminal result = %+v", toTerminal)
	}
	select {
	case <-firstChat.Done():
	default:
		t.Fatal("Chat to Terminal returned before the old Chat exited")
	}
	current, _ = fixture.store.Get(sessionID)
	if current.Mode != ModeTerminal || current.ClaudeSessionID != created.ClaudeSessionID {
		t.Fatalf("Terminal session after switch = %+v", current)
	}
	if got := fixture.processes.starts[len(fixture.processes.starts)-1].extraArgs; len(got) != 2 || got[0] != "--resume" || got[1] != created.ClaudeSessionID {
		t.Fatalf("Chat to Terminal arguments = %v", got)
	}
	fixture.registry.set(*toTerminal.ProcessID, current.ClaudeSessionID)
	terminalStarts := len(fixture.processes.starts)
	fixture.switchMode(t, sessionID, ModeTerminal)
	if len(fixture.processes.starts) != terminalStarts {
		t.Fatal("same-mode Terminal switch started another process")
	}

	fixture.switchMode(t, sessionID, ModeChat)
	fixture.manager.chatMu.RLock()
	secondChat := fixture.manager.chatSessions[sessionID].session
	secondGeneration := fixture.manager.chatSessions[sessionID].generation
	fixture.manager.chatMu.RUnlock()
	if secondChat == firstChat || secondGeneration == firstChat.Generation() {
		t.Fatal("new Chat process reused the old generation")
	}
	waitChatModeEvent(t, fixture.events, chat.EventStatusChange)
	fixture.manager.handleChatEvent(firstChat, chat.Event{EventID: "stale-generation", SessionID: sessionID, Type: chat.EventError})
	if fixture.events.contains("stale-generation") {
		t.Fatal("old Chat generation emitted an event")
	}
	fixture.manager.handleChatExit(firstChat, 9)
	current, _ = fixture.store.Get(sessionID)
	if current.Mode != ModeChat || current.State != StateRunning || current.ProcessID == nil || *current.ProcessID != secondChat.PID() {
		t.Fatalf("old Chat exit changed the replacement: %+v", current)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := fixture.manager.Stop(ctx, "stop-final-chat", StopPayload{SessionID: sessionID}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-secondChat.Done():
	default:
		t.Fatal("Session Stop did not stop Chat")
	}
}

func TestManagerChatCommandsReturnCatalogAndAcceptBeforeCompletion(t *testing.T) {
	fixture := newChatModeFixture(t)
	const sessionID = "chat-commands"
	fixture.create(t, sessionID)
	fixture.switchMode(t, sessionID, ModeChat)
	waitChatModeEvent(t, fixture.events, chat.EventStatusChange)
	listed, err := fixture.manager.ListChatCommands(ChatCommandsListPayload{SessionID: sessionID})
	if err != nil || listed.SessionID != sessionID || len(listed.Commands) != 3 || len(listed.Models) != 1 {
		t.Fatalf("ListChatCommands = %+v, %v", listed, err)
	}
	if _, err := fixture.manager.ExecuteChatCommand(ChatCommandPayload{SessionID: sessionID, ClientCommandID: "invalid", Name: "model", Arguments: map[string]any{}}); protocolErrorCode(err) != "INVALID_MESSAGE" {
		t.Fatalf("invalid model command error = %v", err)
	}
	if _, err := fixture.manager.ExecuteChatCommand(ChatCommandPayload{SessionID: sessionID, ClientCommandID: "unknown", Name: "compact", Arguments: map[string]any{}}); protocolErrorCode(err) != "COMMAND_UNSUPPORTED" {
		t.Fatalf("unknown command error = %v", err)
	}
	accepted, err := fixture.manager.ExecuteChatCommand(ChatCommandPayload{SessionID: sessionID, ClientCommandID: "model-1", Name: "model", Arguments: map[string]any{"model": "sonnet"}})
	if err != nil || !accepted.Accepted || accepted.ClientCommandID != "model-1" {
		t.Fatalf("ExecuteChatCommand = %+v, %v", accepted, err)
	}
	select {
	case event := <-fixture.events.events:
		if event.Type == chat.EventCommandResult {
			t.Fatal("ExecuteChatCommand waited for asynchronous command completion")
		}
	default:
	}
	result := waitChatModeEvent(t, fixture.events, chat.EventCommandResult)
	if result.Payload.(chat.CommandResult).Status != "success" {
		t.Fatalf("command result = %#v", result.Payload)
	}
}

func TestChatCommandProtocolErrorMapping(t *testing.T) {
	for _, test := range []struct {
		err  error
		code string
	}{
		{chat.ErrCommandUnsupported, "COMMAND_UNSUPPORTED"},
		{chat.ErrCommandFailed, "CHAT_COMMAND_FAILED"},
		{chat.ErrCommandTimeout, "CHAT_COMMAND_TIMEOUT"},
		{chat.ErrBusy, "CHAT_BUSY"},
		{chat.ErrInvalidMessage, "INVALID_MESSAGE"},
	} {
		if code := protocolErrorCode(chatCommandProtocolError(test.err)); code != test.code {
			t.Fatalf("error %v mapped to %s, want %s", test.err, code, test.code)
		}
	}
}

func TestManagerChatStopRestartAndDeleteHistory(t *testing.T) {
	fixture := newChatModeFixture(t)
	const sessionID = "chat-stop-restart-delete"
	created := fixture.create(t, sessionID)
	accepted := fixture.switchMode(t, sessionID, ModeChat)
	firstChat, _ := fixture.chats.Get(sessionID)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := fixture.manager.Stop(ctx, "stop-chat", StopPayload{SessionID: sessionID}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-firstChat.Done():
	default:
		t.Fatal("Stop returned before Chat exited")
	}
	if _, err := fixture.manager.AttachChat(ChatAttachPayload{SessionID: sessionID}); protocolErrorCode(err) != "SESSION_NOT_RUNNING" {
		t.Fatalf("stopped chat.attach error = %v", err)
	}
	restarted, err := fixture.manager.Restart(ctx, "restart-chat", StopPayload{SessionID: sessionID})
	if err != nil || restarted.Started == nil || restarted.Started.Mode != ModeChat || restarted.Started.ProcessID == *accepted.ProcessID {
		t.Fatalf("Chat Restart = %+v, %v", restarted, err)
	}
	current, _ := fixture.store.Get(sessionID)
	if current.Mode != ModeChat || current.ClaudeSessionID != created.ClaudeSessionID {
		t.Fatalf("restarted Chat binding = %+v", current)
	}
	if len(fixture.processes.starts) != 1 {
		t.Fatal("Chat Restart started a Terminal process")
	}
	secondChat, _ := fixture.chats.Get(sessionID)
	cleaner := &fakeHistoryCleaner{}
	fixture.manager.SetHistoryCleaner(cleaner)
	deleted, err := fixture.manager.Delete(ctx, "delete-chat", DeletePayload{SessionID: sessionID, DeleteHistory: true})
	if err != nil || !deleted.HistoryDeleted {
		t.Fatalf("Delete Chat = %+v, %v", deleted, err)
	}
	select {
	case <-secondChat.Done():
	default:
		t.Fatal("Delete returned before Chat exited")
	}
	if len(cleaner.calls) != 1 || cleaner.calls[0].claudeSessionID != created.ClaudeSessionID {
		t.Fatalf("DeleteHistory calls = %+v", cleaner.calls)
	}
	if _, err := fixture.store.Get(sessionID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("deleted Chat lookup = %v", err)
	}
}

func TestManagerEmptyConversationUsesSessionIDAcrossModesAndRestart(t *testing.T) {
	fixture := newChatModeFixture(t)
	fixture.inspector.has = false
	const sessionID = "empty-conversation"
	created := fixture.create(t, sessionID)
	fixture.switchMode(t, sessionID, ModeChat)
	firstChat, _ := fixture.chats.Get(sessionID)
	if ready := waitChatModeEvent(t, fixture.events, chat.EventStatusChange).Payload.(chat.StatusChange); ready.Status != "ready" || ready.Model != "--session-id" {
		t.Fatalf("empty Chat start = %#v", ready)
	}
	current, _ := fixture.store.Get(sessionID)
	if current.ClaudeSessionID != created.ClaudeSessionID {
		t.Fatalf("empty Chat changed Claude UUID: %+v", current)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := fixture.manager.Stop(ctx, "stop-empty-chat", StopPayload{SessionID: sessionID}); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.manager.Restart(ctx, "restart-empty-chat", StopPayload{SessionID: sessionID}); err != nil {
		t.Fatal(err)
	}
	secondChat, _ := fixture.chats.Get(sessionID)
	if ready := waitChatModeEvent(t, fixture.events, chat.EventStatusChange).Payload.(chat.StatusChange); ready.Status != "ready" || ready.Model != "--session-id" {
		t.Fatalf("empty Chat Restart = %#v", ready)
	}
	fixture.switchMode(t, sessionID, ModeTerminal)
	select {
	case <-secondChat.Done():
	default:
		t.Fatal("empty Chat to Terminal returned before Chat exited")
	}
	starts := fixture.processes.starts
	last := starts[len(starts)-1]
	if len(last.extraArgs) != 2 || last.extraArgs[0] != "--session-id" || last.extraArgs[1] != created.ClaudeSessionID {
		t.Fatalf("empty Terminal start args = %+v", last.extraArgs)
	}
	current, _ = fixture.store.Get(sessionID)
	if current.Mode != ModeTerminal || current.State != StateRunning || current.ClaudeSessionID != created.ClaudeSessionID {
		t.Fatalf("empty Terminal after switch = %+v", current)
	}
	select {
	case <-firstChat.Done():
	default:
		t.Fatal("first empty Chat was not stopped")
	}
}

func TestManagerHistoryInspectionFailurePreservesCurrentProcess(t *testing.T) {
	fixture := newChatModeFixture(t)
	const sessionID = "history-inspection-failure"
	fixture.create(t, sessionID)
	oldTerminal, _ := fixture.processes.Get(sessionID)
	fixture.inspector.err = errors.New("history is unreadable")
	_, err := fixture.manager.SwitchMode(context.Background(), "switch-history-failure", SwitchModePayload{SessionID: sessionID, Mode: ModeChat})
	if protocolErrorCode(err) != "CLAUDE_SESSION_HISTORY_UNAVAILABLE" {
		t.Fatalf("history inspection error = %v", err)
	}
	select {
	case <-oldTerminal.Done():
		t.Fatal("history inspection failure stopped the current Terminal")
	default:
	}
	current, _ := fixture.store.Get(sessionID)
	if current.Mode != ModeTerminal || current.State != StateRunning {
		t.Fatalf("history inspection failure changed Session = %+v", current)
	}
	if len(fixture.processes.starts) != 1 {
		t.Fatal("history inspection failure started a replacement process")
	}
	if _, ok := fixture.chats.Get(sessionID); ok {
		t.Fatal("history inspection failure started Chat")
	}
}

func TestManagerSwitchModeStartFailureKeepsTargetFailed(t *testing.T) {
	fixture := newChatModeFixture(t)
	const sessionID = "chat-start-failure"
	fixture.create(t, sessionID)
	oldTerminal, _ := fixture.processes.Get(sessionID)
	fixture.manager.SetChatManager(chat.NewManager(filepath.Join(t.TempDir(), "missing-claude"), nil, nil, nil))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := fixture.manager.SwitchMode(ctx, "switch-chat-failure", SwitchModePayload{SessionID: sessionID, Mode: ModeChat})
	if protocolErrorCode(err) != "PROCESS_START_FAILED" {
		t.Fatalf("SwitchMode start error = %v", err)
	}
	select {
	case <-oldTerminal.Done():
	default:
		t.Fatal("failed target start left the old Terminal running")
	}
	current, _ := fixture.store.Get(sessionID)
	if current.Mode != ModeChat || current.State != StateFailed || current.ProcessID != nil {
		t.Fatalf("failed target Session = %+v", current)
	}
	if _, err := fixture.manager.AttachChat(ChatAttachPayload{SessionID: sessionID}); protocolErrorCode(err) != "SESSION_NOT_RUNNING" {
		t.Fatalf("failed chat.attach error = %v", err)
	}
	if _, err := fixture.manager.AttachTerminal(terminal.AttachPayload{SessionID: sessionID}); protocolErrorCode(err) != "SESSION_MODE_MISMATCH" {
		t.Fatalf("failed Chat terminal.attach error = %v", err)
	}
	same, err := fixture.manager.SwitchMode(ctx, "switch-chat-failed-same", SwitchModePayload{SessionID: sessionID, Mode: ModeChat})
	if err != nil || same.State != StateFailed || same.ProcessID != nil {
		t.Fatalf("same-mode failed Chat switch = %+v, %v", same, err)
	}
}

type uncertainStopProcessManager struct {
	*testProcessManager
}

func (m *uncertainStopProcessManager) Stop(string) (*process.Process, error) {
	return nil, errors.New("stop outcome is uncertain")
}

func TestManagerSwitchModeDoesNotStartTargetAfterUncertainStop(t *testing.T) {
	fixture := newChatModeFixture(t)
	const sessionID = "chat-uncertain-stop"
	fixture.create(t, sessionID)
	oldTerminal, _ := fixture.processes.Get(sessionID)
	fixture.manager.processes = &uncertainStopProcessManager{testProcessManager: fixture.processes}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := fixture.manager.SwitchMode(ctx, "switch-uncertain-stop", SwitchModePayload{SessionID: sessionID, Mode: ModeChat}); err == nil {
		t.Fatal("SwitchMode accepted an uncertain stop")
	}
	current, _ := fixture.store.Get(sessionID)
	if current.Mode != ModeTerminal || current.State != StateUnknown {
		t.Fatalf("Session after uncertain stop = %+v", current)
	}
	select {
	case <-oldTerminal.Done():
		t.Fatal("test stop failure unexpectedly stopped the Terminal")
	default:
	}
	if _, ok := fixture.chats.Get(sessionID); ok {
		t.Fatal("SwitchMode started Chat after an uncertain stop")
	}
}

func TestManagerSwitchModeRevalidatesWorkspaceBeforeStopping(t *testing.T) {
	fixture := newChatModeFixture(t)
	const sessionID = "chat-workspace-validation"
	workingDirectory := t.TempDir()
	if _, err := fixture.manager.Create(context.Background(), "create-"+sessionID, CreatePayload{SessionID: sessionID, WorkingDirectory: workingDirectory, Command: "claude"}); err != nil {
		t.Fatal(err)
	}
	current, _ := fixture.store.Get(sessionID)
	fixture.registry.set(*current.ProcessID, current.ClaudeSessionID)
	oldTerminal, _ := fixture.processes.Get(sessionID)
	if err := os.RemoveAll(workingDirectory); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.manager.SwitchMode(context.Background(), "switch-missing-workspace", SwitchModePayload{SessionID: sessionID, Mode: ModeChat}); protocolErrorCode(err) != "WORKSPACE_NOT_FOUND" {
		t.Fatalf("SwitchMode workspace error = %v", err)
	}
	current, _ = fixture.store.Get(sessionID)
	if current.Mode != ModeTerminal || current.State != StateRunning {
		t.Fatalf("workspace failure changed Session = %+v", current)
	}
	select {
	case <-oldTerminal.Done():
		t.Fatal("workspace validation failure stopped the Terminal")
	default:
	}
	if _, ok := fixture.chats.Get(sessionID); ok {
		t.Fatal("workspace validation failure started Chat")
	}
}

func TestManagerCloseStopsOnlyChatProcesses(t *testing.T) {
	fixture := newChatModeFixture(t)
	const terminalID = "close-terminal"
	const chatID = "close-chat"
	fixture.create(t, terminalID)
	fixture.create(t, chatID)
	accepted := fixture.switchMode(t, chatID, ModeChat)
	startedChat, _ := fixture.chats.Get(chatID)
	startedTerminal, _ := fixture.processes.Get(terminalID)
	fixture.manager.Close()
	select {
	case <-startedChat.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("Manager Close left a Chat process running")
	}
	select {
	case <-startedTerminal.Done():
		t.Fatal("Manager Close stopped a Terminal process")
	default:
	}
	if current, _ := fixture.processes.Get(terminalID); current == nil || current.PID != startedTerminal.PID {
		t.Fatal("Manager Close unregistered the Terminal process")
	}
	current, _ := fixture.store.Get(chatID)
	if current.Mode != ModeChat || current.ProcessID == nil || *current.ProcessID != *accepted.ProcessID {
		t.Fatalf("Manager Close changed Chat identity = %+v", current)
	}
}

func waitChatModeEvent(t *testing.T, events *chatModeEvents, eventType chat.EventType) chat.Event {
	t.Helper()
	for {
		select {
		case event := <-events.events:
			if event.Type == eventType {
				return event
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for %s", eventType)
		}
	}
}

func protocolErrorCode(err error) string {
	var protocolErr *ProtocolError
	if errors.As(err, &protocolErr) {
		return protocolErr.Code
	}
	return ""
}
