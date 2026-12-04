package host

import (
	"database/sql"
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

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}
