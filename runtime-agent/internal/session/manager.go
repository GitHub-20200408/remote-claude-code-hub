package session

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/remote-claude-code-hub/runtime-agent/internal/process"
	"github.com/remote-claude-code-hub/runtime-agent/internal/terminal"
	"github.com/remote-claude-code-hub/runtime-agent/internal/workspace"
)

type EventSink interface {
	SendSessionEvent(messageType string, payload any) error
}

type TerminalEventSink interface {
	SendTerminalOutput(sessionID string, sequence uint64, payload []byte) error
}

type ProcessManager interface {
	Start(sessionID, workingDirectory string, extraArgs []string) (*process.Process, error)
	Stop(sessionID string) (*process.Process, error)
	Get(sessionID string) (*process.Process, bool)
	Attach(sessionID string) (*process.Process, error)
}

type HistoryCleaner interface {
	Delete(claudeSessionID, workingDirectory string) error
}

type SessionRegistry interface {
	ActiveSession(processID int, workingDirectory string) (string, error)
}

type sessionTracker struct {
	cancel context.CancelFunc
	done   chan struct{}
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

type DeletePayload struct {
	SessionID     string `json:"session_id"`
	DeleteHistory bool   `json:"delete_history"`
}

type Stopped struct {
	SessionID string `json:"session_id"`
	State     State  `json:"state"`
}

type Deleted struct {
	SessionID      string `json:"session_id"`
	Deleted        bool   `json:"deleted"`
	HistoryDeleted bool   `json:"history_deleted"`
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
	processes   ProcessManager
	command     string
	maxSessions int
	events      EventSink
	terminals   *terminal.Manager
	history     HistoryCleaner
	registry    SessionRegistry
	workspaces  *workspace.Validator
	trackers    map[string]sessionTracker
	trackerMu   sync.Mutex
	commandMu   sync.Mutex
}

func NewManager(store *Store, processes ProcessManager, command string, maxSessions int) *Manager {
	return &Manager{store: store, processes: processes, command: command, maxSessions: maxSessions, trackers: make(map[string]sessionTracker)}
}

func (m *Manager) SetEventSink(events EventSink) {
	m.events = events
}

func (m *Manager) SetTerminalManager(terminals *terminal.Manager) {
	m.terminals = terminals
}

func (m *Manager) SetHistoryCleaner(history HistoryCleaner) {
	m.history = history
}

func (m *Manager) SetSessionRegistry(registry SessionRegistry) {
	m.registry = registry
}

func (m *Manager) SetWorkspaceValidator(validator *workspace.Validator) {
	m.workspaces = validator
}

func (m *Manager) SetTerminalEventSink(events TerminalEventSink) {
	if m.terminals != nil {
		m.terminals.SetEmitter(events.SendTerminalOutput)
	}
}

func (m *Manager) Create(ctx context.Context, requestID string, payload CreatePayload) (CreateResult, error) {
	m.commandMu.Lock()
	defer m.commandMu.Unlock()
	if err := m.validateCreate(payload); err != nil {
		return CreateResult{}, err
	}
	canonical, err := m.validateWorkspaceDirectory(payload.WorkingDirectory)
	if err != nil {
		return CreateResult{}, err
	}
	payload.WorkingDirectory = canonical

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

	claudeSessionID, err := newClaudeSessionID()
	if err != nil {
		return CreateResult{}, fmt.Errorf("generate Claude session ID: %w", err)
	}
	now := time.Now().UTC()
	if err := m.store.Create(Session{
		ID: payload.SessionID, WorkspaceID: payload.WorkspaceID, State: StateCreating,
		WorkingDirectory: payload.WorkingDirectory, ClaudeSessionID: claudeSessionID, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		return CreateResult{}, err
	}
	started, err := m.processes.Start(payload.SessionID, payload.WorkingDirectory, []string{"--session-id", claudeSessionID})
	if err != nil {
		_ = m.store.UpdateState(payload.SessionID, StateFailed, nil, nil)
		return CreateResult{}, protocolError("PROCESS_START_FAILED", err.Error(), true)
	}
	if err := m.store.UpdateState(payload.SessionID, StateRunning, &started.PID, nil); err != nil {
		return CreateResult{}, err
	}
	m.startTracker(payload.SessionID, started)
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
	started, err := m.processForStop(payload.SessionID)
	if err != nil {
		return Stopped{}, err
	}
	if started == nil {
		return Stopped{}, protocolError("SESSION_NOT_FOUND", "managed process is unavailable", true)
	}
	m.stopTracker(payload.SessionID)
	if err := m.syncActiveSession(payload.SessionID, started.PID, current.WorkingDirectory); err != nil {
		return Stopped{}, protocolError("CLAUDE_SESSION_SYNC_FAILED", err.Error(), true)
	}
	started, err = m.processes.Stop(payload.SessionID)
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
	if m.terminals != nil {
		_ = m.terminals.Close(payload.SessionID)
	}
	if err := m.store.UpdateState(payload.SessionID, StateStopped, nil, nil); err != nil {
		return Stopped{}, err
	}
	stopped := Stopped{SessionID: payload.SessionID, State: StateStopped}
	return stopped, m.saveCommand(requestID, "session.stop", payload.SessionID, stopped)
}

func (m *Manager) Restart(ctx context.Context, requestID string, payload StopPayload) (CreateResult, error) {
	m.commandMu.Lock()
	defer m.commandMu.Unlock()
	if payload.SessionID == "" {
		return CreateResult{}, protocolError("INVALID_MESSAGE", "session_id is required", false)
	}
	record, err := m.store.GetCommand(requestID, "session.restart")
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

	current, err := m.store.Get(payload.SessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return CreateResult{}, protocolError("SESSION_NOT_FOUND", "session does not exist", false)
	}
	if err != nil {
		return CreateResult{}, err
	}
	if current.State != StateStopped && current.State != StateExited && current.State != StateFailed {
		return CreateResult{}, protocolError("INVALID_MESSAGE", "session must be stopped, exited, or failed", false)
	}
	if _, err := m.validateWorkspaceDirectory(current.WorkingDirectory); err != nil {
		return CreateResult{}, err
	}
	if m.registry == nil {
		return CreateResult{}, protocolError("CLAUDE_SESSION_SYNC_FAILED", "Claude active session registry is not configured", true)
	}
	if current.ProcessID != nil {
		activeID, syncErr := m.registry.ActiveSession(*current.ProcessID, current.WorkingDirectory)
		if syncErr == nil && activeID != current.ClaudeSessionID {
			return CreateResult{}, protocolError("CLAUDE_SESSION_SYNC_FAILED", "the last active Claude session is not synchronized", true)
		}
	}
	if err := m.syncedStop(ctx, payload.SessionID, true); err != nil {
		return CreateResult{}, err
	}
	current, err = m.store.Get(payload.SessionID)
	if err != nil {
		return CreateResult{}, err
	}
	if m.terminals != nil {
		_ = m.terminals.Close(payload.SessionID)
	}
	if err := m.store.ResetForStart(payload.SessionID); err != nil {
		return CreateResult{}, err
	}
	started, err := m.processes.Start(payload.SessionID, current.WorkingDirectory, []string{"--resume", current.ClaudeSessionID})
	if err != nil {
		_ = m.store.UpdateState(payload.SessionID, StateFailed, nil, nil)
		return CreateResult{}, protocolError("PROCESS_START_FAILED", err.Error(), true)
	}
	if err := m.store.UpdateState(payload.SessionID, StateRunning, &started.PID, nil); err != nil {
		return CreateResult{}, err
	}
	m.startTracker(payload.SessionID, started)
	accepted := CreateAccepted{SessionID: payload.SessionID, Accepted: true}
	if err := m.saveCommand(requestID, "session.restart", payload.SessionID, accepted); err != nil {
		return CreateResult{}, err
	}
	go m.waitForExit(payload.SessionID, started)
	return CreateResult{
		Accepted: accepted,
		Started:  &Started{SessionID: payload.SessionID, ProcessID: started.PID, State: StateRunning},
	}, nil
}

func (m *Manager) Delete(ctx context.Context, requestID string, payload DeletePayload) (Deleted, error) {
	m.commandMu.Lock()
	defer m.commandMu.Unlock()
	if payload.SessionID == "" {
		return Deleted{}, protocolError("INVALID_MESSAGE", "session_id is required", false)
	}
	record, err := m.store.GetCommand(requestID, "session.delete")
	if err == nil {
		if record.SessionID != payload.SessionID {
			return Deleted{}, protocolError("INVALID_MESSAGE", "request_id was already used for another session", false)
		}
		var deleted Deleted
		if err := json.Unmarshal(record.Result, &deleted); err != nil {
			return Deleted{}, err
		}
		return deleted, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Deleted{}, err
	}
	current, err := m.store.Get(payload.SessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return Deleted{}, protocolError("SESSION_NOT_FOUND", "session does not exist", false)
	}
	if err != nil {
		return Deleted{}, err
	}
	if err := m.store.UpdateState(payload.SessionID, StateStopping, nil, nil); err != nil {
		return Deleted{}, err
	}
	if payload.DeleteHistory && current.ClaudeSyncError != "" {
		return Deleted{}, protocolError("CLAUDE_SESSION_SYNC_FAILED", current.ClaudeSyncError, true)
	}
	if _, err := m.processForStop(payload.SessionID); payload.DeleteHistory && err != nil {
		return Deleted{}, err
	}
	if payload.DeleteHistory {
		if m.registry == nil {
			_ = m.store.UpdateState(payload.SessionID, StateStopped, nil, nil)
			return Deleted{}, protocolError("CLAUDE_SESSION_SYNC_FAILED", "Claude active session registry is not configured", true)
		}
		if current.ProcessID == nil {
			_ = m.store.UpdateState(payload.SessionID, StateStopped, nil, nil)
			return Deleted{}, protocolError("CLAUDE_SESSION_SYNC_FAILED", "no Claude process identity is available for history deletion", true)
		}
		activeID, syncErr := m.registry.ActiveSession(*current.ProcessID, current.WorkingDirectory)
		if syncErr == nil && activeID != current.ClaudeSessionID {
			if err := m.store.UpdateClaudeSession(payload.SessionID, *current.ProcessID, current.ClaudeSessionID, activeID); err != nil {
				_ = m.store.UpdateState(payload.SessionID, StateStopped, nil, nil)
				return Deleted{}, protocolError("CLAUDE_SESSION_SYNC_FAILED", err.Error(), true)
			}
			current.ClaudeSessionID = activeID
		}
	}
	if err := m.stopProcessForDelete(ctx, payload.SessionID); err != nil {
		return Deleted{}, err
	}
	current, err = m.store.Get(payload.SessionID)
	if err != nil {
		return Deleted{}, err
	}
	if payload.DeleteHistory {
		if m.registry == nil {
			_ = m.store.UpdateState(payload.SessionID, StateStopped, nil, nil)
			return Deleted{}, protocolError("CLAUDE_SESSION_SYNC_FAILED", "Claude active session registry is not configured", true)
		}
		if current.ClaudeSyncError != "" {
			_ = m.store.UpdateState(payload.SessionID, StateStopped, nil, nil)
			return Deleted{}, protocolError("CLAUDE_SESSION_SYNC_FAILED", current.ClaudeSyncError, true)
		}
		if current.ProcessID == nil || m.registry == nil {
			_ = m.store.UpdateState(payload.SessionID, StateStopped, nil, nil)
			return Deleted{}, protocolError("CLAUDE_SESSION_SYNC_FAILED", "Claude active session identity was not confirmed before process stop", true)
		}
	}
	if m.terminals != nil {
		_ = m.terminals.Close(payload.SessionID)
	}
	if err := m.store.UpdateState(payload.SessionID, StateStopped, nil, nil); err != nil {
		return Deleted{}, err
	}
	if payload.DeleteHistory && current.ProcessID != nil && m.registry != nil {
		activeID, syncErr := m.registry.ActiveSession(*current.ProcessID, current.WorkingDirectory)
		if syncErr == nil && activeID != current.ClaudeSessionID {
			return Deleted{}, protocolError("CLAUDE_SESSION_SYNC_FAILED", "the final active Claude session is not synchronized", true)
		}
	}
	if payload.DeleteHistory {
		if m.history == nil {
			err = errors.New("session history cleaner is not configured")
		} else {
			err = m.history.Delete(current.ClaudeSessionID, current.WorkingDirectory)
		}
		if err != nil {
			_ = m.store.UpdateState(payload.SessionID, StateStopped, nil, nil)
			if m.events != nil {
				_ = m.events.SendSessionEvent("session.stopped", Stopped{SessionID: payload.SessionID, State: StateStopped})
			}
			return Deleted{}, protocolError("HISTORY_DELETE_FAILED", err.Error(), true)
		}
	}
	deleted := Deleted{SessionID: payload.SessionID, Deleted: true, HistoryDeleted: payload.DeleteHistory}
	encoded, err := json.Marshal(deleted)
	if err != nil {
		return Deleted{}, fmt.Errorf("marshal command result: %w", err)
	}
	if err := m.store.DeleteWithCommand(payload.SessionID, CommandRecord{
		RequestID: requestID, CommandType: "session.delete", SessionID: payload.SessionID, Status: "succeeded", Result: encoded,
	}); err != nil {
		return Deleted{}, err
	}
	return deleted, nil
}

func (m *Manager) processForStop(sessionID string) (*process.Process, error) {
	started, ok := m.processes.Get(sessionID)
	if !ok {
		var err error
		started, err = m.processes.Attach(sessionID)
		if errors.Is(err, process.ErrNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
	}
	if current, err := m.store.Get(sessionID); err == nil {
		if err := m.store.UpdateState(sessionID, StateStopping, &started.PID, nil); err != nil {
			return nil, err
		}
		m.stopTracker(sessionID)
		if err := m.syncActiveSession(sessionID, started.PID, current.WorkingDirectory); err != nil {
			return started, protocolError("CLAUDE_SESSION_SYNC_FAILED", err.Error(), true)
		}
	}
	return started, nil
}

func (m *Manager) stopProcessForDelete(ctx context.Context, sessionID string) error {
	return m.syncedStop(ctx, sessionID, false)
}

func (m *Manager) stopProcess(ctx context.Context, sessionID string) error {
	return m.syncedStop(ctx, sessionID, true)
}

func (m *Manager) syncedStop(ctx context.Context, sessionID string, requireRegistry bool) error {
	m.stopTracker(sessionID)
	started, ok := m.processes.Get(sessionID)
	if !ok {
		var err error
		started, err = m.processes.Attach(sessionID)
		if errors.Is(err, process.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
	}
	current, err := m.store.Get(sessionID)
	if err != nil {
		return err
	}
	if err := m.store.UpdateState(sessionID, StateStopping, &started.PID, nil); err != nil {
		return err
	}
	if current.ProcessID == nil || m.registry == nil {
		if requireRegistry {
			return protocolError("CLAUDE_SESSION_SYNC_FAILED", "Claude active session identity cannot be confirmed before restart", true)
		}
	} else if err := m.syncActiveSession(sessionID, started.PID, current.WorkingDirectory); err != nil {
		return protocolError("CLAUDE_SESSION_SYNC_FAILED", err.Error(), true)
	}
	started, err = m.processes.Stop(sessionID)
	if errors.Is(err, process.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	select {
	case <-started.Done():
		return nil
	case <-ctx.Done():
		return protocolError("INTERNAL_ERROR", "timed out waiting for process stop", true)
	}
}

func (m *Manager) AttachTerminal(payload terminal.AttachPayload) (terminal.AttachResult, error) {
	m.commandMu.Lock()
	defer m.commandMu.Unlock()
	if m.terminals == nil {
		return terminal.AttachResult{}, protocolError("TERMINAL_UNAVAILABLE", "terminal manager is not configured", true)
	}
	current, err := m.store.Get(payload.SessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return terminal.AttachResult{}, protocolError("SESSION_NOT_FOUND", "session does not exist", false)
	}
	if err != nil {
		return terminal.AttachResult{}, err
	}
	if current.State == StateStopped || current.State == StateExited || current.State == StateFailed {
		return terminal.AttachResult{}, protocolError("SESSION_NOT_RUNNING", "session is not active", false)
	}
	started, ok := m.processes.Get(payload.SessionID)
	if !ok {
		started, err = m.processes.Attach(payload.SessionID)
		if err != nil {
			return terminal.AttachResult{}, protocolError("SESSION_NOT_FOUND", "managed tmux session is unavailable", true)
		}
		go m.waitForExit(payload.SessionID, started)
	}
	if err := m.store.UpdateState(payload.SessionID, StateRunning, &started.PID, nil); err != nil {
		return terminal.AttachResult{}, err
	}
	m.startTracker(payload.SessionID, started)
	if current.ClaudeSyncError != "" {
		if err := m.syncActiveSession(payload.SessionID, started.PID, current.WorkingDirectory); err != nil {
			return terminal.AttachResult{}, protocolError("CLAUDE_SESSION_SYNC_FAILED", err.Error(), true)
		}
	}
	result, err := m.terminals.Attach(payload)
	if err != nil {
		return terminal.AttachResult{}, err
	}
	if m.events != nil {
		_ = m.events.SendSessionEvent("session.started", Started{SessionID: payload.SessionID, ProcessID: started.PID, State: StateRunning})
	}
	return result, nil
}

func (m *Manager) InputTerminal(sessionID string, payload []byte) error {
	if m.terminals == nil {
		return protocolError("TERMINAL_UNAVAILABLE", "terminal manager is not configured", true)
	}
	return m.terminals.Write(sessionID, payload)
}

func (m *Manager) ResizeTerminal(payload terminal.ResizePayload) error {
	if m.terminals == nil {
		return protocolError("TERMINAL_UNAVAILABLE", "terminal manager is not configured", true)
	}
	return m.terminals.Resize(payload)
}

func (m *Manager) DetachTerminal(payload terminal.DetachPayload) error {
	if m.terminals == nil {
		return nil
	}
	return m.terminals.Detach(payload.SessionID)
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

func (m *Manager) startTracker(sessionID string, started *process.Process) {
	if m.registry == nil {
		return
	}
	m.trackerMu.Lock()
	defer m.trackerMu.Unlock()
	if existing, ok := m.trackers[sessionID]; ok {
		existing.cancel()
		<-existing.done
	}
	ctx, cancel := context.WithCancel(context.Background())
	tracker := sessionTracker{cancel: cancel, done: make(chan struct{})}
	m.trackers[sessionID] = tracker
	current, err := m.store.Get(sessionID)
	if err != nil {
		cancel()
		close(tracker.done)
		return
	}
	go func() {
		defer close(tracker.done)
		confirmed := false
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		for {
			if err := m.syncActiveSession(sessionID, started.PID, current.WorkingDirectory); err != nil {
				if confirmed {
					select {
					case <-started.Done():
						return
					default:
					}
					_ = m.store.SetClaudeSyncError(sessionID, started.PID, err.Error())
				}
			} else {
				confirmed = true
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (m *Manager) stopTracker(sessionID string) {
	m.trackerMu.Lock()
	defer m.trackerMu.Unlock()
	tracker, ok := m.trackers[sessionID]
	if !ok {
		return
	}
	delete(m.trackers, sessionID)
	tracker.cancel()
	<-tracker.done
}

func (m *Manager) syncActiveSession(sessionID string, processID int, workingDirectory string) error {
	if m.registry == nil {
		return nil
	}
	current, err := m.store.Get(sessionID)
	if err != nil {
		return err
	}
	if current.ProcessID == nil || *current.ProcessID != processID {
		return nil
	}
	activeID, err := m.registry.ActiveSession(processID, workingDirectory)
	if err != nil {
		return err
	}
	if activeID == current.ClaudeSessionID {
		if current.ClaudeSyncError != "" {
			return m.store.SetClaudeSyncError(sessionID, processID, "")
		}
		return nil
	}
	if err := m.store.UpdateClaudeSession(sessionID, processID, current.ClaudeSessionID, activeID); err != nil {
		return fmt.Errorf("update active Claude session: %w", err)
	}
	return nil
}

func (m *Manager) waitForExit(sessionID string, started *process.Process) {
	<-started.Done()
	m.stopTracker(sessionID)
	if m.terminals != nil {
		_ = m.terminals.Close(sessionID)
	}
	current, err := m.store.Get(sessionID)
	if err != nil || current.State == StateStopping || current.State == StateStopped {
		return
	}
	exitCode := started.ExitCode()
	if exitCode == 0 && current.ClaudeSyncError != "" {
		_ = m.store.SetClaudeSyncError(sessionID, started.PID, "")
	}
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
	return nil
}

func (m *Manager) validateWorkspaceDirectory(path string) (string, error) {
	if m.workspaces == nil {
		return "", protocolError("WORKSPACE_ACCESS_DENIED", "workspace validator is not configured", false)
	}
	canonical, err := m.workspaces.Validate(path)
	if err != nil {
		code := workspace.CodeAccessDenied
		var validationErr *workspace.ValidationError
		if errors.As(err, &validationErr) {
			code = validationErr.Code
		}
		return "", protocolError(code, err.Error(), false)
	}
	return canonical, nil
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

func newClaudeSessionID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	id[6] = (id[6] & 0x0f) | 0x40
	id[8] = (id[8] & 0x3f) | 0x80

	var encoded [36]byte
	hex.Encode(encoded[0:8], id[0:4])
	encoded[8] = '-'
	hex.Encode(encoded[9:13], id[4:6])
	encoded[13] = '-'
	hex.Encode(encoded[14:18], id[6:8])
	encoded[18] = '-'
	hex.Encode(encoded[19:23], id[8:10])
	encoded[23] = '-'
	hex.Encode(encoded[24:36], id[10:16])
	return string(encoded[:]), nil
}

func protocolError(code, message string, retryable bool) *ProtocolError {
	return &ProtocolError{Code: code, Message: message, Retryable: retryable}
}
