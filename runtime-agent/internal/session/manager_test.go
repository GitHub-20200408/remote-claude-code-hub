package session

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/remote-claude-code-hub/runtime-agent/internal/process"
	"github.com/remote-claude-code-hub/runtime-agent/internal/storage"
)

func TestHelperProcess(t *testing.T) {
	if os.Getenv("REMOTE_CLAUDE_TEST_HELPER") != "1" {
		return
	}
	for {
		time.Sleep(time.Second)
	}
}

func TestManagerCreatesParallelSessionsAndIsIdempotent(t *testing.T) {
	database, err := storage.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	store := NewStore(database)
	processes := newTestProcessManager()
	manager := NewManager(store, processes, "claude", 5)

	first, err := manager.Create(context.Background(), "request-1", CreatePayload{
		SessionID: "session-1", WorkingDirectory: t.TempDir(), Command: "claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.Started == nil || first.Started.ProcessID <= 0 {
		t.Fatalf("first session did not start: %+v", first)
	}
	duplicate, err := manager.Create(context.Background(), "request-1", CreatePayload{
		SessionID: "session-1", WorkingDirectory: t.TempDir(), Command: "claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	if duplicate.Started != nil || !duplicate.Accepted.Accepted {
		t.Fatalf("duplicate create restarted the process: %+v", duplicate)
	}
	second, err := manager.Create(context.Background(), "request-2", CreatePayload{
		SessionID: "session-2", WorkingDirectory: t.TempDir(), Command: "claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	if second.Started == nil || second.Started.ProcessID == first.Started.ProcessID {
		t.Fatalf("second session is not independent: %+v", second)
	}

	list, err := manager.List()
	if err != nil || len(list.Sessions) != 2 {
		t.Fatalf("List() = %+v, %v", list, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := manager.Stop(ctx, "stop-1", StopPayload{SessionID: "session-1"}); err != nil {
		t.Fatal(err)
	}
	current, err := store.Get("session-1")
	if err != nil || current.State != StateStopped {
		t.Fatalf("stopped session = %+v, %v", current, err)
	}
	if _, ok := processes.Get("session-2"); !ok {
		t.Fatal("stopping session-1 affected session-2")
	}
	if _, err := manager.Stop(ctx, "stop-2", StopPayload{SessionID: "session-2"}); err != nil {
		t.Fatal(err)
	}
}

func TestManagerEnforcesSessionLimit(t *testing.T) {
	database, err := storage.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	manager := NewManager(NewStore(database), newTestProcessManager(), "claude", 1)
	if _, err := manager.Create(context.Background(), "request-1", CreatePayload{SessionID: "session-1", WorkingDirectory: t.TempDir(), Command: "claude"}); err != nil {
		t.Fatal(err)
	}
	_, err = manager.Create(context.Background(), "request-2", CreatePayload{SessionID: "session-2", WorkingDirectory: t.TempDir(), Command: "claude"})
	var protocolErr *ProtocolError
	if !errors.As(err, &protocolErr) || protocolErr.Code != "RESOURCE_LIMIT_EXCEEDED" {
		t.Fatalf("Create() error = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _ = manager.Stop(ctx, "stop-1", StopPayload{SessionID: "session-1"})
}

func TestManagerRejectsArbitraryCommand(t *testing.T) {
	database, err := storage.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	manager := NewManager(NewStore(database), newTestProcessManager(), "claude", 5)
	_, err = manager.Create(context.Background(), "request-1", CreatePayload{
		SessionID: "session-1", WorkingDirectory: t.TempDir(), Command: "bash",
	})
	var protocolErr *ProtocolError
	if !errors.As(err, &protocolErr) || protocolErr.Code != "INVALID_MESSAGE" {
		t.Fatalf("Create() error = %v", err)
	}
}

func TestDuplicateCreateUsesPersistentCommandRecord(t *testing.T) {
	database, err := storage.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	store := NewStore(database)
	manager := NewManager(store, newTestProcessManager(), "claude", 5)
	payload := CreatePayload{SessionID: "session-1", WorkingDirectory: t.TempDir(), Command: "claude"}
	first, err := manager.Create(context.Background(), "request-1", payload)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = manager.Stop(ctx, "stop-1", StopPayload{SessionID: "session-1"})
	}()

	restartedManager := NewManager(store, newTestProcessManager(), "claude", 5)
	duplicate, err := restartedManager.Create(context.Background(), "request-1", payload)
	if err != nil {
		t.Fatal(err)
	}
	if duplicate.Started != nil || duplicate.Accepted.SessionID != first.Accepted.SessionID {
		t.Fatalf("persistent duplicate result = %+v", duplicate)
	}
}

func newTestProcessManager() *process.Manager {
	return process.NewManager(os.Args[0], []string{"-test.run=TestHelperProcess"}, []string{"REMOTE_CLAUDE_TEST_HELPER=1"})
}
