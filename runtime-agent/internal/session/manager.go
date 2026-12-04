package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/remote-claude-code-hub/runtime-agent/internal/process"
)

type EventSink interface {
	SendSessionEvent(messageType string, payload any) error
}

type CreatePayload struct {
	SessionID        string            `json:"session_id"`
	WorkspaceID      string            `json:"workspace_id,omitempty"`
	WorkingDirectory string            `json:"working_directory"`
	Command          string            `json:"command"`
	Environment      map[string]string `json:"environment,omitempty"`
}

type CreateAccepted struct {
	SessionID string `json:"session_id"`
	Accepted  bool   `json:"accepted"`
}

type Started struct {
	SessionID string `json:"session_id"`
	ProcessID int    `json:"process_id"`
	State     State  `json:"state"`
}

type StopPayload struct {
	SessionID string `json:"session_id"`
}

type Stopped struct {
	SessionID string `json:"session_id"`
	State     State  `json:"state"`
}

type Exited struct {
	SessionID string `json:"session_id"`
	ProcessID int    `json:"process_id"`
	ExitCode  int    `json:"exit_code"`
	State     State  `json:"state"`
}

type ListResult struct {
	Sessions []AgentState `json:"sessions"`
}

type CreateResult struct {
	Accepted CreateAccepted
	Started  *Started
}

type ProtocolError struct {
	Code      string
	Message   string
	Retryable bool
}

func (e *ProtocolError) Error() string { return e.Message }

type Manager struct {
	store       *Store
	processes   *process.Manager
	command     string
	maxSessions int
	events      EventSink
	commandMu   sync.Mutex
}

func NewManager(store *Store, processes *process.Manager, command string, maxSessions int) *Manager {
	return &Manager{store: store, processes: processes, command: command, maxSessions: maxSessions}
}

func (m *Manager) SetEventSink(events EventSink) {
	m.events = events
}

