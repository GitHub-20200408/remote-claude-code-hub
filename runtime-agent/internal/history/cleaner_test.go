package history

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

const (
	testSessionID  = "11111111-1111-4111-8111-111111111111"
	otherSessionID = "22222222-2222-4222-8222-222222222222"
)

func TestCleanerTreatsMissingFilesAsDeleted(t *testing.T) {
	root := filepath.Join(t.TempDir(), "missing-config")
	if err := NewCleaner(root).Delete(testSessionID, t.TempDir()); err != nil {
		t.Fatalf("Delete() with missing config files: %v", err)
	}
}

func TestCleanerHasConversationRequiresConversationRecords(t *testing.T) {
	workingDirectory := t.TempDir()
	root := t.TempDir()
	cleaner := NewCleaner(root)
	if has, err := cleaner.HasConversation(testSessionID, workingDirectory); err != nil || has {
		t.Fatalf("missing history = %v, %v", has, err)
	}
	path := filepath.Join(root, "projects", "project", testSessionID+".jsonl")
	writeTestFile(t, path, modeHistoryLine(t))
	if has, err := cleaner.HasConversation(testSessionID, workingDirectory); err != nil || has {
		t.Fatalf("metadata-only history = %v, %v", has, err)
	}
	writeTestFile(t, path, projectHistoryLines(t, testSessionID, workingDirectory))
	if has, err := cleaner.HasConversation(testSessionID, workingDirectory); err != nil || !has {
		t.Fatalf("conversation history = %v, %v", has, err)
	}
	if _, err := cleaner.HasConversation(testSessionID, filepath.Join(workingDirectory, "other")); err == nil {
		t.Fatal("HasConversation accepted conflicting working directories")
	}
}

func TestCleanerHandlesOnlySharedHistory(t *testing.T) {
	root := t.TempDir()
	workingDirectory := filepath.Join(t.TempDir(), "work space")
	matching := sharedHistoryLine(t, testSessionID, "", workingDirectory)
	otherCwd := sharedHistoryLine(t, testSessionID, "", filepath.Join(workingDirectory, "other"))
	otherSession := sharedHistoryLine(t, otherSessionID, "", workingDirectory)
	writeTestFile(t, filepath.Join(root, "history.jsonl"), append(append(matching, otherCwd...), otherSession...))

	if err := NewCleaner(root).Delete(testSessionID, workingDirectory); err != nil {
		t.Fatalf("Delete() with only shared history: %v", err)
	}
	assertFileContent(t, filepath.Join(root, "history.jsonl"), append(otherCwd, otherSession...))
	if err := NewCleaner(root).Delete(testSessionID, workingDirectory); err != nil {
		t.Fatalf("idempotent Delete(): %v", err)
	}
}

