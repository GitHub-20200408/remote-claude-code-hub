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

func (apiGateway) SendCommand(_ context.Context, _, messageType, _ string, payload any) (json.RawMessage, error) {
	switch messageType {
	case "session.create":
		encoded, _ := json.Marshal(payload)
		var request map[string]any
		_ = json.Unmarshal(encoded, &request)
		return json.Marshal(map[string]any{"session_id": request["session_id"], "accepted": true})
	default:
		return json.Marshal(map[string]any{"state": "stopped"})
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
	router := NewRouter(hosts, sessions, http.NotFoundHandler())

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
}
