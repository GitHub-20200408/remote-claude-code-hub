package host

import "testing"

func TestManagerTracksConnectionOwnership(t *testing.T) {
	manager := NewManager()
	registration := Registration{
		AgentID: "agent-1", AgentVersion: "0.1.0", Hostname: "host-1", OS: "linux", Architecture: "amd64",
	}
	oldConnection := manager.Register(registration)
	newConnection := manager.Register(registration)

	manager.Offline(registration.AgentID, oldConnection)
	current, ok := manager.Get(registration.AgentID)
	if !ok || current.Status != StatusOnline {
		t.Fatalf("stale disconnect changed current host: %+v", current)
	}
	if manager.Heartbeat(registration.AgentID, oldConnection) {
		t.Fatal("stale connection heartbeat was accepted")
	}
	if !manager.Heartbeat(registration.AgentID, newConnection) {
		t.Fatal("current connection heartbeat was rejected")
	}

	manager.Offline(registration.AgentID, newConnection)
	current, _ = manager.Get(registration.AgentID)
	if current.Status != StatusOffline {
		t.Fatalf("status = %s, want %s", current.Status, StatusOffline)
	}
}

func TestManagerListIsSorted(t *testing.T) {
	manager := NewManager()
	manager.Register(Registration{AgentID: "agent-b", AgentVersion: "1", Hostname: "b", OS: "linux", Architecture: "amd64"})
	manager.Register(Registration{AgentID: "agent-a", AgentVersion: "1", Hostname: "a", OS: "linux", Architecture: "amd64"})

	hosts := manager.List()
	if len(hosts) != 2 || hosts[0].ID != "agent-a" || hosts[1].ID != "agent-b" {
		t.Fatalf("unexpected host list: %+v", hosts)
	}
}
