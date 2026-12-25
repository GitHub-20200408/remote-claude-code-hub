package host

import (
	"database/sql"
	"errors"
	"fmt"
	"testing"

	"github.com/remote-claude-code-hub/control-plane/internal/storage/sqlite"
)

func TestManagerTracksConnectionOwnership(t *testing.T) {
	manager := NewManager(openTestDB(t))
	registration := Registration{AgentID: "agent-1", AgentVersion: "0.1.0", Hostname: "host-1", OS: "linux", Architecture: "amd64"}
	oldConnection, err := manager.Register(registration)
	if err != nil {
		t.Fatal(err)
	}
	newConnection, err := manager.Register(registration)
	if err != nil {
		t.Fatal(err)
	}

	if err := manager.Offline(registration.AgentID, oldConnection); err != nil {
		t.Fatal(err)
	}
	current, err := manager.Get(registration.AgentID)
	if err != nil || current.Status != StatusOnline {
		t.Fatalf("stale disconnect changed current host: %+v, %v", current, err)
	}
	if manager.Heartbeat(registration.AgentID, oldConnection) {
		t.Fatal("stale connection heartbeat was accepted")
	}
	if !manager.Heartbeat(registration.AgentID, newConnection) {
		t.Fatal("current connection heartbeat was rejected")
	}
	if err := manager.Offline(registration.AgentID, newConnection); err != nil {
		t.Fatal(err)
	}
	current, _ = manager.Get(registration.AgentID)
	if current.Status != StatusOffline {
		t.Fatalf("status = %s, want %s", current.Status, StatusOffline)
	}
}

func TestManagerListIsSorted(t *testing.T) {
	manager := NewManager(openTestDB(t))
	_, _ = manager.Register(Registration{AgentID: "agent-b", AgentVersion: "1", Hostname: "b", OS: "linux", Architecture: "amd64"})
	_, _ = manager.Register(Registration{AgentID: "agent-a", AgentVersion: "1", Hostname: "a", OS: "linux", Architecture: "amd64"})
	hosts, err := manager.List()
	if err != nil || len(hosts) != 2 || hosts[0].ID != "agent-a" || hosts[1].ID != "agent-b" {
		t.Fatalf("unexpected host list: %+v, %v", hosts, err)
	}
}

