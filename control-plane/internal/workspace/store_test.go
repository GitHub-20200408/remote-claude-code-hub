package workspace

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/remote-claude-code-hub/control-plane/internal/host"
	"github.com/remote-claude-code-hub/control-plane/internal/storage/sqlite"
)

func TestStorePersistsValidationAndDerivesLastUsed(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "hub.db")
	db, err := sqlite.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	hosts := host.NewManager(db)
	if _, err := hosts.Register(host.Registration{AgentID: "agent-test", AgentVersion: "0.1.0", Hostname: "test-host", OS: "linux", Architecture: "amd64"}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	store := NewStore(db)
	if err := store.Create(Workspace{
		ID: "workspace-test", HostID: "agent-test", Name: "Demo", Path: "/data/demo",
		CreatedAt: now, UpdatedAt: now, LastValidatedAt: &now,
	}); err != nil {
		t.Fatal(err)
	}
	latest := now.Add(2 * time.Minute)
	for _, current := range []struct {
		id        string
		updatedAt time.Time
		state     string
	}{
		{id: "session-1", updatedAt: now.Add(time.Minute), state: "running"},
		{id: "session-2", updatedAt: latest, state: "stopped"},
	} {
		if _, err := db.Exec(`INSERT INTO sessions (
			id, request_id, host_id, workspace_id, name, state, working_directory, created_at, updated_at
		) VALUES (?, ?, 'agent-test', 'workspace-test', ?, ?, '/data/demo', ?, ?)`,
			current.id, "request-"+current.id, current.id, current.state, formatTime(now), formatTime(current.updatedAt)); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = sqlite.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store = NewStore(db)
	current, err := store.Get("workspace-test")
	if err != nil {
		t.Fatal(err)
	}
	if current.Path != "/data/demo" || !current.Valid() || current.LastUsedAt == nil || !current.LastUsedAt.Equal(latest) {
		t.Fatalf("reopened workspace = %+v", current)
	}
	listed, err := store.ListByHost("agent-test")
	if err != nil || len(listed) != 1 || listed[0].LastUsedAt == nil || !listed[0].LastUsedAt.Equal(latest) {
		t.Fatalf("listed workspaces = %+v, %v", listed, err)
	}
	failedAt := now.Add(3 * time.Minute)
	if err := store.SetValidationError(current.ID, "access denied", failedAt); err != nil {
		t.Fatal(err)
	}
	current, err = store.Get(current.ID)
	if err != nil || current.Valid() || current.LastValidationError == nil || *current.LastValidationError != "access denied" || current.LastValidatedAt == nil || !current.LastValidatedAt.Equal(now) {
		t.Fatalf("failed validation state = %+v, %v", current, err)
	}
	validatedAt := now.Add(4 * time.Minute)
	if err := store.SetValidationSuccess(current.ID, "/data/canonical", validatedAt); err != nil {
		t.Fatal(err)
	}
	current, err = store.Get(current.ID)
	if err != nil || !current.Valid() || current.Path != "/data/canonical" || current.LastValidationError != nil || current.LastValidatedAt == nil || !current.LastValidatedAt.Equal(validatedAt) {
		t.Fatalf("successful validation state = %+v, %v", current, err)
	}
	if err := store.Create(Workspace{
		ID: "workspace-duplicate", HostID: "agent-test", Name: "Duplicate", Path: "/data/canonical",
		CreatedAt: now, UpdatedAt: now, LastValidatedAt: &now,
	}); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("duplicate path error = %v", err)
	}
}

func TestStoreDeleteRejectsAnySessionReference(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	hosts := host.NewManager(db)
	if _, err := hosts.Register(host.Registration{AgentID: "agent-test", AgentVersion: "0.1.0", Hostname: "test-host", OS: "linux", Architecture: "amd64"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	store := NewStore(db)
	if err := store.Create(Workspace{ID: "workspace-test", HostID: "agent-test", Name: "Demo", Path: "/data/demo", CreatedAt: now, UpdatedAt: now, LastValidatedAt: &now}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO sessions (
		id, request_id, host_id, workspace_id, name, state, working_directory, created_at, updated_at
	) VALUES ('session-stopped', 'request-stopped', 'agent-test', 'workspace-test', 'Stopped', 'stopped', '/data/demo', ?, ?)`, formatTime(now), formatTime(now)); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete("workspace-test"); !errors.Is(err, ErrInUse) {
		t.Fatalf("referenced delete error = %v", err)
	}
	if _, err := store.Get("workspace-test"); err != nil {
		t.Fatalf("referenced workspace was deleted: %v", err)
	}
	if _, err := db.Exec("DELETE FROM sessions WHERE workspace_id = ?", "workspace-test"); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete("workspace-test"); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete("workspace-test"); err != nil {
		t.Fatalf("idempotent delete = %v", err)
	}
	if _, err := store.Get("workspace-test"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("deleted workspace error = %v", err)
	}
}
