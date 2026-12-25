package session

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/remote-claude-code-hub/control-plane/internal/host"
	"github.com/remote-claude-code-hub/control-plane/internal/workspace"
)

type Gateway interface {
	SendCommand(ctx context.Context, requestID, agentID, messageType, responseType string, payload any) (json.RawMessage, error)
}

type TerminalGateway interface {
	CloseSession(sessionID, code, message string)
}

type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string { return e.Message }

type CreateRequest struct {
	HostID      string `json:"host_id"`
	WorkspaceID string `json:"workspace_id"`
	Name        string `json:"name"`
}

type createPayload struct {
	SessionID        string `json:"session_id"`
	WorkspaceID      string `json:"workspace_id,omitempty"`
	WorkingDirectory string `json:"working_directory"`
	Command          string `json:"command"`
}

type createAccepted struct {
	SessionID string `json:"session_id"`
	Accepted  bool   `json:"accepted"`
}

type startedEvent struct {
	SessionID string `json:"session_id"`
	ProcessID int    `json:"process_id"`
	State     State  `json:"state"`
	Mode      Mode   `json:"mode"`
}

type stoppedEvent struct {
	SessionID string `json:"session_id"`
}

type switchModePayload struct {
	SessionID string `json:"session_id"`
	Mode      Mode   `json:"mode"`
}

type switchModeAccepted struct {
	SessionID string `json:"session_id"`
	Accepted  bool   `json:"accepted"`
	Mode      Mode   `json:"mode"`
	State     State  `json:"state"`
	ProcessID *int   `json:"process_id"`
}

type deletePayload struct {
	SessionID     string `json:"session_id"`
	DeleteHistory bool   `json:"delete_history"`
}

type deletedResult struct {
	SessionID      string `json:"session_id"`
	Deleted        bool   `json:"deleted"`
	HistoryDeleted bool   `json:"history_deleted"`
}

type exitedEvent struct {
	SessionID string `json:"session_id"`
	ProcessID int    `json:"process_id"`
	ExitCode  int    `json:"exit_code"`
}

type listResultEvent struct {
	Sessions []AgentState `json:"sessions"`
}

type Manager struct {
	store           *Store
	hosts           *host.Manager
	workspaces      *workspace.Manager
	gateway         Gateway
	terminalGateway TerminalGateway
	chatGateway     TerminalGateway
}

func NewManager(store *Store, hosts *host.Manager, workspaces *workspace.Manager) *Manager {
	return &Manager{store: store, hosts: hosts, workspaces: workspaces}
}

func (m *Manager) SetGateway(gateway Gateway) {
	m.gateway = gateway
}

func (m *Manager) SetTerminalGateway(gateway TerminalGateway) {
	m.terminalGateway = gateway
}

func (m *Manager) SetChatGateway(gateway TerminalGateway) {
	m.chatGateway = gateway
}

func (m *Manager) Create(ctx context.Context, requestID string, request CreateRequest) (Session, error) {
	if requestID != "" {
		existing, err := m.store.GetByRequestID(requestID)
		if err == nil {
			return existing, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return Session{}, err
		}
	}
	if request.HostID == "" || request.Name == "" || request.WorkspaceID == "" {
		return Session{}, apiError(http.StatusBadRequest, "INVALID_REQUEST", "host_id, name, and workspace_id are required")
	}
	currentWorkspace, err := m.getWorkspace(request.HostID, request.WorkspaceID)
	if err != nil {
		return Session{}, err
	}
	if err := m.requireOnline(currentWorkspace.HostID); err != nil {
		return Session{}, err
	}
	if requestID == "" {
		requestID = newID("req")
	}
	now := time.Now().UTC()
	created := Session{
		ID: newID("session"), RequestID: requestID, HostID: currentWorkspace.HostID, WorkspaceID: currentWorkspace.ID,
		Name: request.Name, Mode: ModeTerminal, State: StateCreating, WorkingDirectory: currentWorkspace.Path, CreatedAt: now, UpdatedAt: now,
	}
	if err := m.store.Create(created); err != nil {
		return Session{}, err
	}
	response, err := m.gateway.SendCommand(ctx, requestID, currentWorkspace.HostID, "session.create", "session.create.accepted", createPayload{
		SessionID: created.ID, WorkspaceID: created.WorkspaceID, WorkingDirectory: created.WorkingDirectory, Command: "claude",
	})
	if err != nil {
		_ = m.store.UpdateState(created.ID, StateFailed, nil, nil)
		return Session{}, apiError(http.StatusBadGateway, "AGENT_COMMAND_FAILED", err.Error())
	}
	var accepted createAccepted
	if err := json.Unmarshal(response, &accepted); err != nil || !accepted.Accepted || accepted.SessionID != created.ID {
		_ = m.store.UpdateState(created.ID, StateFailed, nil, nil)
		return Session{}, apiError(http.StatusBadGateway, "INVALID_AGENT_RESPONSE", "invalid session.create.accepted response")
	}
	return m.store.Get(created.ID)
}

