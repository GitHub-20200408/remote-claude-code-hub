package host

import (
	"database/sql"
	"fmt"
	"sync"
	"time"
)

type Status string

const (
	StatusOnline  Status = "online"
	StatusOffline Status = "offline"
)

type Host struct {
	ID           string    `json:"id"`
	AgentID      string    `json:"agent_id"`
	Hostname     string    `json:"hostname"`
	OS           string    `json:"os"`
	Architecture string    `json:"architecture"`
	AgentVersion string    `json:"agent_version"`
	Status       Status    `json:"status"`
	LastSeenAt   time.Time `json:"last_seen_at"`
	RegisteredAt time.Time `json:"registered_at"`
}

type Registration struct {
	AgentID      string
	AgentVersion string
	Hostname     string
	OS           string
	Architecture string
}

type Manager struct {
	db               *sql.DB
	mu               sync.Mutex
	connections      map[string]uint64
	nextConnectionID uint64
}

func NewManager(db *sql.DB) *Manager {
	return &Manager{db: db, connections: make(map[string]uint64)}
}

func (m *Manager) Register(registration Registration) (uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.nextConnectionID++
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := m.db.Exec(`INSERT INTO hosts (
		id, agent_id, hostname, os, architecture, agent_version, status, last_seen_at, registered_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(agent_id) DO UPDATE SET
		hostname = excluded.hostname, os = excluded.os, architecture = excluded.architecture,
		agent_version = excluded.agent_version, status = excluded.status, last_seen_at = excluded.last_seen_at`,
		registration.AgentID, registration.AgentID, registration.Hostname, registration.OS,
		registration.Architecture, registration.AgentVersion, StatusOnline, now, now)
	if err != nil {
		return 0, fmt.Errorf("persist host registration: %w", err)
	}
	m.connections[registration.AgentID] = m.nextConnectionID
	return m.nextConnectionID, nil
}

func (m *Manager) Heartbeat(agentID string, connectionID uint64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.connections[agentID] != connectionID {
		return false
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	result, err := m.db.Exec("UPDATE hosts SET status = ?, last_seen_at = ? WHERE agent_id = ?", StatusOnline, now, agentID)
	if err != nil {
		return false
	}
	updated, err := result.RowsAffected()
	return err == nil && updated == 1
}

func (m *Manager) Offline(agentID string, connectionID uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.connections[agentID] != connectionID {
		return nil
	}
	if _, err := m.db.Exec("UPDATE hosts SET status = ? WHERE agent_id = ?", StatusOffline, agentID); err != nil {
		return fmt.Errorf("mark host offline: %w", err)
	}
	delete(m.connections, agentID)
	return nil
}

func (m *Manager) Get(agentID string) (Host, error) {
	row := m.db.QueryRow(`SELECT id, agent_id, hostname, os, architecture, agent_version, status, last_seen_at, registered_at FROM hosts WHERE agent_id = ?`, agentID)
	return scanHost(row)
}

func (m *Manager) List() ([]Host, error) {
	rows, err := m.db.Query(`SELECT id, agent_id, hostname, os, architecture, agent_version, status, last_seen_at, registered_at FROM hosts ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	hosts := make([]Host, 0)
	for rows.Next() {
		current, err := scanHost(rows)
		if err != nil {
			return nil, err
		}
		hosts = append(hosts, current)
	}
	return hosts, rows.Err()
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanHost(row rowScanner) (Host, error) {
	var current Host
	var lastSeen, registered string
	if err := row.Scan(&current.ID, &current.AgentID, &current.Hostname, &current.OS, &current.Architecture,
		&current.AgentVersion, &current.Status, &lastSeen, &registered); err != nil {
		return Host{}, err
	}
	var err error
	current.LastSeenAt, err = time.Parse(time.RFC3339Nano, lastSeen)
	if err != nil {
		return Host{}, err
	}
	current.RegisteredAt, err = time.Parse(time.RFC3339Nano, registered)
	return current, err
}
