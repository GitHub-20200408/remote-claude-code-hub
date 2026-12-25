package chat

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	gorilla "github.com/gorilla/websocket"
	"github.com/remote-claude-code-hub/control-plane/internal/host"
	"github.com/remote-claude-code-hub/control-plane/internal/session"
	"github.com/remote-claude-code-hub/control-plane/internal/storage/sqlite"
)

type recordedCommand struct {
	agentID      string
	messageType  string
	responseType string
	payload      any
}

type fakeAgentGateway struct {
	mu                      sync.Mutex
	commands                []recordedCommand
	onAttach                func()
	onSend                  func()
	commandsListResponse    json.RawMessage
	commandAcceptedResponse json.RawMessage
}

func (f *fakeAgentGateway) SendCommand(_ context.Context, _, agentID, messageType, responseType string, payload any) (json.RawMessage, error) {
	f.mu.Lock()
	f.commands = append(f.commands, recordedCommand{agentID: agentID, messageType: messageType, responseType: responseType, payload: payload})
	f.mu.Unlock()
	if agentID != "agent-1" {
		return nil, context.Canceled
	}
	switch messageType {
	case "chat.attach":
		if responseType != "chat.attached" {
			return nil, context.Canceled
		}
		request := payload.(agentAttachPayload)
		if f.onAttach != nil {
			f.onAttach()
		}
		return json.Marshal(attachedPayload{SessionID: request.SessionID})
	case "chat.send":
		if responseType != "chat.send.accepted" {
			return nil, context.Canceled
		}
		request := payload.(sendPayload)
		if f.onSend != nil {
			f.onSend()
		}
		return json.Marshal(sendAcceptedPayload{SessionID: request.SessionID, Accepted: true, ClientMessageID: request.ClientMessageID})
	case "chat.stop":
		if responseType != "chat.stop.accepted" {
			return nil, context.Canceled
		}
		request := payload.(stopPayload)
		return json.Marshal(stopAcceptedPayload{SessionID: request.SessionID, Accepted: true})
	case "chat.commands.list":
		if responseType != "chat.commands.list.result" {
			return nil, context.Canceled
		}
		request := payload.(commandsListPayload)
		if f.commandsListResponse != nil {
			return f.commandsListResponse, nil
		}
		return json.Marshal(commandsListResultPayload{
			SessionID: request.SessionID, Commands: []json.RawMessage{}, Models: []json.RawMessage{},
		})
	case "chat.command":
		if responseType != "chat.command.accepted" {
			return nil, context.Canceled
		}
		request := payload.(commandPayload)
		if f.commandAcceptedResponse != nil {
			return f.commandAcceptedResponse, nil
		}
		return json.Marshal(commandAcceptedPayload{SessionID: request.SessionID, Accepted: true, ClientCommandID: request.ClientCommandID})
	default:
		return nil, context.Canceled
	}
}

func TestGatewayRejectsInvalidOriginTokenAndMode(t *testing.T) {
	gateway, agents, _ := newTestGateway(t, "secret")
	server := httptest.NewServer(gateway)
	defer server.Close()

	header := http.Header{"Origin": []string{"https://attacker.invalid"}}
	conn, response, err := gorilla.DefaultDialer.Dial(websocketURL(server.URL), header)
	if err == nil {
		conn.Close()
		t.Fatal("cross-origin browser connection was accepted")
	}
	if response == nil || response.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin response = %+v", response)
	}

	conn = dialChat(t, server.URL)
	defer conn.Close()
	attach, _ := newEnvelope("chat.attach", "req-auth", attachPayload{SessionID: "session-1", Token: "wrong"})
	if err := conn.WriteJSON(attach); err != nil {
		t.Fatal(err)
	}
	assertChatError(t, conn, "UNAUTHORIZED")

	mismatch := dialChat(t, server.URL)
	defer mismatch.Close()
	attach, _ = newEnvelope("chat.attach", "req-mode", attachPayload{SessionID: "session-terminal", Token: "secret"})
	if err := mismatch.WriteJSON(attach); err != nil {
		t.Fatal(err)
	}
	assertChatError(t, mismatch, "SESSION_MODE_MISMATCH")
	agents.mu.Lock()
	commands := len(agents.commands)
	agents.mu.Unlock()
	if commands != 0 {
		t.Fatalf("rejected attaches sent %d agent commands", commands)
	}
}

