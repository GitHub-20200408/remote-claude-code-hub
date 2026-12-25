package handler

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/remote-claude-code-hub/control-plane/internal/host"
)

type HostHandler struct {
	hosts *host.Manager
}

func NewHostHandler(hosts *host.Manager) *HostHandler {
	return &HostHandler{hosts: hosts}
}

func (h *HostHandler) List(w http.ResponseWriter, _ *http.Request) {
	hosts, err := h.hosts.List()
	if err != nil {
		http.Error(w, "failed to list hosts", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(hosts)
}

func (h *HostHandler) Get(w http.ResponseWriter, r *http.Request) {
	current, err := h.hosts.Get(r.PathValue("host_id"))
	if errors.Is(err, sql.ErrNoRows) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "HOST_NOT_FOUND"})
		return
	}
	if err != nil {
		http.Error(w, "failed to get host", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(current)
}

func (h *HostHandler) Delete(w http.ResponseWriter, r *http.Request) {
	confirm := false
	if value := r.URL.Query().Get("confirm"); value != "" {
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			writeHostResponse(w, http.StatusBadRequest, map[string]string{
				"error": "INVALID_REQUEST", "message": "confirm must be a boolean",
			})
			return
		}
		confirm = parsed
	}
	summary, err := h.hosts.Delete(r.PathValue("host_id"), confirm)
	if err != nil {
		var apiErr *host.APIError
		if errors.As(err, &apiErr) {
			response := map[string]any{"error": apiErr.Code, "message": apiErr.Message}
			if apiErr.Code == "HOST_DELETE_CONFIRMATION_REQUIRED" {
				response["summary"] = summary
			}
			writeHostResponse(w, apiErr.Status, response)
			return
		}
		writeHostResponse(w, http.StatusInternalServerError, map[string]string{"error": "INTERNAL_ERROR"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeHostResponse(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