func TestCleanerDeletesOnlyMatchingSessionAndWorkingDirectory(t *testing.T) {
	root := t.TempDir()
	workingDirectory := filepath.Join(t.TempDir(), "work space")
	projectHistory := projectHistoryLines(t, testSessionID, workingDirectory)
	otherProjectHistory := projectHistoryLines(t, otherSessionID, workingDirectory)
	projectPath := filepath.Join(root, "projects", "project-a", testSessionID+".jsonl")
	otherProjectPath := filepath.Join(root, "projects", "project-b", otherSessionID+".jsonl")
	writeTestFile(t, projectPath, projectHistory)
	writeTestFile(t, otherProjectPath, otherProjectHistory)
	memoryPath := filepath.Join(root, "projects", "project-a", "memory.md")
	writeTestFile(t, memoryPath, []byte("keep memory"))
	settingsPath := filepath.Join(root, ".claude.json")
	writeTestFile(t, settingsPath, []byte("keep settings"))

	matchingProject := sharedHistoryLine(t, testSessionID, "", workingDirectory)
	matchingCwd := sharedHistoryLine(t, testSessionID, workingDirectory, "")
	otherCwd := sharedHistoryLine(t, testSessionID, "", filepath.Join(workingDirectory, "other"))
	conflictingDirectory := sharedHistoryLine(t, testSessionID, workingDirectory, filepath.Join(workingDirectory, "conflict"))
	otherSession := sharedHistoryLine(t, otherSessionID, "", workingDirectory)
	malformed := []byte("{\"incomplete\"\r\n")
	shared := make([]byte, 0)
	for _, line := range [][]byte{matchingProject, matchingCwd, otherCwd, conflictingDirectory, otherSession, malformed} {
		shared = append(shared, line...)
	}
	historyPath := filepath.Join(root, "history.jsonl")
	writeTestFile(t, historyPath, shared)

	if err := NewCleaner(root).Delete(testSessionID, workingDirectory); err != nil {
		t.Fatalf("Delete(): %v", err)
	}
	if _, err := os.Lstat(projectPath); !os.IsNotExist(err) {
		t.Fatalf("matching project history still exists: %v", err)
	}
	assertFileContent(t, otherProjectPath, otherProjectHistory)
	assertFileContent(t, memoryPath, []byte("keep memory"))
	assertFileContent(t, settingsPath, []byte("keep settings"))
	wantShared := append(append(append(append([]byte(nil), otherCwd...), conflictingDirectory...), otherSession...), malformed...)
	assertFileContent(t, historyPath, wantShared)
	if _, err := os.Stat(filepath.Join(root, "projects", "project-a")); err != nil {
		t.Fatalf("project directory was removed: %v", err)
	}
	matches, err := filepath.Glob(filepath.Join(root, ".history.jsonl.*"))
	if err != nil || len(matches) != 0 {
		t.Fatalf("temporary history files remain: %v, %v", matches, err)
	}
}

func TestCleanerAllowsMatchingProjectRecordsWithoutCwd(t *testing.T) {
	workingDirectory := t.TempDir()
	tests := map[string][]byte{
		"mode followed by records with cwd":      append(modeHistoryLine(t), projectHistoryLines(t, testSessionID, workingDirectory)...),
		"only mode record":                       modeHistoryLine(t),
		"known internal records without session": append(modeHistoryLine(t), []byte("{\"type\":\"file-history-delta\"}\n{\"type\":\"file-history-snapshot\"}\n")...),
	}
	for name, contents := range tests {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "projects", "project", testSessionID+".jsonl")
			writeTestFile(t, path, contents)
			if err := NewCleaner(root).Delete(testSessionID, workingDirectory); err != nil {
				t.Fatalf("Delete() rejected matching records without cwd: %v", err)
			}
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Fatalf("matching project history still exists: %v", err)
			}
		})
	}
}

func TestCleanerRejectsInvalidProjectMetadataWithoutTouchingSharedHistory(t *testing.T) {
	workingDirectory := t.TempDir()
	tests := map[string][]byte{
		"wrong session ID":                      projectHistoryLines(t, otherSessionID, workingDirectory),
		"wrong session ID without cwd":          projectHistoryLines(t, otherSessionID, ""),
		"missing session ID":                    append(modeHistoryLine(t), []byte("{\"type\":\"user\"}\n")...),
		"wrong cwd":                             projectHistoryLines(t, testSessionID, filepath.Join(workingDirectory, "other")),
		"malformed JSON":                        []byte("not-json\n"),
		"empty file":                            {},
		"only internal records without session": []byte("{\"type\":\"file-history-delta\"}\n"),
	}
	for name, contents := range tests {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			projectPath := filepath.Join(root, "projects", "project", testSessionID+".jsonl")
			writeTestFile(t, projectPath, contents)
			shared := sharedHistoryLine(t, testSessionID, "", workingDirectory)
			historyPath := filepath.Join(root, "history.jsonl")
			writeTestFile(t, historyPath, shared)

			if err := NewCleaner(root).Delete(testSessionID, workingDirectory); err == nil {
				t.Fatal("Delete() accepted invalid project metadata")
			}
			assertFileContent(t, projectPath, contents)
			assertFileContent(t, historyPath, shared)
		})
	}
}