func (m *Manager) Stop(ctx context.Context, requestID, sessionID string) (Session, error) {
	current, err := m.store.Get(sessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, apiError(http.StatusNotFound, "SESSION_NOT_FOUND", "session does not exist")
	}
	if err != nil {
		return Session{}, err
	}
	m.closeSession(sessionID, "SESSION_STOPPING", "session is stopping")
	if current.State == StateStopped || current.State == StateExited {
		return current, nil
	}
	if m.gateway == nil {
		return Session{}, apiError(http.StatusConflict, "HOST_OFFLINE", "host is not online")
	}
	if err := m.store.UpdateState(sessionID, StateStopping, nil, nil); err != nil {
		return Session{}, err
	}
	if requestID == "" {
		requestID = newID("req")
	}
	_, err = m.gateway.SendCommand(ctx, requestID, current.HostID, "session.stop", "session.stopped", map[string]string{"session_id": sessionID})
	if err != nil {
		_ = m.store.UpdateState(sessionID, StateUnknown, nil, nil)
		return Session{}, apiError(http.StatusBadGateway, "AGENT_COMMAND_FAILED", err.Error())
	}
	if err := m.store.UpdateState(sessionID, StateStopped, nil, nil); err != nil {
		return Session{}, err
	}
	return m.store.Get(sessionID)
}

func (m *Manager) Restart(ctx context.Context, requestID, sessionID string) (Session, error) {
	current, err := m.store.Get(sessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, apiError(http.StatusNotFound, "SESSION_NOT_FOUND", "session does not exist")
	}
	if err != nil {
		return Session{}, err
	}
	if current.State == StateRunning && requestID != "" {
		if err := m.validateWorkspace(ctx, current); err != nil {
			return Session{}, err
		}
		m.closeSession(sessionID, "SESSION_RESTARTING", "session is restarting; open it again after restart")
		response, err := m.gateway.SendCommand(ctx, requestID, current.HostID, "session.restart", "session.restart.accepted", map[string]string{"session_id": sessionID})
		if err != nil {
			return Session{}, agentCommandError(err)
		}
		var accepted createAccepted
		if err := json.Unmarshal(response, &accepted); err != nil || !accepted.Accepted || accepted.SessionID != sessionID {
			return Session{}, apiError(http.StatusBadGateway, "INVALID_AGENT_RESPONSE", "invalid session.restart.accepted response")
		}
		return current, nil
	}
	if current.State != StateStopped && current.State != StateExited && current.State != StateFailed {
		return Session{}, apiError(http.StatusConflict, "SESSION_NOT_RESTARTABLE", "only stopped, exited, or failed sessions can be restarted")
	}
	if err := m.validateWorkspace(ctx, current); err != nil {
		return Session{}, err
	}
	if requestID == "" {
		requestID = newID("req")
	}
	if err := m.store.ResetForStart(sessionID); err != nil {
		return Session{}, err
	}
	m.closeSession(sessionID, "SESSION_RESTARTING", "session is restarting; open it again after restart")
	response, err := m.gateway.SendCommand(ctx, requestID, current.HostID, "session.restart", "session.restart.accepted", map[string]string{"session_id": sessionID})
	if err != nil {
		_ = m.store.UpdateState(sessionID, StateUnknown, nil, nil)
		return Session{}, agentCommandError(err)
	}
	var accepted createAccepted
	if err := json.Unmarshal(response, &accepted); err != nil || !accepted.Accepted || accepted.SessionID != sessionID {
		_ = m.store.UpdateState(sessionID, StateUnknown, nil, nil)
		return Session{}, apiError(http.StatusBadGateway, "INVALID_AGENT_RESPONSE", "invalid session.restart.accepted response")
	}
	return m.store.Get(sessionID)
}

