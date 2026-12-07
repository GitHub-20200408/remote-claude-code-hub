package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/remote-claude-code-hub/control-plane/internal/host"
	"github.com/remote-claude-code-hub/control-plane/internal/session"
	"github.com/remote-claude-code-hub/control-plane/internal/workspace"
)

func TestHostRoutesExposeAgentStatus(t *testing.T) {
	db := openAPITestDB(t)
	hosts := host.NewManager(db)
	if _, err := hosts.Register(host.Registration{AgentID: "agent-test", AgentVersion: "0.1.0", Hostname: "test-host", OS: "linux", Architecture: "amd64"}); err != nil {
		t.Fatal(err)
	}
	workspaces := workspace.NewManager(workspace.NewStore(db), hosts)
	router := NewRouter(hosts, workspaces, session.NewManager(session.NewStore(db), hosts, workspaces), http.NotFoundHandler(), nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/hosts/agent-test", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	var response host.Host
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatal(err)
	}
	if response.AgentID != "agent-test" || response.Status != host.StatusOnline {
		t.Fatalf("unexpected host response: %+v", response)
	}
}
