package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/remote-claude-code-hub/control-plane/internal/api/handler"
	"github.com/remote-claude-code-hub/control-plane/internal/host"
)

func TestHealthRoutes(t *testing.T) {
	router := NewRouter(host.NewManager(), http.NotFoundHandler())
	for _, path := range []string{"/health", "/api/v1/health"} {
		t.Run(path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))

			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
			}
			var response handler.HealthResponse
			if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
				t.Fatal(err)
			}
			if response.Status != "ok" || response.Service != "control-plane" {
				t.Fatalf("unexpected response: %+v", response)
			}
		})
	}
}

func TestHealthRouteRejectsOtherMethods(t *testing.T) {
	recorder := httptest.NewRecorder()
	NewRouter(host.NewManager(), http.NotFoundHandler()).ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/health", nil))
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusMethodNotAllowed)
	}
}
