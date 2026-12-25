package session

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/remote-claude-code-hub/runtime-agent/internal/process"
	"github.com/remote-claude-code-hub/runtime-agent/internal/storage"
	"github.com/remote-claude-code-hub/runtime-agent/internal/workspace"
)

func TestHelperProcess(t *testing.T) {
	if os.Getenv("REMOTE_CLAUDE_TEST_HELPER") != "1" {
		return
	}
	if exitFile := os.Getenv("REMOTE_CLAUDE_TEST_EXIT_FILE"); exitFile != "" {
		for {
			if _, err := os.Stat(exitFile); err == nil {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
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
	manager := newTestManager(t, store, processes, "claude", 5)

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
	manager := newTestManager(t, NewStore(database), newTestProcessManager(), "claude", 1)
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
	manager := newTestManager(t, NewStore(database), newTestProcessManager(), "claude", 5)
	_, err = manager.Create(context.Background(), "request-1", CreatePayload{
		SessionID: "session-1", WorkingDirectory: t.TempDir(), Command: "bash",
	})
	var protocolErr *ProtocolError
	if !errors.As(err, &protocolErr) || protocolErr.Code != "INVALID_MESSAGE" {
		t.Fatalf("Create() error = %v", err)
	}
}

func TestManagerRevalidatesWorkspaceOnCreateAndRestart(t *testing.T) {
	database, err := storage.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	store := NewStore(database)
	processes := newTestProcessManager()
	manager := NewManager(store, processes, "claude", 5)
	root := t.TempDir()
	allowed := filepath.Join(root, "allowed")
	outside := filepath.Join(root, "outside")
	for _, directory := range []string{allowed, outside} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	validator, err := workspace.NewValidator([]string{allowed})
	if err != nil {
		t.Fatal(err)
	}
	manager.SetWorkspaceValidator(validator)

	_, err = manager.Create(context.Background(), "create-denied", CreatePayload{
		SessionID: "session-denied", WorkingDirectory: outside, Command: "claude",
	})
	var protocolErr *ProtocolError
	if !errors.As(err, &protocolErr) || protocolErr.Code != "WORKSPACE_ACCESS_DENIED" {
		t.Fatalf("Create(outside) error = %v", err)
	}
	if len(processes.starts) != 0 {
		t.Fatal("denied Create started a process")
	}
	if _, err := store.Get("session-denied"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("denied Create persisted a session: %v", err)
	}

	payload := CreatePayload{SessionID: "session-workspace", WorkingDirectory: allowed, Command: "claude"}
	if _, err := manager.Create(context.Background(), "create-workspace", payload); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := manager.Stop(ctx, "stop-workspace", StopPayload{SessionID: payload.SessionID}); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(allowed); err != nil {
		t.Fatal(err)
	}
	_, err = manager.Restart(ctx, "restart-workspace", StopPayload{SessionID: payload.SessionID})
	if !errors.As(err, &protocolErr) || protocolErr.Code != "WORKSPACE_NOT_FOUND" {
		t.Fatalf("Restart() error = %v", err)
	}
	if len(processes.starts) != 1 {
		t.Fatal("denied Restart started a replacement process")
	}
}

func TestDuplicateCreateUsesPersistentCommandRecord(t *testing.T) {
	database, err := storage.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	store := NewStore(database)
	manager := newTestManager(t, store, newTestProcessManager(), "claude", 5)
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

	restartedManager := newTestManager(t, store, newTestProcessManager(), "claude", 5)
	duplicate, err := restartedManager.Create(context.Background(), "request-1", payload)
	if err != nil {
		t.Fatal(err)
	}
	if duplicate.Started != nil || duplicate.Accepted.SessionID != first.Accepted.SessionID {
		t.Fatalf("persistent duplicate result = %+v", duplicate)
	}
}

type fakeSessionRegistry struct {
	mu       sync.Mutex
	sessions map[int]string
	ready    chan int
}

func (r *fakeSessionRegistry) ActiveSession(processID int, _ string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	sessionID := r.sessions[processID]
	if sessionID == "" {
		return "", errors.New("registry unavailable")
	}
	if r.ready != nil {
		select {
		case r.ready <- processID:
		default:
		}
	}
	return sessionID, nil
}

func (r *fakeSessionRegistry) set(processID int, sessionID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sessions[processID] = sessionID
}

func TestManagerRestartsAfterNaturalExitAndRegistryCleanup(t *testing.T) {
	database, err := storage.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	store := NewStore(database)
	exitFile := filepath.Join(t.TempDir(), "exit")
	processes := &testProcessManager{Manager: process.NewManager(
		os.Args[0], []string{"-test.run=TestHelperProcess", "--"},
		[]string{"REMOTE_CLAUDE_TEST_HELPER=1", "REMOTE_CLAUDE_TEST_EXIT_FILE=" + exitFile},
	)}
	manager := newTestManager(t, store, processes, "claude", 5)
	registry := &fakeSessionRegistry{sessions: make(map[int]string), ready: make(chan int, 1)}
	manager.SetSessionRegistry(registry)
	payload := CreatePayload{SessionID: "session-natural-exit", WorkingDirectory: t.TempDir(), Command: "claude"}
	if _, err := manager.Create(context.Background(), "create-natural-exit", payload); err != nil {
		t.Fatal(err)
	}
	created, err := store.Get(payload.SessionID)
	if err != nil || created.ProcessID == nil {
		t.Fatalf("created Session = %+v, %v", created, err)
	}
	registry.set(*created.ProcessID, created.ClaudeSessionID)
	select {
	case <-registry.ready:
	case <-time.After(5 * time.Second):
		t.Fatal("active session was not confirmed")
	}
	registry.set(*created.ProcessID, "")
	if err := os.WriteFile(exitFile, []byte("exit"), 0o600); err != nil {
		t.Fatal(err)
	}
	var current Session
	for deadline := time.Now().Add(5 * time.Second); ; {
		current, err = store.Get(payload.SessionID)
		if err != nil {
			t.Fatal(err)
		}
		if current.State == StateExited {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("session did not exit: %+v", current)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if current.ExitCode == nil || *current.ExitCode != 0 || current.ClaudeSyncError != "" {
		t.Fatalf("naturally exited Session = %+v", current)
	}
	if err := store.SetClaudeSyncError(payload.SessionID, *created.ProcessID, "stale registry cleanup error"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(exitFile); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := manager.Restart(ctx, "restart-natural-exit", StopPayload{SessionID: payload.SessionID}); err != nil {
		t.Fatal(err)
	}
	current, err = store.Get(payload.SessionID)
	if err != nil || current.State != StateRunning || current.ProcessID == nil || current.ClaudeSyncError != "" {
		t.Fatalf("restarted Session = %+v, %v", current, err)
	}
	if got := processes.starts[1].extraArgs; !reflect.DeepEqual(got, []string{"--resume", created.ClaudeSessionID}) {
		t.Fatalf("Restart arguments = %v", got)
	}
	registry.set(*current.ProcessID, current.ClaudeSessionID)
	if _, err := manager.Stop(ctx, "stop-natural-exit-restart", StopPayload{SessionID: payload.SessionID}); err != nil {
		t.Fatal(err)
	}
}

func TestManagerTracksActiveClaudeSessionAcrossRestartAndDelete(t *testing.T) {
	database, err := storage.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	store := NewStore(database)
	processes := newTestProcessManager()
	manager := newTestManager(t, store, processes, "claude", 5)
	registry := &fakeSessionRegistry{sessions: make(map[int]string)}
	manager.SetSessionRegistry(registry)
	cleaner := &fakeHistoryCleaner{}
	manager.SetHistoryCleaner(cleaner)
	payload := CreatePayload{SessionID: "session-active", WorkingDirectory: t.TempDir(), Command: "claude"}
	if _, err := manager.Create(context.Background(), "create-active", payload); err != nil {
		t.Fatal(err)
	}
	created, err := store.Get(payload.SessionID)
	if err != nil || created.ProcessID == nil {
		t.Fatalf("created Session = %+v, %v", created, err)
	}
	registry.set(*created.ProcessID, created.ClaudeSessionID)
	const switched = "22222222-2222-4222-8222-222222222222"
	registry.set(*created.ProcessID, switched)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := manager.Stop(ctx, "stop-active", StopPayload{SessionID: payload.SessionID}); err != nil {
		t.Fatal(err)
	}
	current, err := store.Get(payload.SessionID)
	if err != nil || current.ClaudeSessionID != switched {
		t.Fatalf("active binding after switch = %+v, %v", current, err)
	}
	if _, err := manager.Restart(ctx, "restart-active", StopPayload{SessionID: payload.SessionID}); err != nil {
		t.Fatal(err)
	}
	current, err = store.Get(payload.SessionID)
	if err != nil || current.ProcessID == nil {
		t.Fatal(err)
	}
	registry.set(*current.ProcessID, current.ClaudeSessionID)
	if got := processes.starts[1].extraArgs; !reflect.DeepEqual(got, []string{"--resume", switched}) {
		t.Fatalf("Restart arguments = %v, want current UUID %q", got, switched)
	}
	registry.set(*current.ProcessID, created.ClaudeSessionID)
	if _, err := manager.Stop(ctx, "stop-active-back", StopPayload{SessionID: payload.SessionID}); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Delete(ctx, "delete-active", DeletePayload{SessionID: payload.SessionID, DeleteHistory: true}); err != nil {
		t.Fatal(err)
	}
	if len(cleaner.calls) != 1 || cleaner.calls[0].claudeSessionID != created.ClaudeSessionID {
		t.Fatalf("history cleaner did not use the last active UUID: %+v", cleaner.calls)
	}
}

func TestManagerLateExitDoesNotAffectReplacement(t *testing.T) {
	database, err := storage.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	store := NewStore(database)
	processes := newTestProcessManager()
	manager := newTestManager(t, store, processes, "claude", 5)
	registry := &fakeSessionRegistry{sessions: make(map[int]string)}
	manager.SetSessionRegistry(registry)
	events := &managerEvents{}
	manager.SetEventSink(events)

	const sessionID = "session-late-exit"
	const claudeSessionID = "11111111-1111-4111-8111-111111111111"
	now := time.Now().UTC()
	if err := store.Create(Session{
		ID: sessionID, State: StateRunning, WorkingDirectory: t.TempDir(), ClaudeSessionID: claudeSessionID,
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	oldProcess, err := processes.Start(sessionID, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateState(sessionID, StateRunning, &oldProcess.PID, nil); err != nil {
		t.Fatal(err)
	}
	registry.set(oldProcess.PID, claudeSessionID)
	manager.startTracker(sessionID, oldProcess)

	stopped, err := processes.Stop(sessionID)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the old process")
	}
	replacement, err := processes.Start(sessionID, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if replacement == oldProcess {
		t.Fatal("replacement reused the old process")
	}
	t.Cleanup(func() {
		manager.stopTracker(sessionID)
		if started, err := processes.Stop(sessionID); err == nil {
			select {
			case <-started.Done():
			case <-time.After(5 * time.Second):
				t.Error("timed out cleaning up the replacement process")
			}
		}
	})
	if err := store.UpdateState(sessionID, StateRunning, &replacement.PID, nil); err != nil {
		t.Fatal(err)
	}
	registry.set(replacement.PID, claudeSessionID)
	manager.startTracker(sessionID, replacement)

	manager.waitForExit(sessionID, oldProcess)

	current, err := store.Get(sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if current.State != StateRunning || current.ProcessID == nil || *current.ProcessID != replacement.PID || current.ExitCode != nil {
		t.Fatalf("late exit changed the replacement state: %+v", current)
	}
	manager.trackerMu.Lock()
	tracker, ok := manager.trackers[sessionID]
	manager.trackerMu.Unlock()
	if !ok || tracker.processID != replacement.PID {
		t.Fatalf("late exit removed the replacement tracker: %+v, %v", tracker, ok)
	}
	select {
	case <-tracker.done:
		t.Fatal("late exit canceled the replacement tracker")
	default:
	}
	for _, event := range events.snapshot() {
		if event.messageType == "session.exited" {
			t.Fatalf("late exit emitted an exit event for the replacement: %+v", event.payload)
		}
	}
}

func TestStoreUpdatesCurrentClaudeSessionConditionally(t *testing.T) {
	database, err := storage.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	store := NewStore(database)
	now := time.Now().UTC()
	const first = "11111111-1111-4111-8111-111111111111"
	const second = "22222222-2222-4222-8222-222222222222"
	if err := store.Create(Session{ID: "active", State: StateRunning, WorkingDirectory: t.TempDir(), ClaudeSessionID: first, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	pid := 42
	if err := store.UpdateState("active", StateRunning, &pid, nil); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateClaudeSession("active", 42, first, second); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateClaudeSession("active", 42, second, first); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateClaudeSession("active", 43, first, second); err == nil {
		t.Fatal("stale process updated the active UUID")
	}
	current, err := store.Get("active")
	if err != nil || current.ClaudeSessionID != first {
		t.Fatalf("current binding = %+v, %v", current, err)
	}
}

func intPointer(value int) *int { return &value }

func TestManagerRestartConstraintsResetAndReplay(t *testing.T) {
	database, err := storage.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	store := NewStore(database)
	processes := newTestProcessManager()
	manager := newTestManager(t, store, processes, "claude", 5)
	registry := &fakeSessionRegistry{sessions: make(map[int]string)}
	manager.SetSessionRegistry(registry)
	workingDirectory := t.TempDir()
	payload := CreatePayload{SessionID: "session-restart", WorkingDirectory: workingDirectory, Command: "claude"}
	if _, err := manager.Create(context.Background(), "create-restart", payload); err != nil {
		t.Fatal(err)
	}
	created, err := store.Get(payload.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	assertCanonicalUUIDv4(t, created.ClaudeSessionID)
	registry.set(*created.ProcessID, created.ClaudeSessionID)
	if len(processes.starts) != 1 || !reflect.DeepEqual(processes.starts[0].extraArgs, []string{"--session-id", created.ClaudeSessionID}) {
		t.Fatalf("Create start arguments = %+v, Claude UUID = %q", processes.starts, created.ClaudeSessionID)
	}
	oldProcess, ok := processes.Get(payload.SessionID)
	if !ok {
		t.Fatal("created process is not registered")
	}

	if _, err := manager.Restart(context.Background(), "restart-running", StopPayload{SessionID: payload.SessionID}); err == nil {
		t.Fatal("Restart unexpectedly accepted a running session")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := manager.Stop(ctx, "stop-restart", StopPayload{SessionID: payload.SessionID}); err != nil {
		t.Fatal(err)
	}
	exitCode := 17
	if err := store.UpdateState(payload.SessionID, StateStopped, nil, &exitCode); err != nil {
		t.Fatal(err)
	}
	before, err := store.Get(payload.SessionID)
	if err != nil || before.ProcessID == nil || before.ExitCode == nil || before.ExitedAt == nil {
		t.Fatalf("stopped session did not retain fields to reset: %+v, %v", before, err)
	}

	restarted, err := manager.Restart(ctx, "restart-1", StopPayload{SessionID: payload.SessionID})
	if err != nil {
		t.Fatal(err)
	}
	if !restarted.Accepted.Accepted || restarted.Started == nil {
		t.Fatalf("Restart result = %+v", restarted)
	}
	newProcess, ok := processes.Get(payload.SessionID)
	if !ok || newProcess == oldProcess {
		t.Fatal("Restart did not replace the old process")
	}
	current, err := store.Get(payload.SessionID)
	if err != nil || current.State != StateRunning || current.ProcessID == nil || current.ExitCode != nil || current.ExitedAt != nil {
		t.Fatalf("restarted session fields = %+v, %v", current, err)
	}
	registry.set(*current.ProcessID, current.ClaudeSessionID)
	if current.ClaudeSessionID != created.ClaudeSessionID {
		t.Fatalf("Restart changed Claude UUID from %q to %q", created.ClaudeSessionID, current.ClaudeSessionID)
	}
	if len(processes.starts) != 2 || !reflect.DeepEqual(processes.starts[1].extraArgs, []string{"--resume", created.ClaudeSessionID}) {
		t.Fatalf("Restart start arguments = %+v, Claude UUID = %q", processes.starts, created.ClaudeSessionID)
	}

	duplicate, err := manager.Restart(ctx, "restart-1", StopPayload{SessionID: payload.SessionID})
	if err != nil {
		t.Fatal(err)
	}
	if duplicate.Started != nil || !duplicate.Accepted.Accepted {
		t.Fatalf("duplicate Restart result = %+v", duplicate)
	}
	if afterReplay, ok := processes.Get(payload.SessionID); !ok || afterReplay != newProcess {
		t.Fatal("duplicate Restart started another process")
	}
	if _, err := manager.Stop(ctx, "stop-restarted", StopPayload{SessionID: payload.SessionID}); err != nil {
		t.Fatal(err)
	}
}

func TestManagerDeleteUnknownAndReplayAfterRemoval(t *testing.T) {
	database, err := storage.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	store := NewStore(database)
	processes := newTestProcessManager()
	manager := newTestManager(t, store, processes, "claude", 5)
	payload := CreatePayload{SessionID: "session-delete", WorkingDirectory: t.TempDir(), Command: "claude"}
	if _, err := manager.Create(context.Background(), "create-delete", payload); err != nil {
		t.Fatal(err)
	}
	started, ok := processes.Get(payload.SessionID)
	if !ok {
		t.Fatal("created process is not registered")
	}
	if err := store.UpdateState(payload.SessionID, StateUnknown, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Restart(context.Background(), "restart-unknown", StopPayload{SessionID: payload.SessionID}); err == nil {
		t.Fatal("Restart unexpectedly accepted an unknown session")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	deleted, err := manager.Delete(ctx, "delete-1", DeletePayload{SessionID: payload.SessionID})
	if err != nil || !deleted.Deleted || deleted.HistoryDeleted || deleted.SessionID != payload.SessionID {
		t.Fatalf("Delete result = %+v, %v", deleted, err)
	}
	select {
	case <-started.Done():
	default:
		t.Fatal("Delete returned before the process stopped")
	}
	if _, err := store.Get(payload.SessionID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("deleted session lookup error = %v, want sql.ErrNoRows", err)
	}
	record, err := store.GetCommand("delete-1", "session.delete")
	if err != nil {
		t.Fatalf("delete command record was not retained: %v", err)
	}
	if !strings.Contains(string(record.Result), `"history_deleted":false`) {
		t.Fatalf("delete tombstone does not explicitly contain history_deleted=false: %s", record.Result)
	}

	restartedManager := newTestManager(t, store, newTestProcessManager(), "claude", 5)
	duplicate, err := restartedManager.Delete(ctx, "delete-1", DeletePayload{SessionID: payload.SessionID})
	if err != nil || duplicate != deleted {
		t.Fatalf("duplicate Delete result = %+v, %v", duplicate, err)
	}
}

func TestManagerDeleteRequiresSessionRecord(t *testing.T) {
	database, err := storage.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	manager := newTestManager(t, NewStore(database), newTestProcessManager(), "claude", 5)
	for _, sessionID := range []string{"orphan-delete", "entirely-missing"} {
		_, err := manager.Delete(context.Background(), "delete-"+sessionID, DeletePayload{SessionID: sessionID})
		var protocolErr *ProtocolError
		if !errors.As(err, &protocolErr) || protocolErr.Code != "SESSION_NOT_FOUND" {
			t.Fatalf("Delete(%q) error = %v, want SESSION_NOT_FOUND", sessionID, err)
		}
		if _, err := NewStore(database).GetCommand("delete-"+sessionID, "session.delete"); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("Delete(%q) saved a tombstone after failure: %v", sessionID, err)
		}
	}
}

func TestManagerDeleteHistoryUsesCurrentBinding(t *testing.T) {
	database, err := storage.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	store := NewStore(database)
	processes := newTestProcessManager()
	manager := newTestManager(t, store, processes, "claude", 5)
	registry := &fakeSessionRegistry{sessions: make(map[int]string)}
	manager.SetSessionRegistry(registry)
	cleaner := &fakeHistoryCleaner{}
	manager.SetHistoryCleaner(cleaner)
	payload := CreatePayload{SessionID: "session-current-delete", WorkingDirectory: t.TempDir(), Command: "claude"}
	if _, err := manager.Create(context.Background(), "create-current-delete", payload); err != nil {
		t.Fatal(err)
	}
	current, err := store.Get(payload.SessionID)
	if err != nil || current.ProcessID == nil {
		t.Fatal(err)
	}
	const active = "33333333-3333-4333-8333-333333333333"
	registry.set(*current.ProcessID, active)
	deleted, err := manager.Delete(context.Background(), "delete-current", DeletePayload{SessionID: payload.SessionID, DeleteHistory: true})
	if err != nil || !deleted.HistoryDeleted {
		t.Fatalf("Delete() = %+v, %v", deleted, err)
	}
	if len(cleaner.calls) != 1 || cleaner.calls[0].claudeSessionID != active {
		t.Fatalf("history cleaner calls = %+v, want active UUID %q", cleaner.calls, active)
	}
}

func TestManagerDeleteHistoryFailureCanRetryAndReplay(t *testing.T) {
	database, err := storage.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	store := NewStore(database)
	processes := newTestProcessManager()
	manager := newTestManager(t, store, processes, "claude", 5)
	registry := &fakeSessionRegistry{sessions: make(map[int]string)}
	manager.SetSessionRegistry(registry)
	cleaner := &fakeHistoryCleaner{err: errors.New("history is temporarily locked")}
	events := &managerEvents{}
	manager.SetHistoryCleaner(cleaner)
	manager.SetEventSink(events)
	workingDirectory := t.TempDir()
	payload := CreatePayload{SessionID: "session-history", WorkingDirectory: workingDirectory, Command: "claude"}
	if _, err := manager.Create(context.Background(), "create-history", payload); err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = manager.Stop(ctx, "cleanup-history-test", StopPayload{SessionID: payload.SessionID})
	}()
	created, err := store.Get(payload.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	started, ok := processes.Get(payload.SessionID)
	if !ok {
		t.Fatal("created process is not registered")
	}
	registry.set(started.PID, created.ClaudeSessionID)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	deletePayload := DeletePayload{SessionID: payload.SessionID, DeleteHistory: true}
	_, err = manager.Delete(ctx, "delete-history", deletePayload)
	var protocolErr *ProtocolError
	if !errors.As(err, &protocolErr) || protocolErr.Code != "HISTORY_DELETE_FAILED" || !protocolErr.Retryable {
		t.Fatalf("Delete history error = %v, want retryable HISTORY_DELETE_FAILED", err)
	}
	select {
	case <-started.Done():
	default:
		t.Fatal("Delete history failure returned before the process stopped")
	}
	current, err := store.Get(payload.SessionID)
	if err != nil || current.State != StateStopped || current.ClaudeSessionID != created.ClaudeSessionID {
		t.Fatalf("session after history cleanup failure = %+v, %v", current, err)
	}
	if _, err := store.GetCommand("delete-history", "session.delete"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("failed history cleanup saved a tombstone: %v", err)
	}
	if len(cleaner.calls) != 1 || cleaner.calls[0].claudeSessionID != created.ClaudeSessionID || cleaner.calls[0].workingDirectory != workingDirectory {
		t.Fatalf("history cleaner calls = %+v", cleaner.calls)
	}
	foundStopped := false
	for _, event := range events.snapshot() {
		stopped, ok := event.payload.(Stopped)
		if event.messageType == "session.stopped" && ok && stopped.SessionID == payload.SessionID && stopped.State == StateStopped {
			foundStopped = true
		}
	}
	if !foundStopped {
		t.Fatalf("history cleanup failure did not emit session.stopped: %+v", events.snapshot())
	}

	cleaner.err = nil
	deleted, err := manager.Delete(ctx, "delete-history", deletePayload)
	if err != nil || !deleted.Deleted || !deleted.HistoryDeleted {
		t.Fatalf("retried Delete result = %+v, %v", deleted, err)
	}
	if _, err := store.Get(payload.SessionID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("successful history deletion retained the session: %v", err)
	}
	replayedManager := newTestManager(t, store, newTestProcessManager(), "claude", 5)
	replayed, err := replayedManager.Delete(ctx, "delete-history", deletePayload)
	if err != nil || replayed != deleted {
		t.Fatalf("replayed Delete result = %+v, %v, want %+v", replayed, err, deleted)
	}
	if len(cleaner.calls) != 2 {
		t.Fatalf("tombstone replay invoked history cleanup: %+v", cleaner.calls)
	}
}

func TestStoreResetForStart(t *testing.T) {
	database, err := storage.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	store := NewStore(database)
	now := time.Now().UTC()
	if err := store.Create(Session{ID: "reset", State: StateStopped, WorkingDirectory: t.TempDir(), ClaudeSessionID: "11111111-1111-4111-8111-111111111111", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	pid, exitCode := 123, 9
	if err := store.UpdateState("reset", StateExited, &pid, &exitCode); err != nil {
		t.Fatal(err)
	}
	if err := store.ResetForStart("reset"); err != nil {
		t.Fatal(err)
	}
	current, err := store.Get("reset")
	if err != nil {
		t.Fatal(err)
	}
	if current.State != StateCreating || current.ProcessID != nil || current.ExitCode != nil || current.ExitedAt != nil {
		t.Fatalf("ResetForStart session = %+v", current)
	}
}

func assertCanonicalUUIDv4(t *testing.T, value string) {
	t.Helper()
	if len(value) != 36 || value != strings.ToLower(value) {
		t.Fatalf("Claude session ID %q is not canonical", value)
	}
	for _, position := range []int{8, 13, 18, 23} {
		if value[position] != '-' {
			t.Fatalf("Claude session ID %q is missing a canonical hyphen", value)
		}
	}
	decoded, err := hex.DecodeString(strings.ReplaceAll(value, "-", ""))
	if err != nil || len(decoded) != 16 {
		t.Fatalf("Claude session ID %q is not hexadecimal: %v", value, err)
	}
	if decoded[6]>>4 != 4 || decoded[8]&0xc0 != 0x80 {
		t.Fatalf("Claude session ID %q is not an RFC 4122 UUIDv4", value)
	}
}

type historyCall struct {
	claudeSessionID  string
	workingDirectory string
}

type fakeHistoryCleaner struct {
	err   error
	calls []historyCall
}

func (c *fakeHistoryCleaner) Delete(claudeSessionID, workingDirectory string) error {
	c.calls = append(c.calls, historyCall{claudeSessionID: claudeSessionID, workingDirectory: workingDirectory})
	return c.err
}

type fakeHistoryInspector struct {
	has   bool
	err   error
	calls []historyCall
}

func (i *fakeHistoryInspector) HasConversation(claudeSessionID, workingDirectory string) (bool, error) {
	i.calls = append(i.calls, historyCall{claudeSessionID: claudeSessionID, workingDirectory: workingDirectory})
	return i.has, i.err
}

type managerEvent struct {
	messageType string
	payload     any
}

type managerEvents struct {
	mu     sync.Mutex
	events []managerEvent
}

func (e *managerEvents) SendSessionEvent(messageType string, payload any) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.events = append(e.events, managerEvent{messageType: messageType, payload: payload})
	return nil
}

func (e *managerEvents) snapshot() []managerEvent {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]managerEvent(nil), e.events...)
}

func newTestManager(t *testing.T, store *Store, processes ProcessManager, command string, maxSessions int) *Manager {
	t.Helper()
	manager := NewManager(store, processes, command, maxSessions)
	validator, err := workspace.NewValidator([]string{os.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	manager.SetWorkspaceValidator(validator)
	return manager
}

type testStart struct {
	sessionID        string
	workingDirectory string
	extraArgs        []string
}

type testProcessManager struct {
	*process.Manager
	starts []testStart
}

func (m *testProcessManager) Start(sessionID, workingDirectory string, extraArgs []string) (*process.Process, error) {
	m.starts = append(m.starts, testStart{
		sessionID: sessionID, workingDirectory: workingDirectory, extraArgs: append([]string(nil), extraArgs...),
	})
	return m.Manager.Start(sessionID, workingDirectory, extraArgs)
}

func newTestProcessManager() *testProcessManager {
	return &testProcessManager{Manager: process.NewManager(os.Args[0], []string{"-test.run=TestHelperProcess", "--"}, []string{"REMOTE_CLAUDE_TEST_HELPER=1"})}
}
