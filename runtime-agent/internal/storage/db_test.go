package storage

import (
	"path/filepath"
	"testing"

	"github.com/remote-claude-code-hub/runtime-agent/internal/session"
)

func TestOpenPersistsSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err := db.QueryRow("SELECT COUNT(1) FROM schema_migrations").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("migration count = %d, want 2", count)
	}
	var notNull int
	if err := db.QueryRow(`SELECT "notnull" FROM pragma_table_info('sessions') WHERE name = 'claude_session_id'`).Scan(&notNull); err != nil {
		t.Fatal(err)
	}
	if notNull != 1 {
		t.Fatal("claude_session_id is not NOT NULL")
	}
	insert := `INSERT INTO sessions (id, state, working_directory, claude_session_id, created_at, updated_at)
		VALUES (?, 'stopped', '/tmp', ?, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`
	if _, err := db.Exec(insert, "schema-1", "11111111-1111-4111-8111-111111111111"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(insert, "schema-2", "11111111-1111-4111-8111-111111111111"); err != nil {
		t.Fatalf("shared Claude session UUID was rejected: %v", err)
	}
}

func TestOpenRestoresActiveSessionStatesByMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO sessions (id, state, working_directory, claude_session_id, created_at, updated_at)
		VALUES ('session-1', 'running', '/tmp', '11111111-1111-4111-8111-111111111111', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO sessions (id, state, mode, working_directory, claude_session_id, created_at, updated_at)
		VALUES ('session-2', 'running', 'chat', '/tmp', '22222222-2222-4222-8222-222222222222', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var state string
	if err := db.QueryRow("SELECT state FROM sessions WHERE id = 'session-1'").Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "unknown" {
		t.Fatalf("terminal state = %s, want unknown", state)
	}
	if err := db.QueryRow("SELECT state FROM sessions WHERE id = 'session-2'").Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "failed" {
		t.Fatalf("chat state = %s, want failed", state)
	}
	sessions, err := session.NewStore(db).List()
	if err != nil || len(sessions) != 2 {
		t.Fatalf("restarted session list = %+v, %v", sessions, err)
	}
	states := make(map[string]session.State, len(sessions))
	modes := make(map[string]session.Mode, len(sessions))
	for _, item := range sessions {
		states[item.ID] = item.State
		modes[item.ID] = item.Mode
	}
	if states["session-1"] != session.StateUnknown || states["session-2"] != session.StateFailed {
		t.Fatalf("restarted session states = %+v", states)
	}
	if modes["session-1"] != session.ModeTerminal || modes["session-2"] != session.ModeChat {
		t.Fatalf("restarted session modes = %+v", modes)
	}
	var commandTable string
	if err := db.QueryRow("SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'command_records'").Scan(&commandTable); err != nil {
		t.Fatal(err)
	}
	if commandTable == "" {
		t.Fatal("command_records table was not created")
	}
}