func TestGatewayReplayPendingAndLiveEventsHaveNoGaps(t *testing.T) {
	gateway, agents, _ := newTestGateway(t, "secret")
	for _, event := range []Event{
		testEvent("event-1", "session-1", 0, `{"text":"one"}`),
		testEvent("event-2", "session-1", 0, `{"text":"two"}`),
	} {
		if err := gateway.HandleAgentChatEvent("agent-1", mustJSON(event)); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan struct{})
	var once sync.Once
	agents.onAttach = func() {
		once.Do(func() {
			go func() {
				defer close(done)
				for index := 3; index <= 20; index++ {
					event := testEvent("event-"+strconv.Itoa(index), "session-1", 0, `{"index":`+strconv.Itoa(index)+`}`)
					if err := gateway.HandleAgentChatEvent("agent-1", mustJSON(event)); err != nil {
						t.Errorf("append live event: %v", err)
						return
					}
				}
			}()
		})
	}
	server := httptest.NewServer(gateway)
	defer server.Close()
	conn := dialChat(t, server.URL)
	defer conn.Close()
	attach, _ := newEnvelope("chat.attach", "req-replay", attachPayload{SessionID: "session-1", AfterSequence: 1, Token: "secret"})
	if err := conn.WriteJSON(attach); err != nil {
		t.Fatal(err)
	}
	attached := readChatMessage(t, conn)
	if attached.Type != "chat.attached" {
		t.Fatalf("attach response = %+v", attached)
	}
	for expected := uint64(2); expected <= 20; expected++ {
		message := readChatMessage(t, conn)
		if message.Type != "chat.event" {
			t.Fatalf("event response = %+v", message)
		}
		var event Event
		if err := json.Unmarshal(message.Payload, &event); err != nil {
			t.Fatal(err)
		}
		if event.Sequence != expected || message.RequestID != "" {
			t.Fatalf("event sequence = %d, want %d; request_id=%q", event.Sequence, expected, message.RequestID)
		}
	}
	<-done

	resetConn := dialChat(t, server.URL)
	defer resetConn.Close()
	attach, _ = newEnvelope("chat.attach", "req-reset", attachPayload{SessionID: "session-1", AfterSequence: 99, Token: "secret"})
	if err := resetConn.WriteJSON(attach); err != nil {
		t.Fatal(err)
	}
	attached = readChatMessage(t, resetConn)
	var attachedBody attachedPayload
	if err := json.Unmarshal(attached.Payload, &attachedBody); err != nil {
		t.Fatal(err)
	}
	if !attachedBody.Reset || attachedBody.LatestSequence != 20 {
		t.Fatalf("ahead cursor attach = %+v", attachedBody)
	}
	for expected := uint64(1); expected <= 20; expected++ {
		message := readChatMessage(t, resetConn)
		var event Event
		if err := json.Unmarshal(message.Payload, &event); err != nil {
			t.Fatal(err)
		}
		if event.Sequence != expected {
			t.Fatalf("reset replay sequence = %d, want %d", event.Sequence, expected)
		}
	}
}

