package handler

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/remote-claude-code-hub/control-plane/internal/workspace"
)

type WorkspaceHandler struct {
	workspaces *workspace.Manager
}

func NewWorkspaceHandler(workspaces *workspace.Manager) *WorkspaceHandler {
	return &WorkspaceHandler{workspaces: workspaces}
}

func (h *WorkspaceHandler) List(w http.ResponseWriter, r *http.Request) {
	workspaces, err := h.workspaces.List(r.PathValue("host_id"))
	if err != nil {
		writeWorkspaceError(w, err)
		return
	}
	writeWorkspaceResponse(w, http.StatusOK, workspaces)
}

func (h *WorkspaceHandler) Create(w http.ResponseWriter, r *http.Request) {
	var request workspace.CreateRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		writeWorkspaceResponse(w, http.StatusBadRequest, map[string]string{"error": "INVALID_REQUEST"})
		return
	}
	created, err := h.workspaces.Create(r.Context(), r.PathValue("host_id"), request)
	if err != nil {
		writeWorkspaceError(w, err)
		return
	}
	writeWorkspaceResponse(w, http.StatusCreated, created)
}

func (h *WorkspaceHandler) Get(w http.ResponseWriter, r *http.Request) {
	current, err := h.workspaces.Get(r.PathValue("workspace_id"))
	if err != nil {
		writeWorkspaceError(w, err)
		return
	}
	writeWorkspaceResponse(w, http.StatusOK, current)
}

func (h *WorkspaceHandler) Delete(w http.ResponseWriter, r *http.Request) {
	if err := h.workspaces.Delete(r.PathValue("workspace_id")); err != nil {
		writeWorkspaceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *WorkspaceHandler) Validate(w http.ResponseWriter, r *http.Request) {
	validated, err := h.workspaces.Validate(r.Context(), r.PathValue("workspace_id"))
	if err != nil {
		writeWorkspaceError(w, err)
		return
	}
	writeWorkspaceResponse(w, http.StatusOK, validated)
}

func writeWorkspaceResponse(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeWorkspaceError(w http.ResponseWriter, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		writeWorkspaceResponse(w, http.StatusNotFound, map[string]string{"error": "WORKSPACE_NOT_FOUND", "message": "workspace does not exist"})
		return
	}
	var apiErr *workspace.APIError
	if errors.As(err, &apiErr) {
		writeWorkspaceResponse(w, apiErr.Status, map[string]any{"error": apiErr.Code, "message": apiErr.Message})
		return
	}
	writeWorkspaceResponse(w, http.StatusInternalServerError, map[string]string{"error": "INTERNAL_ERROR"})
}
