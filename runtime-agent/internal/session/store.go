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
	_, err := s.db.Exec(`INSERT INTO sessions (id, workspace_id, mode, state, working_directory, claude_session_id, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, session.ID, nullableString(session.WorkspaceID), session.Mode, session.State,
		session.WorkingDirectory, session.ClaudeSessionID, formatTime(session.CreatedAt), formatTime(session.UpdatedAt))
	if err != nil {
		return fmt.Errorf("insert local session: %w", err)
	}
	return nil
}

func (s *Store) Get(id string) (Session, error) {
	row := s.db.QueryRow(`SELECT id, workspace_id, mode, state, working_directory, claude_session_id, claude_sync_error, process_id, exit_code,
		created_at, updated_at, exited_at FROM sessions WHERE id = ?`, id)
	return scanSession(row)
}

func (s *Store) List() ([]Session, error) {
	rows, err := s.db.Query(`SELECT id, workspace_id, mode, state, working_directory, claude_session_id, claude_sync_error, process_id, exit_code,
		created_at, updated_at, exited_at FROM sessions ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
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

func (s *Store) UpdateClaudeSession(id string, processID int, previous, current string) error {
	result, err := s.db.Exec(`UPDATE sessions SET claude_session_id = ?, claude_sync_error = '', updated_at = ?
		WHERE id = ? AND process_id = ? AND claude_session_id = ?`, current, formatTime(time.Now().UTC()), id, processID, previous)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 1 {
		return nil
	}
	var actual string
	var actualProcessID sql.NullInt64
	if err := s.db.QueryRow("SELECT claude_session_id, process_id FROM sessions WHERE id = ?", id).Scan(&actual, &actualProcessID); err != nil {
		return err
	}
	if actual == current && actualProcessID.Valid && int(actualProcessID.Int64) == processID {
		return nil
	}
	return fmt.Errorf("Claude session binding changed while synchronizing")
}

func (s *Store) SetClaudeSyncError(id string, processID int, message string) error {
	_, err := s.db.Exec(`UPDATE sessions SET claude_sync_error = ?, updated_at = ? WHERE id = ? AND process_id = ?`,
		message, formatTime(time.Now().UTC()), id, processID)
	return err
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
	return err
}

func (s *Store) ResetForStart(id string) error {
	_, err := s.db.Exec(`UPDATE sessions SET state = 'creating', process_id = NULL, exit_code = NULL,
		claude_sync_error = '', updated_at = ?, exited_at = NULL WHERE id = ?`, formatTime(time.Now().UTC()), id)
	return err
}

func (s *Store) ResetForModeSwitch(id string, mode Mode) error {
	_, err := s.db.Exec(`UPDATE sessions SET mode = ?, state = 'creating', process_id = NULL, exit_code = NULL,
		claude_sync_error = '', updated_at = ?, exited_at = NULL WHERE id = ?`, mode, formatTime(time.Now().UTC()), id)
	return err
}

func (s *Store) DeleteWithCommand(id string, record CommandRecord) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("DELETE FROM sessions WHERE id = ?", id); err != nil {
		return err
	}
	now := formatTime(time.Now().UTC())
	if _, err := tx.Exec(`INSERT INTO command_records (request_id, command_type, session_id, status, result, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(request_id) DO UPDATE SET status = excluded.status, result = excluded.result, updated_at = excluded.updated_at`,
		record.RequestID, record.CommandType, record.SessionID, record.Status, record.Result, now, now); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) GetCommand(requestID, commandType string) (CommandRecord, error) {
	var record CommandRecord
	err := s.db.QueryRow(`SELECT request_id, command_type, session_id, status, result FROM command_records WHERE request_id = ? AND command_type = ?`,
		requestID, commandType).Scan(&record.RequestID, &record.CommandType, &record.SessionID, &record.Status, &record.Result)
	return record, err
}

func (s *Store) SaveCommand(record CommandRecord) error {
	now := formatTime(time.Now().UTC())
	_, err := s.db.Exec(`INSERT INTO command_records (request_id, command_type, session_id, status, result, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(request_id) DO UPDATE SET status = excluded.status, result = excluded.result, updated_at = excluded.updated_at`,
		record.RequestID, record.CommandType, record.SessionID, record.Status, record.Result, now, now)
	return err
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanSession(row rowScanner) (Session, error) {
	var current Session
	var workspaceID sql.NullString
	var createdAt, updatedAt string
	var exitedAt sql.NullString
	if err := row.Scan(&current.ID, &workspaceID, &current.Mode, &current.State, &current.WorkingDirectory, &current.ClaudeSessionID, &current.ClaudeSyncError,
		&current.ProcessID, &current.ExitCode, &createdAt, &updatedAt, &exitedAt); err != nil {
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