func TestGatewaySendAndStopUseAcceptedResponses(t *testing.T) {
	gateway, agents, _ := newTestGateway(t, "secret")
	agents.onSend = func() {
		event := testEvent("completed-1", "session-1", 0, `{"subtype":"success"}`)
		event.Type = EventCompleted
		if err := gateway.HandleAgentChatEvent("agent-1", mustJSON(event)); err != nil {
			t.Errorf("send completed event: %v", err)
		}
	}
	server := httptest.NewServer(gateway)
	defer server.Close()
	conn := dialChat(t, server.URL)
	defer conn.Close()
	attach, _ := newEnvelope("chat.attach", "req-attach", attachPayload{SessionID: "session-1", Token: "secret"})
	if err := conn.WriteJSON(attach); err != nil {
		t.Fatal(err)
	}
	if message := readChatMessage(t, conn); message.Type != "chat.attached" {
		t.Fatalf("attach response = %+v", message)
	}
	send, _ := newEnvelope("chat.send", "req-send", sendPayload{SessionID: "session-1", ClientMessageID: "client-1", Text: "hello"})
	if err := conn.WriteJSON(send); err != nil {
		t.Fatal(err)
	}
	var sawAccepted, sawCompleted bool
	for !sawAccepted || !sawCompleted {
		message := readChatMessage(t, conn)
		switch message.Type {
		case "chat.send.accepted":
			if message.RequestID != "req-send" {
				t.Fatalf("accepted request ID = %q", message.RequestID)
			}
			sawAccepted = true
		case "chat.event":
			var event Event
			_ = json.Unmarshal(message.Payload, &event)
			sawCompleted = event.Type == EventCompleted
		default:
			t.Fatalf("unexpected send response = %+v", message)
		}
	}
	stop, _ := newEnvelope("chat.stop", "req-stop", stopPayload{SessionID: "session-1"})
	if err := conn.WriteJSON(stop); err != nil {
		t.Fatal(err)
	}
	if message := readChatMessage(t, conn); message.Type != "chat.stop.accepted" || message.RequestID != "req-stop" {
		t.Fatalf("stop response = %+v", message)
	}

	agents.mu.Lock()
	commands := append([]recordedCommand(nil), agents.commands...)
	agents.mu.Unlock()
	if len(commands) != 3 || commands[0].messageType != "chat.attach" || commands[1].messageType != "chat.send" || commands[2].messageType != "chat.stop" {
		t.Fatalf("agent commands = %+v", commands)
	}
	encodedAttach, _ := json.Marshal(commands[0].payload)
	if strings.Contains(string(encodedAttach), "secret") || strings.Contains(string(encodedAttach), "after_sequence") {
		t.Fatalf("browser attach data leaked to agent: %s", encodedAttach)
	}
}

