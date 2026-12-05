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
	HostID           string `json:"host_id"`
	WorkspaceID      string `json:"workspace_id,omitempty"`
	Name             string `json:"name"`
	WorkingDirectory string `json:"working_directory"`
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
}

type stoppedEvent struct {
	SessionID string `json:"session_id"`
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
	gateway         Gateway
	terminalGateway TerminalGateway
}

func NewManager(store *Store, hosts *host.Manager) *Manager {
	return &Manager{store: store, hosts: hosts}
}

func (m *Manager) SetGateway(gateway Gateway) {
	m.gateway = gateway
}

func (m *Manager) SetTerminalGateway(gateway TerminalGateway) {
	m.terminalGateway = gateway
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
	if request.HostID == "" || request.Name == "" || request.WorkingDirectory == "" {
		return Session{}, apiError(http.StatusBadRequest, "INVALID_REQUEST", "host_id, name, and working_directory are required")
	}
	currentHost, err := m.hosts.Get(request.HostID)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, apiError(http.StatusNotFound, "HOST_NOT_FOUND", "host does not exist")
	}
	if err != nil {
		return Session{}, err
	}
	if currentHost.Status != host.StatusOnline || m.gateway == nil {
		return Session{}, apiError(http.StatusConflict, "HOST_OFFLINE", "host is not online")
	}
	if requestID == "" {
		requestID = newID("req")
	}
	now := time.Now().UTC()
	created := Session{
		ID: newID("session"), RequestID: requestID, HostID: request.HostID, WorkspaceID: request.WorkspaceID,
		Name: request.Name, State: StateCreating, WorkingDirectory: request.WorkingDirectory, CreatedAt: now, UpdatedAt: now,
	}
	if err := m.store.Create(created); err != nil {
		return Session{}, err
	}
	response, err := m.gateway.SendCommand(ctx, requestID, request.HostID, "session.create", "session.create.accepted", createPayload{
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
	if err := m.requireOnline(current.HostID); err != nil {
		return Session{}, err
	}
	if requestID == "" {
		requestID = newID("req")
	}
	if err := m.store.ResetForStart(sessionID); err != nil {
		return Session{}, err
	}
	if m.terminalGateway != nil {
		m.terminalGateway.CloseSession(sessionID, "SESSION_RESTARTING", "session is restarting; open it again after restart")
	}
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
	if m.terminalGateway != nil {
		m.terminalGateway.CloseSession(sessionID, "SESSION_DELETED", "session was deleted")
	}
	return nil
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
		return m.store.UpdateAgentState(agentID, event.SessionID, StateRunning, &event.ProcessID, nil)
	case "session.stopped":
		var event stoppedEvent
		if err := json.Unmarshal(payload, &event); err != nil {
			return err
		}
		return m.store.UpdateAgentState(agentID, event.SessionID, StateStopped, nil, nil)
	case "session.exited":
		var event exitedEvent
		if err := json.Unmarshal(payload, &event); err != nil {
			return err
		}
		return m.store.UpdateAgentState(agentID, event.SessionID, StateExited, &event.ProcessID, &event.ExitCode)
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

func newID(prefix string) string {
	data := make([]byte, 16)
	if _, err := rand.Read(data); err != nil {
		return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
	}
	return prefix + "_" + hex.EncodeToString(data)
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
