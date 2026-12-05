package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/remote-claude-code-hub/control-plane/internal/host"
	"github.com/remote-claude-code-hub/control-plane/internal/session"
)

type apiGateway struct{}

func (apiGateway) SendCommand(_ context.Context, _, _, messageType, _ string, payload any) (json.RawMessage, error) {
	encoded, _ := json.Marshal(payload)
	var request map[string]any
	_ = json.Unmarshal(encoded, &request)
	switch messageType {
	case "session.create", "session.restart":
		return json.Marshal(map[string]any{"session_id": request["session_id"], "accepted": true})
	case "session.delete":
		return json.Marshal(map[string]any{"session_id": request["session_id"], "deleted": true, "history_deleted": request["delete_history"]})
	default:
		return json.Marshal(map[string]any{"session_id": request["session_id"], "state": "stopped"})
	}
}

func TestSessionHTTPCreateAndStop(t *testing.T) {
	db := openAPITestDB(t)
	hosts := host.NewManager(db)
	if _, err := hosts.Register(host.Registration{AgentID: "agent-test", AgentVersion: "0.1.0", Hostname: "test-host", OS: "linux", Architecture: "amd64"}); err != nil {
		t.Fatal(err)
	}
	sessions := session.NewManager(session.NewStore(db), hosts)
	sessions.SetGateway(apiGateway{})
	router := NewRouter(hosts, sessions, http.NotFoundHandler(), nil)

	body := bytes.NewBufferString(`{"host_id":"agent-test","name":"Demo","working_directory":"/data/demo"}`)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/sessions", body))
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("create status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var created session.Session
	if err := json.NewDecoder(recorder.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/sessions/"+created.ID+"/stop", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("stop status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var stopped session.Session
	if err := json.NewDecoder(recorder.Body).Decode(&stopped); err != nil {
		t.Fatal(err)
	}
	if stopped.State != session.StateStopped {
		t.Fatalf("stopped state = %s", stopped.State)
	}
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/sessions/"+created.ID+"/restart", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("restart status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodDelete, "/api/v1/sessions/"+created.ID+"?delete_history=invalid", nil))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid delete_history status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	for attempt := 0; attempt < 2; attempt++ {
		recorder = httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodDelete, "/api/v1/sessions/"+created.ID+"?delete_history=true", nil))
		if recorder.Code != http.StatusNoContent || recorder.Body.Len() != 0 {
			t.Fatalf("delete status = %d, body = %s", recorder.Code, recorder.Body.String())
		}
	}

	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/sessions", bytes.NewBufferString(`{"host_id":"agent-test","name":"Retained","working_directory":"/data/demo"}`)))
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("second create status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var retained session.Session
	if err := json.NewDecoder(recorder.Body).Decode(&retained); err != nil {
		t.Fatal(err)
	}
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodDelete, "/api/v1/sessions/"+retained.ID, nil))
	if recorder.Code != http.StatusNoContent || recorder.Body.Len() != 0 {
		t.Fatalf("default history retention status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
}