func TestGatewayForwardsCommandsListAndCommand(t *testing.T) {
	gateway, agents, _ := newTestGateway(t, "secret")
	agents.commandsListResponse = mustJSON(commandsListResultPayload{
		SessionID: "session-1",
		Commands: []json.RawMessage{mustJSON(map[string]any{
			"name": "model", "description": "Change model", "argument_hint": "<model>", "aliases": []string{}, "builtin": true,
		})},
		Models: []json.RawMessage{mustJSON(map[string]any{
			"value": "sonnet", "resolved_model": "claude-sonnet-4-5", "display_name": "Sonnet", "description": "Balanced",
		})},
	})
	server := httptest.NewServer(gateway)
	defer server.Close()
	conn := attachTestChat(t, server.URL)
	defer conn.Close()

	list, _ := newEnvelope("chat.commands.list", "req-list", commandsListPayload{SessionID: "session-1"})
	if err := conn.WriteJSON(list); err != nil {
		t.Fatal(err)
	}
	listMessage := readChatMessage(t, conn)
	if listMessage.Type != "chat.commands.list.result" || listMessage.RequestID != "req-list" {
		t.Fatalf("commands list response = %+v", listMessage)
	}
	var catalog commandsListResultPayload
	if err := json.Unmarshal(listMessage.Payload, &catalog); err != nil {
		t.Fatal(err)
	}
	if catalog.SessionID != "session-1" || len(catalog.Commands) != 1 || len(catalog.Models) != 1 {
		t.Fatalf("commands list payload = %+v", catalog)
	}
	var listedCommand struct {
		Name string `json:"name"`
	}
	var listedModel struct {
		Value string `json:"value"`
	}
	if err := json.Unmarshal(catalog.Commands[0], &listedCommand); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(catalog.Models[0], &listedModel); err != nil {
		t.Fatal(err)
	}
	if listedCommand.Name != "model" || listedModel.Value != "sonnet" {
		t.Fatalf("catalog entries = %s, %s", catalog.Commands[0], catalog.Models[0])
	}
	replay, latest, _, err := gateway.store.Replay("session-1", 0)
	if err != nil || latest != 0 || len(replay) != 0 {
		t.Fatalf("commands list was persisted: replay=%+v, latest=%d, err=%v", replay, latest, err)
	}

	command := commandPayload{
		SessionID: "session-1", ClientCommandID: "client-command-1", Name: "model", Arguments: mustJSON(map[string]any{"model": "sonnet"}),
	}
	request, _ := newEnvelope("chat.command", "req-command", command)
	if err := conn.WriteJSON(request); err != nil {
		t.Fatal(err)
	}
	acceptedMessage := readChatMessage(t, conn)
	var accepted commandAcceptedPayload
	if err := json.Unmarshal(acceptedMessage.Payload, &accepted); err != nil {
		t.Fatal(err)
	}
	if acceptedMessage.Type != "chat.command.accepted" || acceptedMessage.RequestID != "req-command" ||
		!accepted.Accepted || accepted.SessionID != "session-1" || accepted.ClientCommandID != command.ClientCommandID {
		t.Fatalf("command accepted response = %+v, payload=%+v", acceptedMessage, accepted)
	}

	event := testEvent("command-result-1", "session-1", 0, `{"client_command_id":"client-command-1","command":"model","status":"success","result":{"model":"claude-sonnet-4-5"}}`)
	event.Type = EventCommandResult
	if err := gateway.HandleAgentChatEvent("agent-1", mustJSON(event)); err != nil {
		t.Fatal(err)
	}
	eventMessage := readChatMessage(t, conn)
	var stored Event
	if err := json.Unmarshal(eventMessage.Payload, &stored); err != nil {
		t.Fatal(err)
	}
	if eventMessage.Type != "chat.event" || eventMessage.RequestID != "" || stored.Type != EventCommandResult || stored.Sequence != 1 {
		t.Fatalf("command result response = %+v, event=%+v", eventMessage, stored)
	}
	replay, latest, reset, err := gateway.store.Replay("session-1", 0)
	if err != nil || reset || latest != 1 || len(replay) != 1 || replay[0].EventID != event.EventID || replay[0].Type != EventCommandResult {
		t.Fatalf("command result replay = %+v, latest=%d, reset=%v, err=%v", replay, latest, reset, err)
	}

	agents.mu.Lock()
	commands := append([]recordedCommand(nil), agents.commands...)
	agents.mu.Unlock()
	if len(commands) != 3 || commands[1].messageType != "chat.commands.list" || commands[1].responseType != "chat.commands.list.result" ||
		commands[2].messageType != "chat.command" || commands[2].responseType != "chat.command.accepted" {
		t.Fatalf("agent commands = %+v", commands)
	}
	if commands[1].agentID != "agent-1" || commands[2].agentID != "agent-1" {
		t.Fatalf("command agent IDs = %+v", commands)
	}
	forwarded := commands[2].payload.(commandPayload)
	if forwarded.SessionID != command.SessionID || forwarded.ClientCommandID != command.ClientCommandID || forwarded.Name != command.Name ||
		string(forwarded.Arguments) != `{"model":"sonnet"}` {
		t.Fatalf("forwarded command = %+v", forwarded)
	}
}

