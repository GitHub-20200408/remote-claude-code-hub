package handler

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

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
