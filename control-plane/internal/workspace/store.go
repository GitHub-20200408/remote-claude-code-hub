package workspace

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrAlreadyExists = errors.New("workspace already exists")
	ErrInUse         = errors.New("workspace is referenced by sessions")
)

type Store struct {
	db *sql.DB
}

func NewStore(db *sql.DB) *Store {
	return &Store{db: db}
}

func (s *Store) Create(workspace Workspace) error {
	_, err := s.db.Exec(`INSERT INTO workspaces (
		id, host_id, name, path, created_at, updated_at, last_validated_at, last_validation_error
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, workspace.ID, workspace.HostID, workspace.Name, workspace.Path,
		formatTime(workspace.CreatedAt), formatTime(workspace.UpdatedAt), nullableTime(workspace.LastValidatedAt), nullableString(workspace.LastValidationError))
	if err != nil {
		return fmt.Errorf("insert workspace: %w", classifyConstraint(err))
	}
	return nil
}

func (s *Store) Get(id string) (Workspace, error) {
	row := s.db.QueryRow(`SELECT w.id, w.host_id, w.name, w.path, w.created_at, w.updated_at,
		w.last_validated_at, w.last_validation_error,
		(SELECT s.updated_at FROM sessions s WHERE s.workspace_id = w.id ORDER BY julianday(s.updated_at) DESC, s.rowid DESC LIMIT 1)
		FROM workspaces w WHERE w.id = ?`, id)
	return scanWorkspace(row)
}

func (s *Store) ListByHost(hostID string) ([]Workspace, error) {
	rows, err := s.db.Query(`SELECT w.id, w.host_id, w.name, w.path, w.created_at, w.updated_at,
		w.last_validated_at, w.last_validation_error,
		(SELECT s.updated_at FROM sessions s WHERE s.workspace_id = w.id ORDER BY julianday(s.updated_at) DESC, s.rowid DESC LIMIT 1)
		FROM workspaces w WHERE w.host_id = ? ORDER BY w.created_at DESC, w.id`, hostID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	workspaces := make([]Workspace, 0)
	for rows.Next() {
		current, err := scanWorkspace(rows)
		if err != nil {
			return nil, err
		}
		workspaces = append(workspaces, current)
	}
	return workspaces, rows.Err()
}

func (s *Store) SetValidationSuccess(id, path string, validatedAt time.Time) error {
	result, err := s.db.Exec(`UPDATE workspaces SET path = ?, updated_at = ?, last_validated_at = ?,
		last_validation_error = NULL WHERE id = ?`, path, formatTime(validatedAt), formatTime(validatedAt), id)
	if err != nil {
		return fmt.Errorf("update workspace validation: %w", classifyConstraint(err))
	}
	return requireRow(result)
}

func (s *Store) SetValidationError(id, validationError string, updatedAt time.Time) error {
	result, err := s.db.Exec(`UPDATE workspaces SET updated_at = ?, last_validation_error = ? WHERE id = ?`,
		formatTime(updatedAt), validationError, id)
	if err != nil {
		return fmt.Errorf("update workspace validation error: %w", err)
	}
	return requireRow(result)
}

func (s *Store) Delete(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var references int
	if err := tx.QueryRow("SELECT COUNT(1) FROM sessions WHERE workspace_id = ?", id).Scan(&references); err != nil {
		return err
	}
	if references > 0 {
		return ErrInUse
	}
	if _, err := tx.Exec("DELETE FROM workspaces WHERE id = ?", id); err != nil {
		return err
	}
	return tx.Commit()
}

func requireRow(result sql.Result) error {
	updated, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if updated != 1 {
		return sql.ErrNoRows
	}
	return nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanWorkspace(row rowScanner) (Workspace, error) {
	var current Workspace
	var createdAt, updatedAt string
	var lastValidatedAt, lastValidationError, lastUsedAt sql.NullString
	if err := row.Scan(&current.ID, &current.HostID, &current.Name, &current.Path, &createdAt, &updatedAt,
		&lastValidatedAt, &lastValidationError, &lastUsedAt); err != nil {
		return Workspace{}, err
	}
	var err error
	current.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt)
	if err != nil {
		return Workspace{}, err
	}
	current.UpdatedAt, err = time.Parse(time.RFC3339Nano, updatedAt)
	if err != nil {
		return Workspace{}, err
	}
	current.LastValidatedAt, err = parseOptionalTime(lastValidatedAt)
	if err != nil {
		return Workspace{}, err
	}
	current.LastUsedAt, err = parseOptionalTime(lastUsedAt)
	if err != nil {
		return Workspace{}, err
	}
	if lastValidationError.Valid {
		value := lastValidationError.String
		current.LastValidationError = &value
	}
	return current, nil
}

func parseOptionalTime(value sql.NullString) (*time.Time, error) {
	if !value.Valid {
		return nil, nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, value.String)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}

func formatTime(value time.Time) string {
	return value.UTC().Format(time.RFC3339Nano)
}

func nullableTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return formatTime(*value)
}

func nullableString(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

func classifyConstraint(err error) error {
	if strings.Contains(err.Error(), "UNIQUE constraint failed: workspaces.host_id, workspaces.path") {
		return fmt.Errorf("%w: %v", ErrAlreadyExists, err)
	}
	return err
}
