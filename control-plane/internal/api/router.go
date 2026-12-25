package api

import (
	"net/http"

	"github.com/remote-claude-code-hub/control-plane/internal/api/handler"
	"github.com/remote-claude-code-hub/control-plane/internal/host"
	"github.com/remote-claude-code-hub/control-plane/internal/session"
	"github.com/remote-claude-code-hub/control-plane/internal/workspace"
)

func NewRouter(hosts *host.Manager, workspaces *workspace.Manager, sessions *session.Manager, agentHandler, terminalHandler, chatHandler http.Handler) http.Handler {
	mux := http.NewServeMux()
	health := handler.Health("control-plane")
	hostHandler := handler.NewHostHandler(hosts)
	workspaceHandler := handler.NewWorkspaceHandler(workspaces)
	sessionHandler := handler.NewSessionHandler(sessions)
	mux.Handle("GET /health", health)
	mux.Handle("GET /api/v1/health", health)
	mux.HandleFunc("GET /api/v1/hosts", hostHandler.List)
	mux.HandleFunc("GET /api/v1/hosts/{host_id}", hostHandler.Get)
	mux.HandleFunc("DELETE /api/v1/hosts/{host_id}", hostHandler.Delete)
	mux.HandleFunc("GET /api/v1/hosts/{host_id}/workspaces", workspaceHandler.List)
	mux.HandleFunc("POST /api/v1/hosts/{host_id}/workspaces", workspaceHandler.Create)
	mux.HandleFunc("GET /api/v1/workspaces/{workspace_id}", workspaceHandler.Get)
	mux.HandleFunc("DELETE /api/v1/workspaces/{workspace_id}", workspaceHandler.Delete)
	mux.HandleFunc("POST /api/v1/workspaces/{workspace_id}/validate", workspaceHandler.Validate)
	mux.HandleFunc("GET /api/v1/sessions", sessionHandler.List)
	mux.HandleFunc("POST /api/v1/sessions", sessionHandler.Create)
	mux.HandleFunc("GET /api/v1/sessions/{session_id}", sessionHandler.Get)
	mux.HandleFunc("POST /api/v1/sessions/{session_id}/stop", sessionHandler.Stop)
	mux.HandleFunc("POST /api/v1/sessions/{session_id}/restart", sessionHandler.Restart)
	mux.HandleFunc("POST /api/v1/sessions/{session_id}/switch-mode", sessionHandler.SwitchMode)
	mux.HandleFunc("DELETE /api/v1/sessions/{session_id}", sessionHandler.Delete)
	mux.Handle("/ws/agent", agentHandler)
	if terminalHandler != nil {
		mux.Handle("/ws/terminal", terminalHandler)
	}
	if chatHandler != nil {
		mux.Handle("/ws/chat", chatHandler)
	}
	return mux
}
