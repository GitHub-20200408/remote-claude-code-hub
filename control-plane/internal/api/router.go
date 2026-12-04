package api

import (
	"net/http"

	"github.com/remote-claude-code-hub/control-plane/internal/api/handler"
	"github.com/remote-claude-code-hub/control-plane/internal/host"
)

func NewRouter(hosts *host.Manager, agentHandler http.Handler) http.Handler {
	mux := http.NewServeMux()
	health := handler.Health("control-plane")
	hostHandler := handler.NewHostHandler(hosts)
	mux.Handle("GET /health", health)
	mux.Handle("GET /api/v1/health", health)
	mux.HandleFunc("GET /api/v1/hosts", hostHandler.List)
	mux.HandleFunc("GET /api/v1/hosts/{host_id}", hostHandler.Get)
	mux.Handle("/ws/agent", agentHandler)
	return mux
}
