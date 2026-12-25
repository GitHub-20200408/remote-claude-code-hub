package api

import (
	"database/sql"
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
	router := NewRouter(hosts, workspaces, session.NewManager(session.NewStore(db), hosts, workspaces), http.NotFoundHandler(), nil, nil)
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

func TestHostDeleteRouteRequiresOfflineConfirmation(t *testing.T) {
	db := openAPITestDB(t)
	hosts := host.NewManager(db)
	connectionID, err := hosts.Register(host.Registration{AgentID: "agent-test", AgentVersion: "0.1.0", Hostname: "test-host", OS: "linux", Architecture: "amd64"})
	if err != nil {
		t.Fatal(err)
	}
	workspaces := workspace.NewManager(workspace.NewStore(db), hosts)
	router := NewRouter(hosts, workspaces, session.NewManager(session.NewStore(db), hosts, workspaces), http.NotFoundHandler(), nil, nil)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodDelete, "/api/v1/hosts/agent-test?confirm=true", nil))
	assertHostAPIError(t, recorder, http.StatusConflict, "HOST_ONLINE")
	if err := hosts.Offline("agent-test", connectionID); err != nil {
		t.Fatal(err)
	}
	seedHostAPIRecords(t, db)

	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodDelete, "/api/v1/hosts/agent-test?confirm=invalid", nil))
	assertHostAPIError(t, recorder, http.StatusBadRequest, "INVALID_REQUEST")

	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodDelete, "/api/v1/hosts/agent-test", nil))
	if recorder.Code != http.StatusConflict {
		t.Fatalf("unconfirmed delete status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var confirmation struct {
		Error   string               `json:"error"`
		Summary host.DeletionSummary `json:"summary"`
	}
	if err := json.NewDecoder(recorder.Body).Decode(&confirmation); err != nil {
		t.Fatal(err)
	}
	if confirmation.Error != "HOST_DELETE_CONFIRMATION_REQUIRED" || confirmation.Summary != (host.DeletionSummary{Sessions: 1, Workspaces: 1, ChatEvents: 1}) {
		t.Fatalf("confirmation response = %+v", confirmation)
	}

	for attempt := 0; attempt < 2; attempt++ {
		recorder = httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodDelete, "/api/v1/hosts/agent-test?confirm=true", nil))
		if recorder.Code != http.StatusNoContent || recorder.Body.Len() != 0 {
			t.Fatalf("confirmed delete status = %d, body = %s", recorder.Code, recorder.Body.String())
		}
	}
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/hosts/agent-test", nil))
	assertHostAPIError(t, recorder, http.StatusNotFound, "HOST_NOT_FOUND")
}

func seedHostAPIRecords(t *testing.T, db *sql.DB) {
	t.Helper()
	const now = "2026-12-25T00:00:00Z"
	if _, err := db.Exec(`INSERT INTO workspaces (id, host_id, name, path, created_at, updated_at)
		VALUES ('workspace-test', 'agent-test', 'Workspace', '/tmp/test', ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO sessions (id, request_id, host_id, workspace_id, name, state, working_directory, created_at, updated_at)
		VALUES ('session-test', 'request-test', 'agent-test', 'workspace-test', 'Session', 'stopped', '/tmp/test', ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO chat_events (session_id, sequence, event_id, type, payload, timestamp)
		VALUES ('session-test', 1, 'event-test', 'user_message', '{}', ?)`, now); err != nil {
		t.Fatal(err)
	}
}

func assertHostAPIError(t *testing.T, recorder *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if recorder.Code != status {
		t.Fatalf("status = %d, want %d, body = %s", recorder.Code, status, recorder.Body.String())
	}
	var response map[string]string
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil || response["error"] != code {
		t.Fatalf("error response = %+v, %v", response, err)
	}
}