func TestGatewayRejectsInvalidCommandResponses(t *testing.T) {
	catalog := func(sessionID string) json.RawMessage {
		return mustJSON(commandsListResultPayload{SessionID: sessionID, Commands: []json.RawMessage{}, Models: []json.RawMessage{}})
	}
	tests := []struct {
		name        string
		messageType string
		response    json.RawMessage
	}{
		{name: "list malformed JSON", messageType: "chat.commands.list", response: json.RawMessage(`{`)},
		{name: "list session mismatch", messageType: "chat.commands.list", response: catalog("other-session")},
		{name: "list commands null", messageType: "chat.commands.list", response: json.RawMessage(`{"session_id":"session-1","commands":null,"models":[]}`)},
		{name: "list commands object", messageType: "chat.commands.list", response: json.RawMessage(`{"session_id":"session-1","commands":{},"models":[]}`)},
		{name: "list models null", messageType: "chat.commands.list", response: json.RawMessage(`{"session_id":"session-1","commands":[],"models":null}`)},
		{name: "command not accepted", messageType: "chat.command", response: mustJSON(commandAcceptedPayload{SessionID: "session-1", Accepted: false, ClientCommandID: "client-command-1"})},
		{name: "command session mismatch", messageType: "chat.command", response: mustJSON(commandAcceptedPayload{SessionID: "other-session", Accepted: true, ClientCommandID: "client-command-1"})},
		{name: "command ID mismatch", messageType: "chat.command", response: mustJSON(commandAcceptedPayload{SessionID: "session-1", Accepted: true, ClientCommandID: "other-command"})},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			gateway, agents, _ := newTestGateway(t, "secret")
			if test.messageType == "chat.commands.list" {
				agents.commandsListResponse = test.response
			} else {
				agents.commandAcceptedResponse = test.response
			}
			server := httptest.NewServer(gateway)
			defer server.Close()
			conn := attachTestChat(t, server.URL)
			defer conn.Close()
			var payload any = commandPayload{
				SessionID: "session-1", ClientCommandID: "client-command-1", Name: "usage", Arguments: mustJSON(map[string]any{}),
			}
			if test.messageType == "chat.commands.list" {
				payload = commandsListPayload{SessionID: "session-1"}
			}
			request, _ := newEnvelope(test.messageType, "req-invalid-response", payload)
			if err := conn.WriteJSON(request); err != nil {
				t.Fatal(err)
			}
			assertChatError(t, conn, "INVALID_AGENT_RESPONSE")
		})
	}
}

func TestGatewayValidatesCommandPayloads(t *testing.T) {
	gateway, agents, _ := newTestGateway(t, "secret")
	server := httptest.NewServer(gateway)
	defer server.Close()
	conn := attachTestChat(t, server.URL)
	defer conn.Close()

	tests := []struct {
		messageType string
		payload     any
	}{
		{messageType: "chat.commands.list", payload: commandsListPayload{SessionID: "other-session"}},
		{messageType: "chat.command", payload: commandPayload{SessionID: "other-session", ClientCommandID: "client-1", Name: "usage", Arguments: mustJSON(map[string]any{})}},
		{messageType: "chat.command", payload: commandPayload{SessionID: "session-1", Name: "usage", Arguments: mustJSON(map[string]any{})}},
		{messageType: "chat.command", payload: commandPayload{SessionID: "session-1", ClientCommandID: "client-1", Arguments: mustJSON(map[string]any{})}},
		{messageType: "chat.command", payload: commandPayload{SessionID: "session-1", ClientCommandID: "client-1", Name: "usage"}},
		{messageType: "chat.command", payload: commandPayload{SessionID: "session-1", ClientCommandID: "client-1", Name: "usage", Arguments: json.RawMessage(`[]`)}},
	}
	for index, test := range tests {
		request, _ := newEnvelope(test.messageType, "req-invalid-payload-"+strconv.Itoa(index), test.payload)
		if err := conn.WriteJSON(request); err != nil {
			t.Fatal(err)
		}
		assertChatError(t, conn, "INVALID_MESSAGE")
	}
	agents.mu.Lock()
	commands := len(agents.commands)
	agents.mu.Unlock()
	if commands != 1 {
		t.Fatalf("invalid payloads produced agent commands: %d", commands)
	}
}

