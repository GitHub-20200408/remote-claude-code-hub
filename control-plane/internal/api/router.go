package api

import (
	"net/http"

	"github.com/remote-claude-code-hub/control-plane/internal/api/handler"
)

func NewRouter() http.Handler {
	mux := http.NewServeMux()
	health := handler.Health("control-plane")
	mux.Handle("GET /health", health)
	mux.Handle("GET /api/v1/health", health)
	return mux
}