func (m *Manager) Delete(ctx context.Context, requestID, sessionID string, deleteHistory bool) error {
	current, err := m.store.Get(sessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := m.requireOnline(current.HostID); err != nil {
		return err
	}
	if requestID == "" {
		requestID = newID("req")
	}
	response, err := m.gateway.SendCommand(ctx, requestID, current.HostID, "session.delete", "session.deleted", deletePayload{
		SessionID: sessionID, DeleteHistory: deleteHistory,
	})
	if err != nil {
		return agentCommandError(err)
	}
	var deleted deletedResult
	if err := json.Unmarshal(response, &deleted); err != nil || !deleted.Deleted || deleted.SessionID != sessionID || deleted.HistoryDeleted != deleteHistory {
		return apiError(http.StatusBadGateway, "INVALID_AGENT_RESPONSE", "invalid session.deleted response")
	}
	if err := m.store.Delete(sessionID); err != nil {
		return err
	}
	m.closeSession(sessionID, "SESSION_DELETED", "session was deleted")
	return nil
}

func (m *Manager) SwitchMode(ctx context.Context, requestID, sessionID string, mode Mode) (Session, error) {
	if !mode.Valid() {
		return Session{}, apiError(http.StatusBadRequest, "INVALID_REQUEST", "mode must be terminal or chat")
	}
	current, err := m.store.Get(sessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, apiError(http.StatusNotFound, "SESSION_NOT_FOUND", "session does not exist")
	}
	if err != nil {
		return Session{}, err
	}
	if current.Mode == mode {
		return current, nil
	}
	if err := m.requireOnline(current.HostID); err != nil {
		return Session{}, err
	}
	if err := m.validateWorkspace(ctx, current); err != nil {
		return Session{}, err
	}
	if requestID == "" {
		requestID = newID("req")
	}
	m.closeSession(sessionID, "SESSION_MODE_SWITCHING", "session mode is switching")
	response, err := m.gateway.SendCommand(ctx, requestID, current.HostID, "session.switch_mode", "session.switch_mode.accepted", switchModePayload{SessionID: sessionID, Mode: mode})
	if err != nil {
		var commandErr interface {
			error
			ErrorCode() string
		}
		if errors.As(err, &commandErr) && commandErr.ErrorCode() == "PROCESS_START_FAILED" {
			_ = m.store.ApplySwitchResult(sessionID, mode, StateFailed, nil)
		} else {
			_ = m.store.UpdateState(sessionID, StateUnknown, nil, nil)
		}
		return Session{}, agentCommandError(err)
	}
	var accepted switchModeAccepted
	if err := json.Unmarshal(response, &accepted); err != nil || !accepted.Accepted || accepted.SessionID != sessionID || accepted.Mode != mode ||
		!validState(accepted.State) || (accepted.ProcessID != nil && *accepted.ProcessID <= 0) || (accepted.State == StateRunning && accepted.ProcessID == nil) {
		_ = m.store.UpdateState(sessionID, StateUnknown, nil, nil)
		return Session{}, apiError(http.StatusBadGateway, "INVALID_AGENT_RESPONSE", "invalid session.switch_mode.accepted response")
	}
	if err := m.store.ApplySwitchResult(sessionID, accepted.Mode, accepted.State, accepted.ProcessID); err != nil {
		return Session{}, err
	}
	return m.store.Get(sessionID)
}

func (m *Manager) Get(sessionID string) (Session, error) {
	return m.store.Get(sessionID)
}

func (m *Manager) List() ([]Session, error) {
	return m.store.List()
}

func (m *Manager) HandleAgentEvent(agentID, messageType string, payload json.RawMessage) error {
	switch messageType {
	case "session.started":
		var event startedEvent
		if err := json.Unmarshal(payload, &event); err != nil {
			return err
		}
		return m.store.UpdateAgentState(agentID, event.SessionID, StateRunning, event.Mode, &event.ProcessID, nil)
	case "session.stopped":
		var event stoppedEvent
		if err := json.Unmarshal(payload, &event); err != nil {
			return err
		}
		return m.store.UpdateAgentState(agentID, event.SessionID, StateStopped, "", nil, nil)
	case "session.exited":
		var event exitedEvent
		if err := json.Unmarshal(payload, &event); err != nil {
			return err
		}
		return m.store.UpdateAgentState(agentID, event.SessionID, StateExited, "", &event.ProcessID, &event.ExitCode)
	case "session.list.result":
		var event listResultEvent
		if err := json.Unmarshal(payload, &event); err != nil {
			return err
		}
		return m.store.Reconcile(agentID, event.Sessions)
	default:
		return fmt.Errorf("unsupported session event %q", messageType)
	}
}

func (m *Manager) closeSession(sessionID, code, message string) {
	if m.terminalGateway != nil {
		m.terminalGateway.CloseSession(sessionID, code, message)
	}
	if m.chatGateway != nil {
		m.chatGateway.CloseSession(sessionID, code, message)
	}
}

func validState(state State) bool {
	switch state {
	case StateCreating, StateRunning, StateStopping, StateStopped, StateExited, StateFailed, StateUnknown:
		return true
	default:
		return false
	}
}

func newID(prefix string) string {
	data := make([]byte, 16)
	if _, err := rand.Read(data); err != nil {
		return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
	}
	return prefix + "_" + hex.EncodeToString(data)
}

func (m *Manager) getWorkspace(hostID, workspaceID string) (workspace.Workspace, error) {
	if m.workspaces == nil {
		return workspace.Workspace{}, apiError(http.StatusNotFound, "WORKSPACE_NOT_FOUND", "workspace does not exist")
	}
	current, err := m.workspaces.Get(workspaceID)
	if errors.Is(err, sql.ErrNoRows) {
		return workspace.Workspace{}, apiError(http.StatusNotFound, "WORKSPACE_NOT_FOUND", "workspace does not exist")
	}
	if err != nil {
		return workspace.Workspace{}, err
	}
	if current.HostID != hostID {
		return workspace.Workspace{}, apiError(http.StatusConflict, "WORKSPACE_HOST_MISMATCH", "workspace does not belong to the requested host")
	}
	if !current.Valid() {
		return workspace.Workspace{}, apiError(http.StatusConflict, "WORKSPACE_INVALID", "workspace has not passed validation")
	}
	return current, nil
}

func (m *Manager) validateWorkspace(ctx context.Context, current Session) error {
	if m.workspaces == nil || current.WorkspaceID == "" {
		return apiError(http.StatusNotFound, "WORKSPACE_NOT_FOUND", "workspace does not exist")
	}
	validated, err := m.workspaces.Validate(ctx, current.WorkspaceID)
	if err != nil {
		var workspaceErr *workspace.APIError
		if errors.As(err, &workspaceErr) {
			return apiError(workspaceErr.Status, workspaceErr.Code, workspaceErr.Message)
		}
		return err
	}
	if validated.HostID != current.HostID {
		return apiError(http.StatusConflict, "WORKSPACE_HOST_MISMATCH", "workspace does not belong to the session host")
	}
	return nil
}

func (m *Manager) requireOnline(hostID string) error {
	currentHost, err := m.hosts.Get(hostID)
	if errors.Is(err, sql.ErrNoRows) {
		return apiError(http.StatusNotFound, "HOST_NOT_FOUND", "host does not exist")
	}
	if err != nil {
		return err
	}
	if currentHost.Status != host.StatusOnline || m.gateway == nil {
		return apiError(http.StatusConflict, "HOST_OFFLINE", "host is not online")
	}
	return nil
}

func agentCommandError(err error) error {
	var commandErr interface {
		error
		ErrorCode() string
	}
	if errors.As(err, &commandErr) {
		switch commandErr.ErrorCode() {
		case "INVALID_MESSAGE", "SESSION_NOT_FOUND", "SESSION_NOT_RUNNING":
			return apiError(http.StatusConflict, commandErr.ErrorCode(), commandErr.Error())
		}
	}
	status := http.StatusBadGateway
	if errors.Is(err, context.DeadlineExceeded) {
		status = http.StatusGatewayTimeout
	}
	return apiError(status, "AGENT_COMMAND_FAILED", err.Error())
}

func apiError(status int, code, message string) *APIError {
	return &APIError{Status: status, Code: code, Message: message}
}
