package chat

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"
)

var ErrEventConflict = errors.New("chat event_id already exists with different content")

type Store struct {
	db *sql.DB
}

func NewStore(db *sql.DB) *Store {
	return &Store{db: db}
}

func (s *Store) Append(event Event) (Event, bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Event{}, false, err
	}
	defer tx.Rollback()

	existing, err := getByEventID(tx, event.EventID)
	if err == nil {
		if !sameEvent(existing, event) {
			return Event{}, false, ErrEventConflict
		}
		if err := tx.Commit(); err != nil {
			return Event{}, false, err
		}
		return existing, true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Event{}, false, err
	}

	var sequence uint64
	if err := tx.QueryRow("SELECT COALESCE(MAX(sequence), 0) + 1 FROM chat_events WHERE session_id = ?", event.SessionID).Scan(&sequence); err != nil {
		return Event{}, false, fmt.Errorf("allocate chat event sequence: %w", err)
	}
	event.Sequence = sequence
	if _, err := tx.Exec(`INSERT INTO chat_events (session_id, sequence, event_id, type, payload, timestamp)
		VALUES (?, ?, ?, ?, ?, ?)`, event.SessionID, event.Sequence, event.EventID, event.Type, string(event.Payload), formatTime(event.Timestamp)); err != nil {
		return Event{}, false, fmt.Errorf("insert chat event: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Event{}, false, err
	}
	return event, false, nil
}

func (s *Store) Replay(sessionID string, afterSequence uint64) ([]Event, uint64, bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, 0, false, err
	}
	defer tx.Rollback()

	var latestSequence uint64
	if err := tx.QueryRow("SELECT COALESCE(MAX(sequence), 0) FROM chat_events WHERE session_id = ?", sessionID).Scan(&latestSequence); err != nil {
		return nil, 0, false, err
	}
	reset := afterSequence > latestSequence
	if reset {
		afterSequence = 0
	}
	rows, err := tx.Query(`SELECT event_id, session_id, type, timestamp, payload, sequence FROM chat_events
		WHERE session_id = ? AND sequence > ? ORDER BY sequence ASC`, sessionID, afterSequence)
	if err != nil {
		return nil, 0, false, err
	}
	events := make([]Event, 0)
	for rows.Next() {
		event, err := scanEvent(rows)
		if err != nil {
			rows.Close()
			return nil, 0, false, err
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, 0, false, err
	}
	if err := rows.Close(); err != nil {
		return nil, 0, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, 0, false, err
	}
	return events, latestSequence, reset, nil
}

func getByEventID(tx *sql.Tx, eventID string) (Event, error) {
	row := tx.QueryRow(`SELECT event_id, session_id, type, timestamp, payload, sequence FROM chat_events WHERE event_id = ?`, eventID)
	return scanEvent(row)
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanEvent(row rowScanner) (Event, error) {
	var event Event
	var timestamp string
	var payload []byte
	if err := row.Scan(&event.EventID, &event.SessionID, &event.Type, &timestamp, &payload, &event.Sequence); err != nil {
		return Event{}, err
	}
	parsed, err := time.Parse(time.RFC3339Nano, timestamp)
	if err != nil {
		return Event{}, err
	}
	event.Timestamp = parsed
	event.Payload = append(json.RawMessage(nil), payload...)
	return event, nil
}

func sameEvent(left, right Event) bool {
	if left.EventID != right.EventID || left.SessionID != right.SessionID || left.Type != right.Type || !left.Timestamp.Equal(right.Timestamp) {
		return false
	}
	var leftPayload, rightPayload any
	if json.Unmarshal(left.Payload, &leftPayload) != nil || json.Unmarshal(right.Payload, &rightPayload) != nil {
		return false
	}
	return reflect.DeepEqual(leftPayload, rightPayload)
}

func formatTime(value time.Time) string {
	return value.UTC().Format(time.RFC3339Nano)
}
