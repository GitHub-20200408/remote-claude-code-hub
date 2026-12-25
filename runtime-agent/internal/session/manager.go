package session

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/remote-claude-code-hub/runtime-agent/internal/chat"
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

type HistoryInspector interface {
	HasConversation(claudeSessionID, workingDirectory string) (bool, error)
}

type SessionRegistry interface {
	ActiveSession(processID int, workingDirectory string) (string, error)
}

type sessionTracker struct {
	processID int
	cancel    context.CancelFunc
	done      chan struct{}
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
	Mode      Mode   `json:"mode"`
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

type chatHandle struct {
	session    *chat.Session
	generation uint64
}

type Manager struct {
	store        *Store
	processes    ProcessManager
	chats        *chat.Manager
	command      string
	maxSessions  int
	events       EventSink
	terminals    *terminal.Manager
	history      HistoryCleaner
	inspector    HistoryInspector
	registry     SessionRegistry
	workspaces   *workspace.Validator
	trackers     map[string]sessionTracker
	chatSessions map[string]chatHandle
	trackerMu    sync.Mutex
	chatMu       sync.RWMutex
	commandMu    sync.Mutex
}

func NewManager(store *Store, processes ProcessManager, command string, maxSessions int) *Manager {
	return &Manager{
		store: store, processes: processes, command: command, maxSessions: maxSessions,
		trackers: make(map[string]sessionTracker), chatSessions: make(map[string]chatHandle),
	}
}

func (m *Manager) SetEventSink(events EventSink) {
	m.events = events
}

func (m *Manager) SetTerminalManager(terminals *terminal.Manager) {
	m.terminals = terminals
}

func (m *Manager) SetChatManager(chats *chat.Manager) {
	m.chats = chats
}

func (m *Manager) SetHistoryCleaner(history HistoryCleaner) {
	m.history = history
}

func (m *Manager) SetHistoryInspector(inspector HistoryInspector) {
	m.inspector = inspector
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
		ID: payload.SessionID, WorkspaceID: payload.WorkspaceID, Mode: ModeTerminal, State: StateCreating,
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
		Started:  &Started{SessionID: payload.SessionID, Mode: ModeTerminal, ProcessID: started.PID, State: StateRunning},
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
	if current.Mode == ModeChat {
		return m.stopChat(ctx, requestID, current)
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
	resume, err := m.shouldResume(current)
	if err != nil {
		return CreateResult{}, err
	}
	if current.Mode == ModeTerminal {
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
	} else if err := m.stopChatProcess(ctx, payload.SessionID); err != nil {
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
	processID, err := m.startCurrent(current, resume)
	if err != nil {
		_ = m.store.UpdateState(payload.SessionID, StateFailed, nil, nil)
		return CreateResult{}, protocolError("PROCESS_START_FAILED", err.Error(), true)
	}
	accepted := CreateAccepted{SessionID: payload.SessionID, Accepted: true}
	if err := m.saveCommand(requestID, "session.restart", payload.SessionID, accepted); err != nil {
		return CreateResult{}, err
	}
	return CreateResult{
		Accepted: accepted,
		Started:  &Started{SessionID: payload.SessionID, Mode: current.Mode, ProcessID: processID, State: StateRunning},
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
	if current.Mode == ModeTerminal {
		if _, err := m.processForStop(payload.SessionID); payload.DeleteHistory && err != nil {
			return Deleted{}, err
		}
	}
	if payload.DeleteHistory && current.Mode == ModeTerminal {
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
	if payload.DeleteHistory && current.Mode == ModeTerminal {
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
	if payload.DeleteHistory && current.Mode == ModeTerminal && current.ProcessID != nil && m.registry != nil {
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
	current, err := m.store.Get(sessionID)
	if err != nil {
		return err
	}
	if current.Mode == ModeChat {
		return m.stopChatProcess(ctx, sessionID)
	}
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
	current, err := m.store.Get(payload.SessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return terminal.AttachResult{}, protocolError("SESSION_NOT_FOUND", "session does not exist", false)
	}
	if err != nil {
		return terminal.AttachResult{}, err
	}
	if current.Mode != ModeTerminal {
		return terminal.AttachResult{}, protocolError("SESSION_MODE_MISMATCH", "session is not in terminal mode", false)
	}
	if m.terminals == nil {
		return terminal.AttachResult{}, protocolError("TERMINAL_UNAVAILABLE", "terminal manager is not configured", true)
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
		_ = m.events.SendSessionEvent("session.started", Started{SessionID: payload.SessionID, Mode: ModeTerminal, ProcessID: started.PID, State: StateRunning})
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
			SessionID: current.ID, Mode: current.Mode, State: current.State, ProcessID: current.ProcessID,
			WorkingDirectory: current.WorkingDirectory, ExitCode: current.ExitCode,
		})
	}
	return result, nil
}

func (m *Manager) SwitchMode(ctx context.Context, requestID string, payload SwitchModePayload) (SwitchModeAccepted, error) {
	m.commandMu.Lock()
	defer m.commandMu.Unlock()
	if payload.SessionID == "" || (payload.Mode != ModeTerminal && payload.Mode != ModeChat) {
		return SwitchModeAccepted{}, protocolError("INVALID_MESSAGE", "session_id and a valid mode are required", false)
	}
	record, err := m.store.GetCommand(requestID, "session.switch_mode")
	if err == nil {
		if record.SessionID != payload.SessionID {
			return SwitchModeAccepted{}, protocolError("INVALID_MESSAGE", "request_id was already used for another session", false)
		}
		var accepted SwitchModeAccepted
		if err := json.Unmarshal(record.Result, &accepted); err != nil {
			return SwitchModeAccepted{}, err
		}
		return accepted, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return SwitchModeAccepted{}, err
	}
	current, err := m.store.Get(payload.SessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return SwitchModeAccepted{}, protocolError("SESSION_NOT_FOUND", "session does not exist", false)
	}
	if err != nil {
		return SwitchModeAccepted{}, err
	}
	if current.Mode == payload.Mode {
		accepted := SwitchModeAccepted{SessionID: current.ID, Accepted: true, Mode: current.Mode, State: current.State, ProcessID: current.ProcessID}
		return accepted, m.saveCommand(requestID, "session.switch_mode", current.ID, accepted)
	}
	if _, err := m.validateWorkspaceDirectory(current.WorkingDirectory); err != nil {
		return SwitchModeAccepted{}, err
	}
	resume, err := m.shouldResume(current)
	if err != nil {
		return SwitchModeAccepted{}, err
	}
	if current.Mode == ModeChat {
		err = m.stopChatProcess(ctx, current.ID)
	} else {
		err = m.syncedStop(ctx, current.ID, true)
	}
	if err != nil {
		_ = m.store.UpdateState(current.ID, StateUnknown, nil, nil)
		return SwitchModeAccepted{}, err
	}
	current, err = m.store.Get(current.ID)
	if err != nil {
		return SwitchModeAccepted{}, err
	}
	if m.terminals != nil {
		_ = m.terminals.Close(current.ID)
	}
	if err := m.store.ResetForModeSwitch(current.ID, payload.Mode); err != nil {
		return SwitchModeAccepted{}, err
	}
	current.Mode = payload.Mode
	processID, err := m.startCurrent(current, resume)
	if err != nil {
		_ = m.store.UpdateState(current.ID, StateFailed, nil, nil)
		return SwitchModeAccepted{}, protocolError("PROCESS_START_FAILED", err.Error(), true)
	}
	accepted := SwitchModeAccepted{SessionID: current.ID, Accepted: true, Mode: payload.Mode, State: StateRunning, ProcessID: &processID}
	return accepted, m.saveCommand(requestID, "session.switch_mode", current.ID, accepted)
}

func (m *Manager) AttachChat(payload ChatAttachPayload) (ChatAttached, error) {
	m.commandMu.Lock()
	defer m.commandMu.Unlock()
	current, _, err := m.chatForRequest(payload.SessionID)
	if err != nil {
		return ChatAttached{}, err
	}
	return ChatAttached{SessionID: current.ID, Reset: false, LatestSequence: 0}, nil
}

func (m *Manager) SendChat(payload ChatSendPayload) (ChatSendAccepted, error) {
	m.commandMu.Lock()
	defer m.commandMu.Unlock()
	if payload.ClientMessageID == "" || strings.TrimSpace(payload.Text) == "" || len(payload.Text) > 32*1024 {
		return ChatSendAccepted{}, protocolError("INVALID_MESSAGE", "client_message_id and non-empty text up to 32 KiB are required", false)
	}
	_, started, err := m.chatForRequest(payload.SessionID)
	if err != nil {
		return ChatSendAccepted{}, err
	}
	if err := started.Send(payload.ClientMessageID, payload.Text); err != nil {
		switch {
		case errors.Is(err, chat.ErrBusy):
			return ChatSendAccepted{}, protocolError("CHAT_BUSY", "chat generation is already running", true)
		case errors.Is(err, chat.ErrClosed), errors.Is(err, chat.ErrNotFound):
			return ChatSendAccepted{}, protocolError("SESSION_NOT_RUNNING", "chat session is not active", false)
		default:
			return ChatSendAccepted{}, protocolError("CHAT_SEND_FAILED", err.Error(), true)
		}
	}
	return ChatSendAccepted{SessionID: payload.SessionID, Accepted: true, ClientMessageID: payload.ClientMessageID}, nil
}

func (m *Manager) ListChatCommands(payload ChatCommandsListPayload) (ChatCommandsListResult, error) {
	m.commandMu.Lock()
	defer m.commandMu.Unlock()
	current, started, err := m.chatForRequest(payload.SessionID)
	if err != nil {
		return ChatCommandsListResult{}, err
	}
	catalog, err := started.ListCommands()
	if err != nil {
		return ChatCommandsListResult{}, chatCommandProtocolError(err)
	}
	return ChatCommandsListResult{SessionID: current.ID, Commands: catalog.Commands, Models: catalog.Models}, nil
}

func (m *Manager) ExecuteChatCommand(payload ChatCommandPayload) (ChatCommandAccepted, error) {
	m.commandMu.Lock()
	defer m.commandMu.Unlock()
	if payload.ClientCommandID == "" || payload.Name == "" || payload.Arguments == nil {
		return ChatCommandAccepted{}, protocolError("INVALID_MESSAGE", "client_command_id, name, and object arguments are required", false)
	}
	_, started, err := m.chatForRequest(payload.SessionID)
	if err != nil {
		return ChatCommandAccepted{}, err
	}
	if err := started.ExecuteCommand(payload.ClientCommandID, payload.Name, payload.Arguments); err != nil {
		return ChatCommandAccepted{}, chatCommandProtocolError(err)
	}
	return ChatCommandAccepted{SessionID: payload.SessionID, Accepted: true, ClientCommandID: payload.ClientCommandID}, nil
}

func chatCommandProtocolError(err error) error {
	switch {
	case errors.Is(err, chat.ErrCommandUnsupported):
		return protocolError("COMMAND_UNSUPPORTED", err.Error(), false)
	case errors.Is(err, chat.ErrCommandTimeout):
		return protocolError("CHAT_COMMAND_TIMEOUT", err.Error(), true)
	case errors.Is(err, chat.ErrBusy):
		return protocolError("CHAT_BUSY", "chat is generating or restoring files", true)
	case errors.Is(err, chat.ErrInvalidMessage):
		return protocolError("INVALID_MESSAGE", err.Error(), false)
	case errors.Is(err, chat.ErrClosed), errors.Is(err, chat.ErrNotFound):
		return protocolError("SESSION_NOT_RUNNING", "chat session is not active", false)
	default:
		return protocolError("CHAT_COMMAND_FAILED", err.Error(), true)
	}
}

func (m *Manager) StopGeneration(payload ChatStopPayload) (ChatStopAccepted, error) {
	m.commandMu.Lock()
	defer m.commandMu.Unlock()
	_, started, err := m.chatForRequest(payload.SessionID)
	if err != nil {
		return ChatStopAccepted{}, err
	}
	if err := started.StopGeneration(); err != nil {
		switch {
		case errors.Is(err, chat.ErrInterrupt):
			return ChatStopAccepted{}, protocolError("CHAT_NOT_GENERATING", "chat generation is not running", false)
		case errors.Is(err, chat.ErrClosed), errors.Is(err, chat.ErrNotFound):
			return ChatStopAccepted{}, protocolError("SESSION_NOT_RUNNING", "chat session is not active", false)
		default:
			return ChatStopAccepted{}, protocolError("CHAT_STOP_FAILED", err.Error(), true)
		}
	}
	return ChatStopAccepted{SessionID: payload.SessionID, Accepted: true}, nil
}

func (m *Manager) chatForRequest(sessionID string) (Session, *chat.Session, error) {
	if sessionID == "" {
		return Session{}, nil, protocolError("INVALID_MESSAGE", "session_id is required", false)
	}
	current, err := m.store.Get(sessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, nil, protocolError("SESSION_NOT_FOUND", "session does not exist", false)
	}
	if err != nil {
		return Session{}, nil, err
	}
	if current.Mode != ModeChat {
		return Session{}, nil, protocolError("SESSION_MODE_MISMATCH", "session is not in chat mode", false)
	}
	if current.State != StateRunning {
		return Session{}, nil, protocolError("SESSION_NOT_RUNNING", "chat session is not active", false)
	}
	if m.chats == nil {
		return Session{}, nil, protocolError("CHAT_UNAVAILABLE", "chat manager is not configured", true)
	}
	m.chatMu.RLock()
	handle, ok := m.chatSessions[sessionID]
	m.chatMu.RUnlock()
	if !ok || handle.generation != handle.session.Generation() || current.ProcessID == nil || *current.ProcessID != handle.session.PID() {
		return Session{}, nil, protocolError("SESSION_NOT_RUNNING", "chat session is not active", false)
	}
	select {
	case <-handle.session.Done():
		return Session{}, nil, protocolError("SESSION_NOT_RUNNING", "chat session is not active", false)
	default:
	}
	return current, handle.session, nil
}

func (m *Manager) shouldResume(current Session) (bool, error) {
	if m.inspector == nil {
		return true, nil
	}
	hasConversation, err := m.inspector.HasConversation(current.ClaudeSessionID, current.WorkingDirectory)
	if err != nil {
		return false, protocolError("CLAUDE_SESSION_HISTORY_UNAVAILABLE", err.Error(), true)
	}
	return hasConversation, nil
}

func (m *Manager) startCurrent(current Session, resume bool) (int, error) {
	if current.Mode == ModeTerminal {
		identityOption := "--session-id"
		if resume {
			identityOption = "--resume"
		}
		started, err := m.processes.Start(current.ID, current.WorkingDirectory, []string{identityOption, current.ClaudeSessionID})
		if err != nil {
			return 0, err
		}
		if err := m.store.UpdateState(current.ID, StateRunning, &started.PID, nil); err != nil {
			return 0, err
		}
		m.startTracker(current.ID, started)
		go m.waitForExit(current.ID, started)
		return started.PID, nil
	}
	if m.chats == nil {
		return 0, errors.New("chat manager is not configured")
	}
	started, err := m.chats.Start(current.ID, current.WorkingDirectory, current.ClaudeSessionID, resume, chat.Callbacks{
		OnEvent: m.handleChatEvent,
		OnExit:  m.handleChatExit,
	})
	if err != nil {
		return 0, err
	}
	processID := started.PID()
	if err := m.store.UpdateState(current.ID, StateRunning, &processID, nil); err != nil {
		started.Stop()
		return 0, err
	}
	m.chatMu.Lock()
	m.chatSessions[current.ID] = chatHandle{session: started, generation: started.Generation()}
	m.chatMu.Unlock()
	started.Activate()
	return processID, nil
}

func (m *Manager) stopChat(ctx context.Context, requestID string, current Session) (Stopped, error) {
	if err := m.store.UpdateState(current.ID, StateStopping, nil, nil); err != nil {
		return Stopped{}, err
	}
	if err := m.stopChatProcess(ctx, current.ID); err != nil {
		_ = m.store.UpdateState(current.ID, StateUnknown, nil, nil)
		return Stopped{}, err
	}
	if m.terminals != nil {
		_ = m.terminals.Close(current.ID)
	}
	if err := m.store.UpdateState(current.ID, StateStopped, nil, nil); err != nil {
		return Stopped{}, err
	}
	stopped := Stopped{SessionID: current.ID, State: StateStopped}
	return stopped, m.saveCommand(requestID, "session.stop", current.ID, stopped)
}

func (m *Manager) stopChatProcess(ctx context.Context, sessionID string) error {
	if m.chats == nil {
		return protocolError("CHAT_UNAVAILABLE", "chat manager is not configured", true)
	}
	m.chatMu.Lock()
	handle, ok := m.chatSessions[sessionID]
	if ok {
		delete(m.chatSessions, sessionID)
	}
	m.chatMu.Unlock()
	started := handle.session
	if started == nil {
		started, _ = m.chats.Get(sessionID)
	}
	if started == nil {
		return nil
	}
	m.chatMu.Lock()
	if current, ok := m.chatSessions[sessionID]; ok && current.session == started {
		delete(m.chatSessions, sessionID)
	}
	m.chatMu.Unlock()
	started.Stop()
	select {
	case <-started.Done():
		return nil
	default:
	}
	select {
	case <-started.Done():
		return nil
	case <-ctx.Done():
		return protocolError("INTERNAL_ERROR", "timed out waiting for chat process stop", true)
	}
}

func (m *Manager) handleChatEvent(started *chat.Session, event chat.Event) {
	m.chatMu.RLock()
	defer m.chatMu.RUnlock()
	handle, ok := m.chatSessions[started.ID()]
	if !ok || handle.session != started || handle.generation != started.Generation() {
		return
	}
	current, err := m.store.Get(started.ID())
	if err != nil || current.Mode != ModeChat || current.State != StateRunning || current.ProcessID == nil || *current.ProcessID != started.PID() {
		return
	}
	if m.events != nil {
		_ = m.events.SendSessionEvent("chat.event", event)
	}
}

func (m *Manager) handleChatExit(started *chat.Session, exitCode int) {
	m.commandMu.Lock()
	defer m.commandMu.Unlock()
	m.chatMu.Lock()
	handle, ok := m.chatSessions[started.ID()]
	if !ok || handle.session != started || handle.generation != started.Generation() {
		m.chatMu.Unlock()
		return
	}
	delete(m.chatSessions, started.ID())
	m.chatMu.Unlock()
	current, err := m.store.Get(started.ID())
	if err != nil || current.Mode != ModeChat || current.ProcessID == nil || *current.ProcessID != started.PID() || current.State == StateStopping || current.State == StateStopped {
		return
	}
	state := StateExited
	if exitCode != 0 {
		state = StateFailed
	}
	if err := m.store.UpdateState(started.ID(), state, nil, &exitCode); err != nil {
		return
	}
	if m.events != nil {
		_ = m.events.SendSessionEvent("session.exited", Exited{SessionID: started.ID(), ProcessID: started.PID(), ExitCode: exitCode, State: state})
	}
}

func (m *Manager) Close() {
	m.commandMu.Lock()
	defer m.commandMu.Unlock()
	m.chatMu.Lock()
	m.chatSessions = make(map[string]chatHandle)
	m.chatMu.Unlock()
	if m.chats != nil {
		m.chats.Close()
	}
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
	tracker := sessionTracker{processID: started.PID, cancel: cancel, done: make(chan struct{})}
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

func (m *Manager) stopTrackerForProcess(sessionID string, processID int) {
	m.trackerMu.Lock()
	defer m.trackerMu.Unlock()
	tracker, ok := m.trackers[sessionID]
	if !ok || tracker.processID != processID {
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
	m.commandMu.Lock()
	defer m.commandMu.Unlock()
	current, err := m.store.Get(sessionID)
	if err != nil || current.Mode != ModeTerminal || current.ProcessID == nil || *current.ProcessID != started.PID {
		return
	}
	m.stopTrackerForProcess(sessionID, started.PID)
	if m.terminals != nil {
		_ = m.terminals.Close(sessionID)
	}
	if current.State == StateStopping || current.State == StateStopped {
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
