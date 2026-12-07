package workspace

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

type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string { return e.Message }

type validatePayload struct {
	Path string `json:"path"`
}

type validateResult struct {
	Path  string `json:"path"`
	Valid bool   `json:"valid"`
}

type Manager struct {
	store   *Store
	hosts   *host.Manager
	gateway Gateway
}

func NewManager(store *Store, hosts *host.Manager) *Manager {
	return &Manager{store: store, hosts: hosts}
}

func (m *Manager) SetGateway(gateway Gateway) {
	m.gateway = gateway
}

func (m *Manager) List(hostID string) ([]Workspace, error) {
	if _, err := m.hosts.Get(hostID); errors.Is(err, sql.ErrNoRows) {
		return nil, apiError(http.StatusNotFound, "HOST_NOT_FOUND", "host does not exist")
	} else if err != nil {
		return nil, err
	}
	return m.store.ListByHost(hostID)
}

func (m *Manager) Get(workspaceID string) (Workspace, error) {
	return m.store.Get(workspaceID)
}

func (m *Manager) Create(ctx context.Context, hostID string, request CreateRequest) (Workspace, error) {
	if hostID == "" || request.Name == "" || request.Path == "" {
		return Workspace{}, apiError(http.StatusBadRequest, "INVALID_REQUEST", "name and path are required")
	}
	canonicalPath, err := m.validatePath(ctx, hostID, request.Path)
	if err != nil {
		return Workspace{}, err
	}
	now := time.Now().UTC()
	created := Workspace{
		ID: newID(), HostID: hostID, Name: request.Name, Path: canonicalPath,
		CreatedAt: now, UpdatedAt: now, LastValidatedAt: &now,
	}
	if err := m.store.Create(created); err != nil {
		if errors.Is(err, ErrAlreadyExists) {
			return Workspace{}, apiError(http.StatusConflict, "WORKSPACE_ALREADY_EXISTS", "workspace path already exists for this host")
		}
		return Workspace{}, err
	}
	return m.store.Get(created.ID)
}

func (m *Manager) Validate(ctx context.Context, workspaceID string) (Workspace, error) {
	current, err := m.store.Get(workspaceID)
	if errors.Is(err, sql.ErrNoRows) {
		return Workspace{}, apiError(http.StatusNotFound, "WORKSPACE_NOT_FOUND", "workspace does not exist")
	}
	if err != nil {
		return Workspace{}, err
	}
	canonicalPath, err := m.validatePath(ctx, current.HostID, current.Path)
	if err != nil {
		validationError := err.Error()
		if updateErr := m.store.SetValidationError(workspaceID, validationError, time.Now().UTC()); updateErr != nil {
			return Workspace{}, updateErr
		}
		return Workspace{}, err
	}
	if err := m.store.SetValidationSuccess(workspaceID, canonicalPath, time.Now().UTC()); err != nil {
		if errors.Is(err, ErrAlreadyExists) {
			return Workspace{}, apiError(http.StatusConflict, "WORKSPACE_ALREADY_EXISTS", "workspace path already exists for this host")
		}
		return Workspace{}, err
	}
	return m.store.Get(workspaceID)
}

func (m *Manager) Delete(workspaceID string) error {
	if err := m.store.Delete(workspaceID); errors.Is(err, ErrInUse) {
		return apiError(http.StatusConflict, "WORKSPACE_IN_USE", "workspace is referenced by one or more sessions")
	} else {
		return err
	}
}

func (m *Manager) validatePath(ctx context.Context, hostID, path string) (string, error) {
	if err := m.requireOnline(hostID); err != nil {
		return "", err
	}
	response, err := m.gateway.SendCommand(ctx, "", hostID, "workspace.validate", "workspace.validate.result", validatePayload{Path: path})
	if err != nil {
		return "", workspaceCommandError(err)
	}
	var result validateResult
	if err := json.Unmarshal(response, &result); err != nil || !result.Valid || result.Path == "" {
		return "", apiError(http.StatusBadGateway, "INVALID_AGENT_RESPONSE", "invalid workspace.validate.result response")
	}
	return result.Path, nil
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

func workspaceCommandError(err error) error {
	var commandErr interface {
		error
		ErrorCode() string
	}
	if errors.As(err, &commandErr) {
		switch commandErr.ErrorCode() {
		case "WORKSPACE_NOT_FOUND", "WORKSPACE_ACCESS_DENIED":
			return apiError(http.StatusUnprocessableEntity, commandErr.ErrorCode(), commandErr.Error())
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

func newID() string {
	data := make([]byte, 16)
	if _, err := rand.Read(data); err != nil {
		return fmt.Sprintf("workspace_%d", time.Now().UnixNano())
	}
	return "workspace_" + hex.EncodeToString(data)
}