func (m *Manager) Create(ctx context.Context, requestID string, payload CreatePayload) (CreateResult, error) {
	m.commandMu.Lock()
	defer m.commandMu.Unlock()
	if err := m.validateCreate(payload); err != nil {
		return CreateResult{}, err
	}

	record, err := m.store.GetCommand(requestID, "session.create")
	if err == nil {
		if record.SessionID != payload.SessionID {
			return CreateResult{}, protocolError("INVALID_MESSAGE", "request_id was already used for another session", false)
		}
		var accepted CreateAccepted
		if err := json.Unmarshal(record.Result, &accepted); err != nil {
			return CreateResult{}, err
		}
		return CreateResult{Accepted: accepted}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return CreateResult{}, err
	}

	existing, err := m.store.Get(payload.SessionID)
	if err == nil {
		if existing.State == StateRunning || existing.State == StateCreating || existing.State == StateStopping {
			accepted := CreateAccepted{SessionID: payload.SessionID, Accepted: true}
			if err := m.saveCommand(requestID, "session.create", payload.SessionID, accepted); err != nil {
				return CreateResult{}, err
			}
			return CreateResult{Accepted: accepted}, nil
		}
		return CreateResult{}, protocolError("INVALID_MESSAGE", "session_id already exists", false)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return CreateResult{}, err
	}
	existingSessions, err := m.store.List()
	if err != nil {
		return CreateResult{}, err
	}
	active := 0
	for _, current := range existingSessions {
		if current.State == StateCreating || current.State == StateRunning || current.State == StateStopping {
			active++
		}
	}
	if active >= m.maxSessions {
		return CreateResult{}, protocolError("RESOURCE_LIMIT_EXCEEDED", "maximum active sessions reached", true)
	}

	now := time.Now().UTC()
	if err := m.store.Create(Session{
		ID: payload.SessionID, WorkspaceID: payload.WorkspaceID, State: StateCreating,
		WorkingDirectory: payload.WorkingDirectory, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		return CreateResult{}, err
	}
	started, err := m.processes.Start(payload.SessionID, payload.WorkingDirectory)
	if err != nil {
		_ = m.store.UpdateState(payload.SessionID, StateFailed, nil, nil)
		return CreateResult{}, protocolError("PROCESS_START_FAILED", err.Error(), true)
	}
	if err := m.store.UpdateState(payload.SessionID, StateRunning, &started.PID, nil); err != nil {
		return CreateResult{}, err
	}
	accepted := CreateAccepted{SessionID: payload.SessionID, Accepted: true}
	if err := m.saveCommand(requestID, "session.create", payload.SessionID, accepted); err != nil {
		return CreateResult{}, err
	}
	go m.waitForExit(payload.SessionID, started)
	return CreateResult{
		Accepted: accepted,
		Started:  &Started{SessionID: payload.SessionID, ProcessID: started.PID, State: StateRunning},
	}, nil
}

func (m *Manager) Stop(ctx context.Context, requestID string, payload StopPayload) (Stopped, error) {
	m.commandMu.Lock()
	defer m.commandMu.Unlock()
	if payload.SessionID == "" {
		return Stopped{}, protocolError("INVALID_MESSAGE", "session_id is required", false)
	}
	record, err := m.store.GetCommand(requestID, "session.stop")
	if err == nil {
		var stopped Stopped
		if err := json.Unmarshal(record.Result, &stopped); err != nil {
			return Stopped{}, err
		}
		return stopped, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Stopped{}, err
	}

	current, err := m.store.Get(payload.SessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return Stopped{}, protocolError("SESSION_NOT_FOUND", "session does not exist", false)
	}
	if err != nil {
		return Stopped{}, err
	}
	if current.State == StateStopped || current.State == StateExited {
		stopped := Stopped{SessionID: payload.SessionID, State: StateStopped}
		return stopped, m.saveCommand(requestID, "session.stop", payload.SessionID, stopped)
	}
	if err := m.store.UpdateState(payload.SessionID, StateStopping, nil, nil); err != nil {
		return Stopped{}, err
	}
	started, err := m.processes.Stop(payload.SessionID)
	if errors.Is(err, process.ErrNotFound) {
		return Stopped{}, protocolError("SESSION_NOT_FOUND", "managed process is unavailable", true)
	}
	if err != nil {
		return Stopped{}, err
	}
	select {
	case <-started.Done():
	case <-ctx.Done():
		return Stopped{}, protocolError("INTERNAL_ERROR", "timed out waiting for process stop", true)
	}
	if err := m.store.UpdateState(payload.SessionID, StateStopped, nil, nil); err != nil {
		return Stopped{}, err
	}
	stopped := Stopped{SessionID: payload.SessionID, State: StateStopped}
	return stopped, m.saveCommand(requestID, "session.stop", payload.SessionID, stopped)
}

func (m *Manager) List() (ListResult, error) {
	sessions, err := m.store.List()
	if err != nil {
		return ListResult{}, err
	}
	result := ListResult{Sessions: make([]AgentState, 0, len(sessions))}
	for _, current := range sessions {
		result.Sessions = append(result.Sessions, AgentState{
			SessionID: current.ID, State: current.State, ProcessID: current.ProcessID,
			WorkingDirectory: current.WorkingDirectory, ExitCode: current.ExitCode,
		})
	}
	return result, nil
}

func (m *Manager) waitForExit(sessionID string, started *process.Process) {
	<-started.Done()
	current, err := m.store.Get(sessionID)
	if err != nil || current.State == StateStopping || current.State == StateStopped {
		return
	}
	exitCode := started.ExitCode()
	_ = m.store.UpdateState(sessionID, StateExited, nil, &exitCode)
	if m.events != nil {
		_ = m.events.SendSessionEvent("session.exited", Exited{
			SessionID: sessionID, ProcessID: started.PID, ExitCode: exitCode, State: StateExited,
		})
	}
}

func (m *Manager) validateCreate(payload CreatePayload) error {
	if payload.SessionID == "" || payload.WorkingDirectory == "" {
		return protocolError("INVALID_MESSAGE", "session_id and working_directory are required", false)
	}
	if payload.Command != m.command {
		return protocolError("INVALID_MESSAGE", "command is not allowed", false)
	}
	if len(payload.Environment) > 0 {
		return protocolError("INVALID_MESSAGE", "environment overrides are not enabled", false)
	}
	info, err := os.Stat(payload.WorkingDirectory)
	if err != nil || !info.IsDir() {
		return protocolError("WORKSPACE_NOT_FOUND", "working directory does not exist", false)
	}
	return nil
}

func (m *Manager) saveCommand(requestID, commandType, sessionID string, result any) error {
	encoded, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("marshal command result: %w", err)
	}
	return m.store.SaveCommand(CommandRecord{
		RequestID: requestID, CommandType: commandType, SessionID: sessionID, Status: "succeeded", Result: encoded,
	})
}

func protocolError(code, message string, retryable bool) *ProtocolError {
	return &ProtocolError{Code: code, Message: message, Retryable: retryable}
}