func TestGatewayCommandsRevalidateSessionOwnershipAndMode(t *testing.T) {
	for _, messageType := range []string{"chat.commands.list", "chat.command"} {
		for _, test := range []struct {
			name     string
			expected string
		}{
			{name: "host", expected: "SESSION_HOST_MISMATCH"},
			{name: "mode", expected: "SESSION_MODE_MISMATCH"},
		} {
			t.Run(messageType+"_"+test.name, func(t *testing.T) {
				gateway, agents, sessions := newTestGateway(t, "secret")
				server := httptest.NewServer(gateway)
				defer server.Close()
				conn := attachTestChat(t, server.URL)
				defer conn.Close()
				if test.name == "host" {
					hosts := host.NewManager(gateway.store.db)
					if _, err := hosts.Register(host.Registration{AgentID: "agent-2", AgentVersion: "1", Hostname: "other", OS: "linux", Architecture: "amd64"}); err != nil {
						t.Fatal(err)
					}
					if _, err := gateway.store.db.Exec("UPDATE sessions SET host_id = 'agent-2' WHERE id = 'session-1'"); err != nil {
						t.Fatal(err)
					}
				} else if err := sessions.ApplySwitchResult("session-1", session.ModeTerminal, session.StateStopped, nil); err != nil {
					t.Fatal(err)
				}
				var payload any = commandPayload{
					SessionID: "session-1", ClientCommandID: "client-command-1", Name: "usage", Arguments: mustJSON(map[string]any{}),
				}
				if messageType == "chat.commands.list" {
					payload = commandsListPayload{SessionID: "session-1"}
				}
				request, _ := newEnvelope(messageType, "req-stale-peer", payload)
				if err := conn.WriteJSON(request); err != nil {
					t.Fatal(err)
				}
				assertChatError(t, conn, test.expected)
				agents.mu.Lock()
				commands := len(agents.commands)
				agents.mu.Unlock()
				if commands != 1 {
					t.Fatalf("stale peer produced agent commands: %d", commands)
				}
			})
		}
	}
}

func TestGatewayValidatesEventsAndClosesWithoutFabricatingStopped(t *testing.T) {
	gateway, _, sessions := newTestGateway(t, "secret")
	event := testEvent("event-1", "session-1", 0, `{"text":"one"}`)
	if err := gateway.HandleAgentChatEvent("agent-2", mustJSON(event)); err == nil {
		t.Fatal("cross-host chat event was accepted")
	}
	if err := gateway.HandleAgentChatEvent("agent-1", mustJSON(event)); err != nil {
		t.Fatal(err)
	}
	changed := testEvent("event-1", "session-1", 0, `{"text":"changed"}`)
	if err := gateway.HandleAgentChatEvent("agent-1", mustJSON(changed)); !errors.Is(err, ErrEventConflict) {
		t.Fatalf("same ID with different content error = %v", err)
	}
	if err := sessions.ApplySwitchResult("session-1", session.ModeTerminal, session.StateStopped, nil); err != nil {
		t.Fatal(err)
	}
	late := testEvent("event-late", "session-1", 0, `{"text":"late"}`)
	if err := gateway.HandleAgentChatEvent("agent-1", mustJSON(late)); err == nil {
		t.Fatal("late event in terminal mode was accepted")
	}
	if err := sessions.ApplySwitchResult("session-1", session.ModeChat, session.StateRunning, intPointer(1234)); err != nil {
		t.Fatal(err)
	}
	if err := gateway.HandleAgentChatEvent("agent-1", mustJSON(late)); err != nil {
		t.Fatal(err)
	}
	_, latest, _, err := gateway.store.Replay("session-1", 0)
	if err != nil || latest != 2 {
		t.Fatalf("latest sequence after rejected events = %d, err=%v", latest, err)
	}

	server := httptest.NewServer(gateway)
	defer server.Close()
	conn := dialChat(t, server.URL)
	attach, _ := newEnvelope("chat.attach", "req-close", attachPayload{SessionID: "session-1", AfterSequence: 2, Token: "secret"})
	if err := conn.WriteJSON(attach); err != nil {
		t.Fatal(err)
	}
	if message := readChatMessage(t, conn); message.Type != "chat.attached" {
		t.Fatalf("attach response = %+v", message)
	}
	gateway.AgentDisconnected("agent-1")
	if err := conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	var response envelope
	if err := conn.ReadJSON(&response); err == nil {
		t.Fatalf("agent disconnect left chat peer open: %+v", response)
	}
	current, err := sessions.Get("session-1")
	if err != nil || current.State != session.StateRunning {
		t.Fatalf("agent disconnect fabricated a session state: %+v, err=%v", current, err)
	}
	_, latest, _, err = gateway.store.Replay("session-1", 0)
	if err != nil || latest != 2 {
		t.Fatalf("agent disconnect fabricated a chat event: latest=%d, err=%v", latest, err)
	}
	conn.Close()
}

