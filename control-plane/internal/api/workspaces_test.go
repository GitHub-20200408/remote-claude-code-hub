package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/remote-claude-code-hub/control-plane/internal/host"
	"github.com/remote-claude-code-hub/control-plane/internal/session"
	"github.com/remote-claude-code-hub/control-plane/internal/workspace"
)

type workspaceAPIGateway struct {
	canonicalPath string
	err           error
	paths         []string
	payloadFields int
}

func (g *workspaceAPIGateway) SendCommand(_ context.Context, _, _, messageType, _ string, payload any) (json.RawMessage, error) {
	if messageType != "workspace.validate" {
		return nil, nil
	}
	encoded, _ := json.Marshal(payload)
	var request map[string]string
	_ = json.Unmarshal(encoded, &request)
	g.paths = append(g.paths, request["path"])
	g.payloadFields = len(request)
	if g.err != nil {
		return nil, g.err
	}
	path := g.canonicalPath
	if path == "" {
		path = request["path"]
	}
	return json.Marshal(map[string]any{"path": path, "valid": true})
}

type workspaceAPICommandError struct {
	code    string
	message string
}

func (e *workspaceAPICommandError) Error() string     { return e.message }
func (e *workspaceAPICommandError) ErrorCode() string { return e.code }

func TestWorkspaceRoutesUseCanonicalPathAndSupportCRUD(t *testing.T) {
	gateway := &workspaceAPIGateway{canonicalPath: "/data/canonical"}
	router, _, _ := newWorkspaceTestRouter(t, gateway)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/hosts/agent-test/workspaces", bytes.NewBufferString(`{"name":"Demo","path":"/data/link"}`)))
	if recorder.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var created workspace.Workspace
	if err := json.NewDecoder(recorder.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || created.HostID != "agent-test" || created.Path != "/data/canonical" || !created.Valid() || created.LastUsedAt != nil {
		t.Fatalf("created workspace = %+v", created)
	}
	if len(gateway.paths) != 1 || gateway.paths[0] != "/data/link" || gateway.payloadFields != 1 {
		t.Fatalf("workspace.validate paths = %v, payload fields = %d", gateway.paths, gateway.payloadFields)
	}

	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/hosts/agent-test/workspaces", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("list status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var listed []workspace.Workspace
	if err := json.NewDecoder(recorder.Body).Decode(&listed); err != nil || len(listed) != 1 || listed[0].ID != created.ID {
		t.Fatalf("listed workspaces = %+v, %v", listed, err)
	}
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/workspaces/"+created.ID, nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("get status = %d, body = %s", recorder.Code, recorder.Body.String())
	}

	gateway.canonicalPath = "/data/revalidated"
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+created.ID+"/validate", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("validate status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var validated workspace.Workspace
	if err := json.NewDecoder(recorder.Body).Decode(&validated); err != nil || validated.Path != "/data/revalidated" || !validated.Valid() {
		t.Fatalf("validated workspace = %+v, %v", validated, err)
	}
	if len(gateway.paths) != 2 || gateway.paths[1] != "/data/canonical" {
		t.Fatalf("revalidation paths = %v", gateway.paths)
	}

	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/workspaces/missing", nil))
	assertWorkspaceAPIError(t, recorder, http.StatusNotFound, "WORKSPACE_NOT_FOUND")
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/hosts/missing/workspaces", nil))
	assertWorkspaceAPIError(t, recorder, http.StatusNotFound, "HOST_NOT_FOUND")

	for attempt := 0; attempt < 2; attempt++ {
		recorder = httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodDelete, "/api/v1/workspaces/"+created.ID, nil))
		if recorder.Code != http.StatusNoContent || recorder.Body.Len() != 0 {
			t.Fatalf("delete status = %d, body = %s", recorder.Code, recorder.Body.String())
		}
	}
}