func TestCleanerRejectsSymbolicLinks(t *testing.T) {
	workingDirectory := t.TempDir()
	t.Run("project history", func(t *testing.T) {
		root := t.TempDir()
		target := filepath.Join(root, "target.jsonl")
		contents := projectHistoryLines(t, testSessionID, workingDirectory)
		writeTestFile(t, target, contents)
		path := filepath.Join(root, "projects", "project", testSessionID+".jsonl")
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Skipf("symbolic links are unavailable: %v", err)
		}
		if err := NewCleaner(root).Delete(testSessionID, workingDirectory); err == nil {
			t.Fatal("Delete() followed a project history symbolic link")
		}
		assertFileContent(t, target, contents)
	})

	t.Run("shared history", func(t *testing.T) {
		root := t.TempDir()
		target := filepath.Join(root, "target-history.jsonl")
		contents := sharedHistoryLine(t, testSessionID, "", workingDirectory)
		writeTestFile(t, target, contents)
		path := filepath.Join(root, "history.jsonl")
		if err := os.Symlink(target, path); err != nil {
			t.Skipf("symbolic links are unavailable: %v", err)
		}
		if err := NewCleaner(root).Delete(testSessionID, workingDirectory); err == nil {
			t.Fatal("Delete() followed a shared history symbolic link")
		}
		assertFileContent(t, target, contents)
	})
}

func TestCleanerRejectsNonRegularFiles(t *testing.T) {
	workingDirectory := t.TempDir()
	t.Run("project history", func(t *testing.T) {
		root := t.TempDir()
		path := filepath.Join(root, "projects", "project", testSessionID+".jsonl")
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := NewCleaner(root).Delete(testSessionID, workingDirectory); err == nil {
			t.Fatal("Delete() accepted a directory as project history")
		}
		if info, err := os.Stat(path); err != nil || !info.IsDir() {
			t.Fatalf("non-regular project history was removed: %v", err)
		}
	})

	t.Run("shared history", func(t *testing.T) {
		root := t.TempDir()
		path := filepath.Join(root, "history.jsonl")
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := NewCleaner(root).Delete(testSessionID, workingDirectory); err == nil {
			t.Fatal("Delete() accepted a directory as shared history")
		}
	})
}

func TestCleanerRejectsNonCanonicalUUID(t *testing.T) {
	for _, value := range []string{
		"", "../" + testSessionID, "11111111-1111-1111-8111-111111111111",
		"11111111-1111-4111-0111-111111111111", "11111111-1111-4111-8111-11111111111A",
	} {
		if err := NewCleaner(t.TempDir()).Delete(value, t.TempDir()); err == nil {
			t.Errorf("Delete() accepted non-canonical UUIDv4 %q", value)
		}
	}
	if !canonicalUUIDv4(testSessionID) {
		t.Fatalf("canonicalUUIDv4 rejected %q", testSessionID)
	}
}

func modeHistoryLine(t *testing.T) []byte {
	t.Helper()
	line, err := json.Marshal(map[string]any{"sessionId": testSessionID, "type": "mode", "mode": "default"})
	if err != nil {
		t.Fatal(err)
	}
	return append(line, '\n')
}

func projectHistoryLines(t *testing.T, sessionID, workingDirectory string) []byte {
	t.Helper()
	var result []byte
	for _, recordType := range []string{"user", "assistant"} {
		line, err := json.Marshal(map[string]any{
			"sessionId": sessionID, "cwd": workingDirectory, "type": recordType, "message": recordType + " message",
		})
		if err != nil {
			t.Fatal(err)
		}
		result = append(result, line...)
		result = append(result, '\n')
	}
	return result
}

func sharedHistoryLine(t *testing.T, sessionID, cwd, project string) []byte {
	t.Helper()
	line, err := json.Marshal(map[string]any{
		"sessionId": sessionID, "cwd": cwd, "project": project, "display": "history entry",
	})
	if err != nil {
		t.Fatal(err)
	}
	return append(line, '\n')
}

func writeTestFile(t *testing.T, path string, contents []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertFileContent(t *testing.T, path string, expected []byte) {
	t.Helper()
	actual, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(actual, expected) {
		t.Fatalf("file %s = %q, want %q", path, actual, expected)
	}
}
