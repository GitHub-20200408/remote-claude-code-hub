package sqlite

import (
	"database/sql"
	"testing"
	"time"

	"github.com/remote-claude-code-hub/control-plane/internal/storage"
)

func TestChatCommandMigrationPreservesEventsAndConstraints(t *testing.T) {
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	database.SetMaxOpenConns(1)
	if _, err := database.Exec("PRAGMA foreign_keys = ON"); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	for _, version := range []string{"001_init.sql", "002_workspaces.sql", "003_chat.sql"} {
		contents, err := storage.MigrationFiles.ReadFile("migrations/" + version)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := database.Exec(string(contents)); err != nil {
			t.Fatal(err)
		}
		if _, err := database.Exec("INSERT INTO schema_migrations (version, applied_at) VALUES (?, CURRENT_TIMESTAMP)", version); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	if _, err := database.Exec(`INSERT INTO hosts (id, agent_id, hostname, os, architecture, agent_version, status, last_seen_at, registered_at)
		VALUES ('agent-1', 'agent-1', 'test', 'linux', 'amd64', '1', 'offline', ?, ?)`, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`INSERT INTO sessions (id, request_id, host_id, name, state, working_directory, created_at, updated_at)
		VALUES ('session-1', 'request-1', 'agent-1', 'Legacy', 'stopped', '/tmp', ?, ?)`, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	type historicalEvent struct {
		sequence  int
		eventID   string
		eventType string
		payload   string
		timestamp string
	}
	historical := []historicalEvent{
		{sequence: 2, eventID: "event-old-2", eventType: "user_message", payload: `{"text":"keep me"}`, timestamp: now.Format(time.RFC3339Nano)},
		{sequence: 5, eventID: "event-old-5", eventType: "completed", payload: `{"subtype":"success"}`, timestamp: now.Add(time.Minute).Format(time.RFC3339Nano)},
	}
	for _, event := range historical {
		if _, err := database.Exec(`INSERT INTO chat_events (session_id, sequence, event_id, type, payload, timestamp)
			VALUES ('session-1', ?, ?, ?, ?, ?)`, event.sequence, event.eventID, event.eventType, event.payload, event.timestamp); err != nil {
			t.Fatal(err)
		}
	}
	if err := migrate(database); err != nil {
		t.Fatal(err)
	}

	rows, err := database.Query("SELECT sequence, event_id, type, payload, timestamp FROM chat_events WHERE session_id = 'session-1' ORDER BY sequence")
	if err != nil {
		t.Fatal(err)
	}
	var preserved []historicalEvent
	for rows.Next() {
		var event historicalEvent
		if err := rows.Scan(&event.sequence, &event.eventID, &event.eventType, &event.payload, &event.timestamp); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		preserved = append(preserved, event)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	if len(preserved) != len(historical) {
		t.Fatalf("preserved events = %+v", preserved)
	}
	for index := range historical {
		if preserved[index] != historical[index] {
			t.Fatalf("preserved event %d = %+v, want %+v", index, preserved[index], historical[index])
		}
	}
	if _, err := database.Exec(`INSERT INTO chat_events (session_id, sequence, event_id, type, payload, timestamp)
		VALUES ('session-1', 6, 'command-result-1', 'command_result', '{"client_command_id":"client-1"}', ?)`, now.Add(2*time.Minute).Format(time.RFC3339Nano)); err != nil {
		t.Fatalf("insert command_result after migration: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO chat_events (session_id, sequence, event_id, type, payload, timestamp)
		VALUES ('session-1', 7, 'event-unknown', 'unknown', '{}', ?)`, now.Format(time.RFC3339Nano)); err == nil {
		t.Fatal("migration removed the event type CHECK constraint")
	}
	if _, err := database.Exec(`INSERT INTO chat_events (session_id, sequence, event_id, type, payload, timestamp)
		VALUES ('session-1', 7, 'event-old-2', 'completed', '{}', ?)`, now.Format(time.RFC3339Nano)); err == nil {
		t.Fatal("migration removed the event_id uniqueness constraint")
	}
	if _, err := database.Exec(`INSERT INTO chat_events (session_id, sequence, event_id, type, payload, timestamp)
		VALUES ('session-1', 6, 'event-duplicate-sequence', 'completed', '{}', ?)`, now.Format(time.RFC3339Nano)); err == nil {
		t.Fatal("migration removed the session sequence primary key")
	}
	var indexes int
	if err := database.QueryRow("SELECT COUNT(1) FROM sqlite_master WHERE type = 'index' AND name = 'idx_chat_events_session_sequence'").Scan(&indexes); err != nil {
		t.Fatal(err)
	}
	if indexes != 1 {
		t.Fatalf("session sequence index count = %d", indexes)
	}
	if err := migrate(database); err != nil {
		t.Fatalf("repeat migrate: %v", err)
	}
	if _, err := database.Exec("DELETE FROM sessions WHERE id = 'session-1'"); err != nil {
		t.Fatal(err)
	}
	var events int
	if err := database.QueryRow("SELECT COUNT(1) FROM chat_events WHERE session_id = 'session-1'").Scan(&events); err != nil {
		t.Fatal(err)
	}
	if events != 0 {
		t.Fatalf("chat events after cascading delete = %d", events)
	}
}

func TestChatMigrationUpgradesExistingSessions(t *testing.T) {
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	database.SetMaxOpenConns(1)
	if _, err := database.Exec("PRAGMA foreign_keys = ON"); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	for _, version := range []string{"001_init.sql", "002_workspaces.sql"} {
		contents, err := storage.MigrationFiles.ReadFile("migrations/" + version)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := database.Exec(string(contents)); err != nil {
			t.Fatal(err)
		}
		if _, err := database.Exec("INSERT INTO schema_migrations (version, applied_at) VALUES (?, CURRENT_TIMESTAMP)", version); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := database.Exec(`INSERT INTO hosts (id, agent_id, hostname, os, architecture, agent_version, status, last_seen_at, registered_at)
		VALUES ('agent-1', 'agent-1', 'test', 'linux', 'amd64', '1', 'offline', ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`INSERT INTO sessions (id, request_id, host_id, name, state, working_directory, created_at, updated_at)
		VALUES ('session-1', 'request-1', 'agent-1', 'Legacy', 'stopped', '/tmp', ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if err := migrate(database); err != nil {
		t.Fatal(err)
	}
	var mode string
	if err := database.QueryRow("SELECT mode FROM sessions WHERE id = 'session-1'").Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if mode != "terminal" {
		t.Fatalf("migrated session mode = %q", mode)
	}
	if _, err := database.Exec(`INSERT INTO chat_events (session_id, sequence, event_id, type, payload, timestamp)
		VALUES ('session-1', 1, 'event-1', 'status_change', '{}', ?)`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec("DELETE FROM sessions WHERE id = 'session-1'"); err != nil {
		t.Fatal(err)
	}
	var events int
	if err := database.QueryRow("SELECT COUNT(1) FROM chat_events WHERE session_id = 'session-1'").Scan(&events); err != nil {
		t.Fatal(err)
	}
	if events != 0 {
		t.Fatalf("chat events after cascading delete = %d", events)
	}
}
