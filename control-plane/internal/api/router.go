package api

import (
	"net/http"

	"github.com/remote-claude-code-hub/control-plane/internal/api/handler"
	"github.com/remote-claude-code-hub/control-plane/internal/host"
	"github.com/remote-claude-code-hub/control-plane/internal/session"
)

func NewRouter(hosts *host.Manager, sessions *session.Manager, agentHandler, terminalHandler http.Handler) http.Handler {
	mux := http.NewServeMux()
	health := handler.Health("control-plane")
	hostHandler := handler.NewHostHandler(hosts)
	sessionHandler := handler.NewSessionHandler(sessions)
	mux.Handle("GET /health", health)
	mux.Handle("GET /api/v1/health", health)
	mux.HandleFunc("GET /api/v1/hosts", hostHandler.List)
	mux.HandleFunc("GET /api/v1/hosts/{host_id}", hostHandler.Get)
	mux.HandleFunc("GET /api/v1/sessions", sessionHandler.List)
	mux.HandleFunc("POST /api/v1/sessions", sessionHandler.Create)
	mux.HandleFunc("GET /api/v1/sessions/{session_id}", sessionHandler.Get)
	mux.HandleFunc("POST /api/v1/sessions/{session_id}/stop", sessionHandler.Stop)
	mux.HandleFunc("POST /api/v1/sessions/{session_id}/restart", sessionHandler.Restart)
	mux.HandleFunc("DELETE /api/v1/sessions/{session_id}", sessionHandler.Delete)
	mux.Handle("/ws/agent", agentHandler)
	if terminalHandler != nil {
		mux.Handle("/ws/terminal", terminalHandler)
	}
	return mux
}
