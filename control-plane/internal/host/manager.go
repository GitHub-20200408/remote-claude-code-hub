package host

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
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

type DeletionSummary struct {
	Sessions   int `json:"sessions"`
	Workspaces int `json:"workspaces"`
	ChatEvents int `json:"chat_events"`
}

type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string { return e.Message }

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

func (m *Manager) MarkAllOffline() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.db.Exec("UPDATE hosts SET status = ? WHERE status != ?", StatusOffline, StatusOffline); err != nil {
		return fmt.Errorf("mark all hosts offline: %w", err)
	}
	return nil
}

func (m *Manager) Delete(agentID string, confirm bool) (DeletionSummary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	tx, err := m.db.Begin()
	if err != nil {
		return DeletionSummary{}, fmt.Errorf("begin host deletion: %w", err)
	}
	defer tx.Rollback()

	var status Status
	if err := tx.QueryRow("SELECT status FROM hosts WHERE id = ?", agentID).Scan(&status); errors.Is(err, sql.ErrNoRows) {
		return DeletionSummary{}, nil
	} else if err != nil {
		return DeletionSummary{}, fmt.Errorf("load host for deletion: %w", err)
	}
	_, connected := m.connections[agentID]
	if status != StatusOffline || connected {
		return DeletionSummary{}, &APIError{
			Status: http.StatusConflict, Code: "HOST_ONLINE",
			Message: "host is online or has an active agent connection; stop the runtime agent first",
		}
	}

	var summary DeletionSummary
	queries := []struct {
		query string
		dest  *int
	}{
		{"SELECT COUNT(1) FROM sessions WHERE host_id = ?", &summary.Sessions},
		{"SELECT COUNT(1) FROM workspaces WHERE host_id = ?", &summary.Workspaces},
		{"SELECT COUNT(1) FROM chat_events AS events JOIN sessions ON sessions.id = events.session_id WHERE sessions.host_id = ?", &summary.ChatEvents},
	}
	for _, query := range queries {
		if err := tx.QueryRow(query.query, agentID).Scan(query.dest); err != nil {
			return DeletionSummary{}, fmt.Errorf("summarize host deletion: %w", err)
		}
	}
	if !confirm && (summary.Sessions > 0 || summary.Workspaces > 0) {
		return summary, &APIError{
			Status: http.StatusConflict, Code: "HOST_DELETE_CONFIRMATION_REQUIRED",
			Message: "host has associated sessions or workspaces; confirm deletion to remove hub metadata",
		}
	}

	for _, query := range []string{
		"DELETE FROM sessions WHERE host_id = ?",
		"DELETE FROM workspaces WHERE host_id = ?",
		"DELETE FROM hosts WHERE id = ?",
	} {
		if _, err := tx.Exec(query, agentID); err != nil {
			return DeletionSummary{}, fmt.Errorf("delete host metadata: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return DeletionSummary{}, fmt.Errorf("commit host deletion: %w", err)
	}
	return summary, nil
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
