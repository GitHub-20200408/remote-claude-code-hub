package history

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestSessionRegistryReadsActiveSession(t *testing.T) {
	if os.PathSeparator != '/' {
		t.Skip("requires Linux /proc")
	}
	root := t.TempDir()
	workingDirectory := t.TempDir()
	writeActiveRegistry(t, root, os.Getpid(), workingDirectory, testSessionID, currentProcessStartForTest(t, os.Getpid()))
	actual, err := NewSessionRegistry(root).ActiveSession(os.Getpid(), workingDirectory)
	if err != nil || actual != testSessionID {
		t.Fatalf("ActiveSession() = %q, %v", actual, err)
	}
}

func TestSessionRegistryRejectsInvalidOrStaleIdentity(t *testing.T) {
	if os.PathSeparator != '/' {
		t.Skip("requires Linux /proc")
	}
	workingDirectory := t.TempDir()
	for name, mutate := range map[string]func(*map[string]any){
		"wrong pid": func(record *map[string]any) { (*record)["pid"] = os.Getpid() + 1 },
		"wrong cwd": func(record *map[string]any) { (*record)["cwd"] = filepath.Join(workingDirectory, "other") },
		"wrong process start": func(record *map[string]any) { (*record)["procStart"] = "1" },
		"missing process start": func(record *map[string]any) { delete(*record, "procStart") },
		"invalid uuid": func(record *map[string]any) { (*record)["sessionId"] = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			start := currentProcessStartForTest(t, os.Getpid())
			writeActiveRegistry(t, root, os.Getpid(), workingDirectory, testSessionID, start)
			path := filepath.Join(root, "sessions", fmt.Sprintf("%d.json", os.Getpid()))
			var record map[string]any
			data, err := os.ReadFile(path)
			if err != nil || json.Unmarshal(data, &record) != nil {
				t.Fatalf("read fixture: %v", err)
			}
			mutate(&record)
			data, _ = json.Marshal(record)
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := NewSessionRegistry(root).ActiveSession(os.Getpid(), workingDirectory); !errors.Is(err, ErrSessionRegistryMismatch) {
				t.Fatalf("ActiveSession() error = %v, want identity mismatch", err)
			}
		})
	}
}

func TestSessionRegistryRejectsSymlinkAndUnavailableRecords(t *testing.T) {
	if os.PathSeparator != '/' {
		t.Skip("requires Linux /proc")
	}
	root := t.TempDir()
	workingDirectory := t.TempDir()
	path := filepath.Join(root, "sessions", fmt.Sprintf("%d.json", os.Getpid()))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewSessionRegistry(root).ActiveSession(os.Getpid(), workingDirectory); !errors.Is(err, ErrSessionRegistryUnavailable) {
		t.Fatalf("partial JSON error = %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "target.json")
	writeActiveRegistry(t, root, os.Getpid(), workingDirectory, testSessionID, currentProcessStartForTest(t, os.Getpid()))
	if err := os.Rename(path, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := NewSessionRegistry(root).ActiveSession(os.Getpid(), workingDirectory); !errors.Is(err, ErrSessionRegistryMismatch) {
		t.Fatalf("symlink error = %v", err)
	}
}

func writeActiveRegistry(t *testing.T, root string, pid int, cwd, sessionID, start string) {
	t.Helper()
	path := filepath.Join(root, "sessions", fmt.Sprintf("%d.json", pid))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(map[string]any{"pid": pid, "sessionId": sessionID, "cwd": cwd, "procStart": start})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func currentProcessStartForTest(t *testing.T, pid int) string {
	t.Helper()
	start, err := currentProcessStart(pid)
	if err != nil {
		t.Fatal(err)
	}
	return start
}