func TestWorkspaceRoutesPersistFailuresAndFailClosedOffline(t *testing.T) {
	gateway := &workspaceAPIGateway{canonicalPath: "/data/demo"}
	router, hosts, connectionID := newWorkspaceTestRouter(t, gateway)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/hosts/agent-test/workspaces", bytes.NewBufferString(`{"name":"Demo","path":"/data/demo"}`)))
	if recorder.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var created workspace.Workspace
	if err := json.NewDecoder(recorder.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}

	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/hosts/agent-test/workspaces", bytes.NewBufferString(`{"name":"Duplicate","path":"/data/demo"}`)))
	assertWorkspaceAPIError(t, recorder, http.StatusConflict, "WORKSPACE_ALREADY_EXISTS")

	gateway.err = &workspaceAPICommandError{code: "WORKSPACE_ACCESS_DENIED", message: "outside allowed directories"}
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/hosts/agent-test/workspaces", bytes.NewBufferString(`{"name":"Denied","path":"/denied"}`)))
	assertWorkspaceAPIError(t, recorder, http.StatusUnprocessableEntity, "WORKSPACE_ACCESS_DENIED")
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/hosts/agent-test/workspaces", nil))
	var listed []workspace.Workspace
	if err := json.NewDecoder(recorder.Body).Decode(&listed); err != nil || len(listed) != 1 {
		t.Fatalf("failed create persisted metadata: %+v, %v", listed, err)
	}

	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+created.ID+"/validate", nil))
	assertWorkspaceAPIError(t, recorder, http.StatusUnprocessableEntity, "WORKSPACE_ACCESS_DENIED")
	current := getWorkspaceForAPI(t, router, created.ID)
	if current.Valid() || current.LastValidationError == nil || *current.LastValidationError != "outside allowed directories" {
		t.Fatalf("failed validation was not persisted: %+v", current)
	}

	gateway.err = nil
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+created.ID+"/validate", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("successful revalidation status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	current = getWorkspaceForAPI(t, router, created.ID)
	if !current.Valid() || current.LastValidationError != nil {
		t.Fatalf("successful validation did not clear error: %+v", current)
	}

	if err := hosts.Offline("agent-test", connectionID); err != nil {
		t.Fatal(err)
	}
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+created.ID+"/validate", nil))
	assertWorkspaceAPIError(t, recorder, http.StatusConflict, "HOST_OFFLINE")
	current = getWorkspaceForAPI(t, router, created.ID)
	if current.Valid() || current.LastValidationError == nil || !strings.Contains(*current.LastValidationError, "not online") {
		t.Fatalf("offline validation did not fail closed: %+v", current)
	}
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/hosts/agent-test/workspaces", bytes.NewBufferString(`{"name":"Offline","path":"/data/offline"}`)))
	assertWorkspaceAPIError(t, recorder, http.StatusConflict, "HOST_OFFLINE")
}

func newWorkspaceTestRouter(t *testing.T, gateway *workspaceAPIGateway) (http.Handler, *host.Manager, uint64) {
	t.Helper()
	db := openAPITestDB(t)
	hosts := host.NewManager(db)
	connectionID, err := hosts.Register(host.Registration{AgentID: "agent-test", AgentVersion: "0.1.0", Hostname: "test-host", OS: "linux", Architecture: "amd64"})
	if err != nil {
		t.Fatal(err)
	}
	workspaces := workspace.NewManager(workspace.NewStore(db), hosts)
	workspaces.SetGateway(gateway)
	sessions := session.NewManager(session.NewStore(db), hosts, workspaces)
	return NewRouter(hosts, workspaces, sessions, http.NotFoundHandler(), nil, nil), hosts, connectionID
}

func getWorkspaceForAPI(t *testing.T, router http.Handler, workspaceID string) workspace.Workspace {
	t.Helper()
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/workspaces/"+workspaceID, nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("get workspace status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var current workspace.Workspace
	if err := json.NewDecoder(recorder.Body).Decode(&current); err != nil {
		t.Fatal(err)
	}
	return current
}

func assertWorkspaceAPIError(t *testing.T, recorder *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if recorder.Code != status {
		t.Fatalf("status = %d, want %d, body = %s", recorder.Code, status, recorder.Body.String())
	}
	var response map[string]string
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil || response["error"] != code {
		t.Fatalf("error response = %+v, %v", response, err)
	}
}