func TestManagerDeleteRejectsOnlineAndActiveConnections(t *testing.T) {
	db := openTestDB(t)
	manager := NewManager(db)
	connectionID, err := manager.Register(Registration{AgentID: "agent-1", AgentVersion: "1", Hostname: "host-1", OS: "linux", Architecture: "amd64"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = manager.Delete("agent-1", true)
	requireHostAPIError(t, err, "HOST_ONLINE")

	if _, err := db.Exec("UPDATE hosts SET status = ? WHERE id = ?", StatusOffline, "agent-1"); err != nil {
		t.Fatal(err)
	}
	_, err = manager.Delete("agent-1", true)
	requireHostAPIError(t, err, "HOST_ONLINE")

	if err := manager.Offline("agent-1", connectionID); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Delete("agent-1", false); err != nil {
		t.Fatalf("delete offline host without associations: %v", err)
	}
	if _, err := manager.Get("agent-1"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("deleted host still exists: %v", err)
	}
	if _, err := manager.Delete("agent-1", true); err != nil {
		t.Fatalf("repeat deletion: %v", err)
	}
	if _, err := manager.Delete("missing", false); err != nil {
		t.Fatalf("delete missing host: %v", err)
	}
}

func TestManagerDeleteRequiresConfirmationAndCascadesOnlyTargetHost(t *testing.T) {
	db := openTestDB(t)
	manager := NewManager(db)
	registerOfflineHost(t, manager, "agent-a")
	registerOfflineHost(t, manager, "agent-b")
	seedHostRecords(t, db, "agent-a", 2)
	seedHostRecords(t, db, "agent-b", 1)

	summary, err := manager.Delete("agent-a", false)
	requireHostAPIError(t, err, "HOST_DELETE_CONFIRMATION_REQUIRED")
	if summary != (DeletionSummary{Sessions: 2, Workspaces: 1, ChatEvents: 2}) {
		t.Fatalf("deletion summary = %+v", summary)
	}
	if got := countRows(t, db, "SELECT COUNT(1) FROM sessions WHERE host_id = ?", "agent-a"); got != 2 {
		t.Fatalf("unconfirmed deletion removed sessions: %d", got)
	}

	summary, err = manager.Delete("agent-a", true)
	if err != nil {
		t.Fatal(err)
	}
	if summary != (DeletionSummary{Sessions: 2, Workspaces: 1, ChatEvents: 2}) {
		t.Fatalf("confirmed deletion summary = %+v", summary)
	}
	for table, query := range map[string]string{
		"hosts":       "SELECT COUNT(1) FROM hosts WHERE id = ?",
		"sessions":    "SELECT COUNT(1) FROM sessions WHERE host_id = ?",
		"workspaces":  "SELECT COUNT(1) FROM workspaces WHERE host_id = ?",
		"chat events": "SELECT COUNT(1) FROM chat_events AS events JOIN sessions ON sessions.id = events.session_id WHERE sessions.host_id = ?",
	} {
		if got := countRows(t, db, query, "agent-a"); got != 0 {
			t.Fatalf("%s remaining for deleted host: %d", table, got)
		}
	}
	if got := countRows(t, db, "SELECT COUNT(1) FROM hosts WHERE id = ?", "agent-b"); got != 1 {
		t.Fatalf("other host was changed: %d", got)
	}
	if got := countRows(t, db, "SELECT COUNT(1) FROM sessions WHERE host_id = ?", "agent-b"); got != 1 {
		t.Fatalf("other host sessions were changed: %d", got)
	}
	if got := countRows(t, db, "SELECT COUNT(1) FROM chat_events AS events JOIN sessions ON sessions.id = events.session_id WHERE sessions.host_id = ?", "agent-b"); got != 1 {
		t.Fatalf("other host chat events were changed: %d", got)
	}
}

func TestManagerDeleteRollsBackAllMetadata(t *testing.T) {
	db := openTestDB(t)
	manager := NewManager(db)
	registerOfflineHost(t, manager, "agent-1")
	seedHostRecords(t, db, "agent-1", 1)
	if _, err := db.Exec(`CREATE TRIGGER prevent_host_delete BEFORE DELETE ON hosts
		WHEN OLD.id = 'agent-1' BEGIN SELECT RAISE(ABORT, 'blocked'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Delete("agent-1", true); err == nil {
		t.Fatal("expected deletion failure")
	}
	if got := countRows(t, db, "SELECT COUNT(1) FROM hosts WHERE id = ?", "agent-1"); got != 1 {
		t.Fatalf("host was not rolled back: %d", got)
	}
	if got := countRows(t, db, "SELECT COUNT(1) FROM sessions WHERE host_id = ?", "agent-1"); got != 1 {
		t.Fatalf("sessions were not rolled back: %d", got)
	}
	if got := countRows(t, db, "SELECT COUNT(1) FROM workspaces WHERE host_id = ?", "agent-1"); got != 1 {
		t.Fatalf("workspaces were not rolled back: %d", got)
	}
	if got := countRows(t, db, "SELECT COUNT(1) FROM chat_events AS events JOIN sessions ON sessions.id = events.session_id WHERE sessions.host_id = ?", "agent-1"); got != 1 {
		t.Fatalf("chat events were not rolled back: %d", got)
	}
}

func TestManagerMarkAllOffline(t *testing.T) {
	manager := NewManager(openTestDB(t))
	for _, agentID := range []string{"agent-a", "agent-b"} {
		if _, err := manager.Register(Registration{AgentID: agentID, AgentVersion: "1", Hostname: agentID, OS: "linux", Architecture: "amd64"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := manager.MarkAllOffline(); err != nil {
		t.Fatal(err)
	}
	for _, agentID := range []string{"agent-a", "agent-b"} {
		current, err := manager.Get(agentID)
		if err != nil || current.Status != StatusOffline {
			t.Fatalf("host after startup cleanup = %+v, %v", current, err)
		}
	}
}

func registerOfflineHost(t *testing.T, manager *Manager, agentID string) {
	t.Helper()
	connectionID, err := manager.Register(Registration{AgentID: agentID, AgentVersion: "1", Hostname: agentID, OS: "linux", Architecture: "amd64"})
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Offline(agentID, connectionID); err != nil {
		t.Fatal(err)
	}
}

func seedHostRecords(t *testing.T, db *sql.DB, agentID string, sessionCount int) {
	t.Helper()
	const now = "2026-12-25T00:00:00Z"
	workspaceID := "workspace-" + agentID
	if _, err := db.Exec(`INSERT INTO workspaces (id, host_id, name, path, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)`, workspaceID, agentID, "Workspace", "/tmp/"+agentID, now, now); err != nil {
		t.Fatal(err)
	}
	for index := 0; index < sessionCount; index++ {
		sessionID := fmt.Sprintf("session-%s-%d", agentID, index)
		if _, err := db.Exec(`INSERT INTO sessions (id, request_id, host_id, workspace_id, name, state, working_directory, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, 'stopped', ?, ?, ?)`, sessionID, "request-"+sessionID, agentID, workspaceID, sessionID, "/tmp/"+agentID, now, now); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO chat_events (session_id, sequence, event_id, type, payload, timestamp)
			VALUES (?, 1, ?, 'user_message', '{}', ?)`, sessionID, "event-"+sessionID, now); err != nil {
			t.Fatal(err)
		}
	}
}

func requireHostAPIError(t *testing.T, err error, code string) {
	t.Helper()
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != code {
		t.Fatalf("error = %v, want API error %s", err, code)
	}
}

func countRows(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var count int
	if err := db.QueryRow(query, args...).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}
