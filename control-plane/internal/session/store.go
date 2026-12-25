package session

import (
	"database/sql"
	"fmt"
	"time"
)

type Store struct {
	db *sql.DB
}

func NewStore(db *sql.DB) *Store {
	return &Store{db: db}
}

func (s *Store) Create(session Session) error {
	if session.Mode == "" {
		session.Mode = ModeTerminal
	}
	_, err := s.db.Exec(`INSERT INTO sessions (
		id, request_id, host_id, workspace_id, name, mode, state, working_directory, created_at, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, session.ID, session.RequestID, session.HostID, nullableString(session.WorkspaceID),
		session.Name, session.Mode, session.State, session.WorkingDirectory, formatTime(session.CreatedAt), formatTime(session.UpdatedAt))
	if err != nil {
		return fmt.Errorf("insert session: %w", err)
	}
	return nil
}

func (s *Store) Get(id string) (Session, error) {
	row := s.db.QueryRow(`SELECT id, request_id, host_id, workspace_id, name, mode, state, working_directory,
		process_id, exit_code, created_at, updated_at, exited_at FROM sessions WHERE id = ?`, id)
	return scanSession(row)
}

func (s *Store) GetByRequestID(requestID string) (Session, error) {
	row := s.db.QueryRow(`SELECT id, request_id, host_id, workspace_id, name, mode, state, working_directory,
		process_id, exit_code, created_at, updated_at, exited_at FROM sessions WHERE request_id = ?`, requestID)
	return scanSession(row)
}

func (s *Store) List() ([]Session, error) {
	rows, err := s.db.Query(`SELECT id, request_id, host_id, workspace_id, name, mode, state, working_directory,
		process_id, exit_code, created_at, updated_at, exited_at FROM sessions ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSessions(rows)
}

func (s *Store) UpdateState(id string, state State, processID, exitCode *int) error {
	now := time.Now().UTC()
	var exitedAt any
	if state == StateStopped || state == StateExited || state == StateFailed {
		exitedAt = formatTime(now)
	}
	_, err := s.db.Exec(`UPDATE sessions SET state = ?, process_id = COALESCE(?, process_id),
		exit_code = COALESCE(?, exit_code), updated_at = ?, exited_at = COALESCE(?, exited_at) WHERE id = ?`,
		state, processID, exitCode, formatTime(now), exitedAt, id)
	if err != nil {
		return fmt.Errorf("update session state: %w", err)
	}
	return nil
}

func (s *Store) ResetForStart(id string) error {
	_, err := s.db.Exec(`UPDATE sessions SET state = 'creating', process_id = NULL, exit_code = NULL,
		updated_at = ?, exited_at = NULL WHERE id = ?`, formatTime(time.Now().UTC()), id)
	return err
}

func (s *Store) ApplySwitchResult(id string, mode Mode, state State, processID *int) error {
	now := time.Now().UTC()
	var exitedAt any
	if state == StateStopped || state == StateExited || state == StateFailed {
		exitedAt = formatTime(now)
	}
	_, err := s.db.Exec(`UPDATE sessions SET mode = ?, state = ?, process_id = ?, exit_code = NULL,
		updated_at = ?, exited_at = ? WHERE id = ?`, mode, state, processID, formatTime(now), exitedAt, id)
	return err
}

func (s *Store) Delete(id string) error {
	_, err := s.db.Exec("DELETE FROM sessions WHERE id = ?", id)
	return err
}

func (s *Store) UpdateAgentState(hostID, id string, state State, mode Mode, processID, exitCode *int) error {
	var exitedAt any
	if state == StateStopped || state == StateExited || state == StateFailed {
		exitedAt = formatTime(time.Now().UTC())
	}
	result, err := s.db.Exec(`UPDATE sessions SET state = ?, mode = COALESCE(?, mode), process_id = COALESCE(?, process_id),
		exit_code = COALESCE(?, exit_code), updated_at = ?, exited_at = COALESCE(?, exited_at) WHERE id = ? AND host_id = ?`,
		state, nullableMode(mode), processID, exitCode, formatTime(time.Now().UTC()), exitedAt, id, hostID)
	if err != nil {
		return err
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if updated != 1 {
		return fmt.Errorf("session %s does not belong to host %s", id, hostID)
	}
	return nil
}

func (s *Store) Reconcile(hostID string, agentSessions []AgentState) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	reported := make(map[string]AgentState, len(agentSessions))
	for _, agentSession := range agentSessions {
		reported[agentSession.SessionID] = agentSession
		var exitedAt any
		if agentSession.State == StateStopped || agentSession.State == StateExited || agentSession.State == StateFailed {
			exitedAt = formatTime(time.Now().UTC())
		}
		_, err := tx.Exec(`UPDATE sessions SET state = ?, mode = COALESCE(?, mode), process_id = ?, exit_code = ?, updated_at = ?, exited_at = COALESCE(?, exited_at) WHERE id = ? AND host_id = ?`,
			agentSession.State, nullableMode(agentSession.Mode), agentSession.ProcessID, agentSession.ExitCode, formatTime(time.Now().UTC()), exitedAt, agentSession.SessionID, hostID)
		if err != nil {
			return err
		}
	}
	rows, err := tx.Query("SELECT id FROM sessions WHERE host_id = ? AND state IN ('creating', 'running', 'stopping')", hostID)
	if err != nil {
		return err
	}
	var missing []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		if _, ok := reported[id]; !ok {
			missing = append(missing, id)
		}
	}
	rows.Close()
	for _, id := range missing {
		if _, err := tx.Exec("UPDATE sessions SET state = 'unknown', updated_at = ? WHERE id = ?", formatTime(time.Now().UTC()), id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func scanSessions(rows *sql.Rows) ([]Session, error) {
	sessions := make([]Session, 0)
	for rows.Next() {
		current, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, current)
	}
	return sessions, rows.Err()
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanSession(row rowScanner) (Session, error) {
	var current Session
	var workspaceID sql.NullString
	var createdAt, updatedAt string
	var exitedAt sql.NullString
	if err := row.Scan(&current.ID, &current.RequestID, &current.HostID, &workspaceID, &current.Name, &current.Mode, &current.State,
		&current.WorkingDirectory, &current.ProcessID, &current.ExitCode, &createdAt, &updatedAt, &exitedAt); err != nil {
		return Session{}, err
	}
	current.WorkspaceID = workspaceID.String
	var err error
	current.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt)
	if err != nil {
		return Session{}, err
	}
	current.UpdatedAt, err = time.Parse(time.RFC3339Nano, updatedAt)
	if err != nil {
		return Session{}, err
	}
	if exitedAt.Valid {
		parsed, err := time.Parse(time.RFC3339Nano, exitedAt.String)
		if err != nil {
			return Session{}, err
		}
		current.ExitedAt = &parsed
	}
	return current, nil
}

func formatTime(value time.Time) string {
	return value.UTC().Format(time.RFC3339Nano)
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func nullableMode(value Mode) any {
	if value == "" {
		return nil
	}
	return value
}
