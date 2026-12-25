package chat

import (
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/remote-claude-code-hub/control-plane/internal/host"
	"github.com/remote-claude-code-hub/control-plane/internal/session"
	"github.com/remote-claude-code-hub/control-plane/internal/storage/sqlite"
)

func TestStoreAssignsSequencesAndReplaysIdempotently(t *testing.T) {
	database, sessions, store := newTestStore(t)
	defer database.Close()

	first := testEvent("event-1", "session-1", 1, `{"text":"first"}`)
	stored, duplicate, err := store.Append(first)
	if err != nil || duplicate || stored.Sequence != 1 {
		t.Fatalf("first Append() = %+v, duplicate=%v, err=%v", stored, duplicate, err)
	}
	second := testEvent("event-2", "session-1", 2, `{"text":"second"}`)
	stored, duplicate, err = store.Append(second)
	if err != nil || duplicate || stored.Sequence != 2 {
		t.Fatalf("second Append() = %+v, duplicate=%v, err=%v", stored, duplicate, err)
	}

	reordered := testEvent("event-1", "session-1", 1, `{ "text": "first" }`)
	stored, duplicate, err = store.Append(reordered)
	if err != nil || !duplicate || stored.Sequence != 1 {
		t.Fatalf("duplicate Append() = %+v, duplicate=%v, err=%v", stored, duplicate, err)
	}
	conflict := testEvent("event-1", "session-1", 1, `{"text":"changed"}`)
	if _, _, err := store.Append(conflict); !errors.Is(err, ErrEventConflict) {
		t.Fatalf("conflicting event error = %v", err)
	}
	third := testEvent("event-3", "session-1", 3, `{"text":"third"}`)
	stored, duplicate, err = store.Append(third)
	if err != nil || duplicate || stored.Sequence != 3 {
		t.Fatalf("third Append() = %+v, duplicate=%v, err=%v", stored, duplicate, err)
	}

	replay, latest, reset, err := store.Replay("session-1", 1)
	if err != nil || reset || latest != 3 || len(replay) != 2 || replay[0].Sequence != 2 || replay[1].Sequence != 3 {
		t.Fatalf("Replay(after=1) = %+v, latest=%d, reset=%v, err=%v", replay, latest, reset, err)
	}
	replay, latest, reset, err = store.Replay("session-1", 99)
	if err != nil || !reset || latest != 3 || len(replay) != 3 || replay[0].Sequence != 1 {
		t.Fatalf("Replay(ahead) = %+v, latest=%d, reset=%v, err=%v", replay, latest, reset, err)
	}

	if err := sessions.ApplySwitchResult("session-1", session.ModeTerminal, session.StateStopped, nil); err != nil {
		t.Fatal(err)
	}
	if err := sessions.ApplySwitchResult("session-1", session.ModeChat, session.StateRunning, intPointer(1234)); err != nil {
		t.Fatal(err)
	}
	fourth := testEvent("event-4", "session-1", 4, `{"text":"after switch"}`)
	stored, _, err = store.Append(fourth)
	if err != nil || stored.Sequence != 4 {
		t.Fatalf("sequence reset across mode switch: %+v, err=%v", stored, err)
	}

	other := testEvent("event-other", "session-2", 5, `{"text":"other session"}`)
	stored, _, err = store.Append(other)
	if err != nil || stored.Sequence != 1 {
		t.Fatalf("per-session sequence = %+v, err=%v", stored, err)
	}
	if err := sessions.Delete("session-1"); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := database.QueryRow("SELECT COUNT(1) FROM chat_events WHERE session_id = ?", "session-1").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("chat events remaining after session delete = %d", count)
	}
}

func TestStorePersistsAndReplaysCommandResult(t *testing.T) {
	database, _, store := newTestStore(t)
	defer database.Close()

	initial := testEvent("event-1", "session-1", 0, `{"text":"first"}`)
	if _, _, err := store.Append(initial); err != nil {
		t.Fatal(err)
	}
	result := testEvent("command-result-1", "session-1", 0, `{"client_command_id":"client-1","command":"usage","status":"success","result":{"usage":{}}}`)
	result.Type = EventCommandResult
	stored, duplicate, err := store.Append(result)
	if err != nil || duplicate || stored.Sequence != 2 || stored.Type != EventCommandResult {
		t.Fatalf("command result Append() = %+v, duplicate=%v, err=%v", stored, duplicate, err)
	}
	stored, duplicate, err = store.Append(result)
	if err != nil || !duplicate || stored.Sequence != 2 {
		t.Fatalf("duplicate command result Append() = %+v, duplicate=%v, err=%v", stored, duplicate, err)
	}
	replay, latest, reset, err := store.Replay("session-1", 1)
	if err != nil || reset || latest != 2 || len(replay) != 1 {
		t.Fatalf("command result Replay() = %+v, latest=%d, reset=%v, err=%v", replay, latest, reset, err)
	}
	if replay[0].EventID != result.EventID || replay[0].Type != EventCommandResult || replay[0].Sequence != 2 || string(replay[0].Payload) != string(result.Payload) {
		t.Fatalf("replayed command result = %+v", replay[0])
	}
}

func TestStoreDefaultsSessionModeToTerminal(t *testing.T) {
	database, sessions, _ := newTestStore(t)
	defer database.Close()
	current, err := sessions.Get("session-default")
	if err != nil || current.Mode != session.ModeTerminal {
		t.Fatalf("default session mode = %+v, err=%v", current, err)
	}
}

func newTestStore(t *testing.T) (*sql.DB, *session.Store, *Store) {
	t.Helper()
	database, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	hosts := host.NewManager(database)
	if _, err := hosts.Register(host.Registration{AgentID: "agent-1", AgentVersion: "1", Hostname: "test", OS: "linux", Architecture: "amd64"}); err != nil {
		database.Close()
		t.Fatal(err)
	}
	sessions := session.NewStore(database)
	now := time.Now().UTC()
	for _, current := range []session.Session{
		{ID: "session-1", RequestID: "request-1", HostID: "agent-1", Name: "One", Mode: session.ModeChat, State: session.StateRunning, WorkingDirectory: "/tmp", CreatedAt: now, UpdatedAt: now},
		{ID: "session-2", RequestID: "request-2", HostID: "agent-1", Name: "Two", Mode: session.ModeChat, State: session.StateRunning, WorkingDirectory: "/tmp", CreatedAt: now, UpdatedAt: now},
		{ID: "session-default", RequestID: "request-default", HostID: "agent-1", Name: "Default", State: session.StateStopped, WorkingDirectory: "/tmp", CreatedAt: now, UpdatedAt: now},
	} {
		if err := sessions.Create(current); err != nil {
			database.Close()
			t.Fatal(err)
		}
	}
	return database, sessions, NewStore(database)
}

func testEvent(eventID, sessionID string, sequence uint64, payload string) Event {
	return Event{
		EventID: eventID, SessionID: sessionID, Type: EventAssistantMessage,
		Timestamp: time.Date(2026, 12, 7, 10, 0, int(sequence), 0, time.UTC), Payload: json.RawMessage(payload), Sequence: sequence,
	}
}

func intPointer(value int) *int {
	return &value
}