func TestGatewayCloseSessionClosesBrowserPeer(t *testing.T) {
	gateway, _, _ := newTestGateway(t, "secret")
	server := httptest.NewServer(gateway)
	defer server.Close()
	conn := dialChat(t, server.URL)
	defer conn.Close()
	attach, _ := newEnvelope("chat.attach", "req-attach", attachPayload{SessionID: "session-1", Token: "secret"})
	if err := conn.WriteJSON(attach); err != nil {
		t.Fatal(err)
	}
	if message := readChatMessage(t, conn); message.Type != "chat.attached" {
		t.Fatalf("attach response = %+v", message)
	}
	gateway.CloseSession("session-1", "SESSION_MODE_SWITCHING", "session mode is switching")
	assertChatError(t, conn, "SESSION_MODE_SWITCHING")
	if err := conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	var message envelope
	if err := conn.ReadJSON(&message); err == nil {
		t.Fatalf("closed session peer remains open: %+v", message)
	}
}

func newTestGateway(t *testing.T, token string) (*Gateway, *fakeAgentGateway, *session.Store) {
	t.Helper()
	database, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	hosts := host.NewManager(database)
	if _, err := hosts.Register(host.Registration{AgentID: "agent-1", AgentVersion: "1", Hostname: "test", OS: "linux", Architecture: "amd64"}); err != nil {
		t.Fatal(err)
	}
	store := session.NewStore(database)
	now := time.Now().UTC()
	for _, current := range []session.Session{
		{ID: "session-1", RequestID: "request-1", HostID: "agent-1", Name: "Chat", Mode: session.ModeChat, State: session.StateRunning, WorkingDirectory: "/tmp", CreatedAt: now, UpdatedAt: now},
		{ID: "session-terminal", RequestID: "request-terminal", HostID: "agent-1", Name: "Terminal", Mode: session.ModeTerminal, State: session.StateRunning, WorkingDirectory: "/tmp", CreatedAt: now, UpdatedAt: now},
	} {
		if err := store.Create(current); err != nil {
			t.Fatal(err)
		}
	}
	agents := &fakeAgentGateway{}
	sessions := session.NewManager(store, hosts, nil)
	return NewGateway(NewStore(database), sessions, agents, token), agents, store
}

func attachTestChat(t *testing.T, serverURL string) *gorilla.Conn {
	t.Helper()
	conn := dialChat(t, serverURL)
	attach, _ := newEnvelope("chat.attach", "req-attach", attachPayload{SessionID: "session-1", Token: "secret"})
	if err := conn.WriteJSON(attach); err != nil {
		conn.Close()
		t.Fatal(err)
	}
	if message := readChatMessage(t, conn); message.Type != "chat.attached" {
		conn.Close()
		t.Fatalf("attach response = %+v", message)
	}
	return conn
}

func dialChat(t *testing.T, serverURL string) *gorilla.Conn {
	t.Helper()
	conn, _, err := gorilla.DefaultDialer.Dial(websocketURL(serverURL), nil)
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

func websocketURL(serverURL string) string {
	return "ws" + strings.TrimPrefix(serverURL, "http")
}

func readChatMessage(t *testing.T, conn *gorilla.Conn) envelope {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var message envelope
	if err := conn.ReadJSON(&message); err != nil {
		t.Fatal(err)
	}
	return message
}

func assertChatError(t *testing.T, conn *gorilla.Conn, code string) {
	t.Helper()
	message := readChatMessage(t, conn)
	var payload errorPayload
	if err := json.Unmarshal(message.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if message.Type != "error" || payload.Code != code {
		t.Fatalf("error response = %+v, payload=%+v; want %s", message, payload, code)
	}
}

func mustJSON(value any) json.RawMessage {
	encoded, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return encoded
}
