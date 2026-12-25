package handler

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/remote-claude-code-hub/control-plane/internal/session"
)

type SessionHandler struct {
	sessions *session.Manager
}

func NewSessionHandler(sessions *session.Manager) *SessionHandler {
	return &SessionHandler{sessions: sessions}
}

func (h *SessionHandler) List(w http.ResponseWriter, _ *http.Request) {
	sessions, err := h.sessions.List()
	if err != nil {
		writeSessionError(w, err)
		return
	}
	writeSessionResponse(w, http.StatusOK, sessions)
}

func (h *SessionHandler) Get(w http.ResponseWriter, r *http.Request) {
	current, err := h.sessions.Get(r.PathValue("session_id"))
	if errors.Is(err, sql.ErrNoRows) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "SESSION_NOT_FOUND"})
		return
	}
	if err != nil {
		writeSessionError(w, err)
		return
	}
	writeSessionResponse(w, http.StatusOK, current)
}

func (h *SessionHandler) Create(w http.ResponseWriter, r *http.Request) {
	var request session.CreateRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		writeSessionResponse(w, http.StatusBadRequest, map[string]string{"error": "INVALID_REQUEST"})
		return
	}
	created, err := h.sessions.Create(r.Context(), r.Header.Get("Idempotency-Key"), request)
	if err != nil {
		writeSessionError(w, err)
		return
	}
	writeSessionResponse(w, http.StatusAccepted, created)
}

func (h *SessionHandler) SwitchMode(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Mode session.Mode `json:"mode"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		writeSessionResponse(w, http.StatusBadRequest, map[string]string{"error": "INVALID_REQUEST"})
		return
	}
	switched, err := h.sessions.SwitchMode(r.Context(), r.Header.Get("Idempotency-Key"), r.PathValue("session_id"), request.Mode)
	if err != nil {
		writeSessionError(w, err)
		return
	}
	writeSessionResponse(w, http.StatusOK, switched)
}

func (h *SessionHandler) Restart(w http.ResponseWriter, r *http.Request) {
	restarted, err := h.sessions.Restart(r.Context(), r.Header.Get("Idempotency-Key"), r.PathValue("session_id"))
	if err != nil {
		writeSessionError(w, err)
		return
	}
	writeSessionResponse(w, http.StatusOK, restarted)
}

func (h *SessionHandler) Delete(w http.ResponseWriter, r *http.Request) {
	deleteHistory := false
	if raw := r.URL.Query().Get("delete_history"); raw != "" {
		parsed, err := strconv.ParseBool(raw)
		if err != nil {
			writeSessionResponse(w, http.StatusBadRequest, map[string]string{"error": "INVALID_REQUEST", "message": "delete_history must be a boolean"})
			return
		}
		deleteHistory = parsed
	}
	if err := h.sessions.Delete(r.Context(), r.Header.Get("Idempotency-Key"), r.PathValue("session_id"), deleteHistory); err != nil {
		writeSessionError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *SessionHandler) Stop(w http.ResponseWriter, r *http.Request) {
	stopped, err := h.sessions.Stop(r.Context(), r.Header.Get("Idempotency-Key"), r.PathValue("session_id"))
	if err != nil {
		writeSessionError(w, err)
		return
	}
	writeSessionResponse(w, http.StatusOK, stopped)
}

func writeSessionResponse(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeSessionError(w http.ResponseWriter, err error) {
	var apiErr *session.APIError
	if errors.As(err, &apiErr) {
		writeSessionResponse(w, apiErr.Status, map[string]any{"error": apiErr.Code, "message": apiErr.Message})
		return
	}
	writeSessionResponse(w, http.StatusInternalServerError, map[string]string{"error": "INTERNAL_ERROR"})
}
