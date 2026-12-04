package handler

import (
	"encoding/json"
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
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(h.hosts.List())
}

func (h *HostHandler) Get(w http.ResponseWriter, r *http.Request) {
	current, ok := h.hosts.Get(r.PathValue("host_id"))
	if !ok {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "HOST_NOT_FOUND"})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(current)
}
