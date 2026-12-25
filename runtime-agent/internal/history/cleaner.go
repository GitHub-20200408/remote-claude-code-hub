package history

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

type Cleaner struct {
	configDir string
}

func NewCleaner(configDir string) *Cleaner {
	return &Cleaner{configDir: configDir}
}

func (c *Cleaner) Delete(claudeSessionID, workingDirectory string) error {
	if !canonicalUUIDv4(claudeSessionID) {
		return fmt.Errorf("invalid canonical Claude session UUID %q", claudeSessionID)
	}
	if c.configDir == "" {
		return fmt.Errorf("Claude config directory is empty")
	}
	if workingDirectory == "" {
		return fmt.Errorf("working directory is empty")
	}
	if err := c.deleteProjectFiles(claudeSessionID, workingDirectory); err != nil {
		return err
	}
	return c.cleanSharedHistory(claudeSessionID, workingDirectory)
}

func (c *Cleaner) HasConversation(claudeSessionID, workingDirectory string) (bool, error) {
	if !canonicalUUIDv4(claudeSessionID) {
		return false, fmt.Errorf("invalid canonical Claude session UUID %q", claudeSessionID)
	}
	if c.configDir == "" || workingDirectory == "" {
		return false, fmt.Errorf("Claude config and working directories are required")
	}
	projectsDir := filepath.Join(c.configDir, "projects")
	info, err := os.Lstat(projectsDir)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("stat Claude projects directory: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return false, fmt.Errorf("Claude projects path is not a real directory: %s", projectsDir)
	}
	entries, err := os.ReadDir(projectsDir)
	if err != nil {
		return false, fmt.Errorf("read Claude projects directory: %w", err)
	}
	for _, entry := range entries {
		projectDir := filepath.Join(projectsDir, entry.Name())
		projectInfo, err := os.Lstat(projectDir)
		if err != nil {
			return false, fmt.Errorf("stat Claude project directory: %w", err)
		}
		if projectInfo.Mode()&os.ModeSymlink != 0 {
			return false, fmt.Errorf("refusing symbolic-link Claude project directory: %s", projectDir)
		}
		if !projectInfo.IsDir() {
			continue
		}
		path := filepath.Join(projectDir, claudeSessionID+".jsonl")
		candidate, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("stat Claude project history: %w", err)
		}
		if candidate.Mode()&os.ModeSymlink != 0 || !candidate.Mode().IsRegular() {
			return false, fmt.Errorf("refusing non-regular Claude project history: %s", path)
		}
		hasConversation, err := validateProjectFile(path, candidate, claudeSessionID, workingDirectory)
		if err != nil {
			return false, err
		}
		if hasConversation {
			return true, nil
		}
	}
	return false, nil
}

type projectFile struct {
	path string
	info os.FileInfo
}

type projectMetadata struct {
	SessionID string `json:"sessionId"`
	Cwd       string `json:"cwd"`
	Type      string `json:"type"`
}

func (c *Cleaner) deleteProjectFiles(claudeSessionID, workingDirectory string) error {
	projectsDir := filepath.Join(c.configDir, "projects")
	info, err := os.Lstat(projectsDir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("stat Claude projects directory: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("Claude projects path is not a real directory: %s", projectsDir)
	}
	entries, err := os.ReadDir(projectsDir)
	if err != nil {
		return fmt.Errorf("read Claude projects directory: %w", err)
	}

	files := make([]projectFile, 0)
	for _, entry := range entries {
		projectDir := filepath.Join(projectsDir, entry.Name())
		projectInfo, err := os.Lstat(projectDir)
		if err != nil {
			return fmt.Errorf("stat Claude project directory: %w", err)
		}
		if projectInfo.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symbolic-link Claude project directory: %s", projectDir)
		}
		if !projectInfo.IsDir() {
			continue
		}

		path := filepath.Join(projectDir, claudeSessionID+".jsonl")
		candidate, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("stat Claude project history: %w", err)
		}
		if candidate.Mode()&os.ModeSymlink != 0 || !candidate.Mode().IsRegular() {
			return fmt.Errorf("refusing non-regular Claude project history: %s", path)
		}
		if _, err := validateProjectFile(path, candidate, claudeSessionID, workingDirectory); err != nil {
			return err
		}
		files = append(files, projectFile{path: path, info: candidate})
	}

	for _, file := range files {
		current, err := os.Lstat(file.path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("restat Claude project history: %w", err)
		}
		if !sameFileState(file.info, current) || !current.Mode().IsRegular() {
			return fmt.Errorf("Claude project history changed during cleanup: %s", file.path)
		}
		if err := os.Remove(file.path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("delete Claude project history: %w", err)
		}
	}
	return nil
}

func validateProjectFile(path string, expected os.FileInfo, claudeSessionID, workingDirectory string) (bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return false, fmt.Errorf("open Claude project history: %w", err)
	}
	opened, err := file.Stat()
	if err != nil {
		file.Close()
		return false, fmt.Errorf("stat open Claude project history: %w", err)
	}
	if !sameFileState(expected, opened) || !opened.Mode().IsRegular() {
		file.Close()
		return false, fmt.Errorf("Claude project history changed before it could be validated: %s", path)
	}
	data, err := io.ReadAll(file)
	if err != nil {
		file.Close()
		return false, fmt.Errorf("read Claude project history: %w", err)
	}
	after, err := file.Stat()
	if err != nil {
		file.Close()
		return false, fmt.Errorf("restat open Claude project history: %w", err)
	}
	if err := file.Close(); err != nil {
		return false, fmt.Errorf("close Claude project history: %w", err)
	}
	if !sameFileState(expected, after) {
		return false, fmt.Errorf("Claude project history changed during validation: %s", path)
	}

	lines := bytes.Split(data, []byte{'\n'})
	records := 0
	hasConversation := false
	for index, line := range lines {
		line = bytes.TrimSpace(line)
		if len(line) == 0 && index == len(lines)-1 {
			continue
		}
		var metadata projectMetadata
		if len(line) == 0 || json.Unmarshal(line, &metadata) != nil {
			return false, fmt.Errorf("invalid Claude project history metadata: %s", path)
		}
		if metadata.SessionID == "" {
			if metadata.Type != "file-history-delta" && metadata.Type != "file-history-snapshot" {
				return false, fmt.Errorf("Claude project history metadata is missing session ownership: %s", path)
			}
		} else if metadata.SessionID != claudeSessionID {
			return false, fmt.Errorf("Claude project history metadata does not match session and working directory: %s", path)
		} else {
			records++
			hasConversation = hasConversation || metadata.Type == "user" || metadata.Type == "assistant"
		}
		if metadata.Cwd != "" && metadata.Cwd != workingDirectory {
			return false, fmt.Errorf("Claude project history metadata does not match session and working directory: %s", path)
		}
	}
	if records == 0 {
		return false, fmt.Errorf("Claude project history has no ownership metadata: %s", path)
	}
	return hasConversation, nil
}

type sharedMetadata struct {
	SessionID string `json:"sessionId"`
	Cwd       string `json:"cwd"`
	Project   string `json:"project"`
}

func (c *Cleaner) cleanSharedHistory(claudeSessionID, workingDirectory string) error {
	path := filepath.Join(c.configDir, "history.jsonl")
	expected, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("stat shared Claude history: %w", err)
	}
	if expected.Mode()&os.ModeSymlink != 0 || !expected.Mode().IsRegular() {
		return fmt.Errorf("refusing non-regular shared Claude history: %s", path)
	}

	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open shared Claude history: %w", err)
	}
	opened, err := file.Stat()
	if err != nil {
		file.Close()
		return fmt.Errorf("stat open shared Claude history: %w", err)
	}
	if !sameFileState(expected, opened) || !opened.Mode().IsRegular() {
		file.Close()
		return fmt.Errorf("shared Claude history changed before it could be read: %s", path)
	}
	data, err := io.ReadAll(file)
	if err != nil {
		file.Close()
		return fmt.Errorf("read shared Claude history: %w", err)
	}
	after, err := file.Stat()
	if err != nil {
		file.Close()
		return fmt.Errorf("restat open shared Claude history: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close shared Claude history: %w", err)
	}
	if !sameFileState(expected, after) {
		return fmt.Errorf("shared Claude history changed during cleanup: %s", path)
	}

	filtered, removed := filterSharedHistory(data, claudeSessionID, workingDirectory)
	if !removed {
		return nil
	}
	return c.replaceSharedHistory(path, expected, filtered)
}

func filterSharedHistory(data []byte, claudeSessionID, workingDirectory string) ([]byte, bool) {
	var filtered bytes.Buffer
	removed := false
	for _, line := range bytes.SplitAfter(data, []byte{'\n'}) {
		if len(line) == 0 {
			continue
		}
		var metadata sharedMetadata
		if json.Unmarshal(bytes.TrimSpace(line), &metadata) == nil {
			matchesDirectory := metadata.Project == workingDirectory || (metadata.Project == "" && metadata.Cwd == workingDirectory)
			if metadata.SessionID == claudeSessionID && matchesDirectory {
				removed = true
				continue
			}
		}
		filtered.Write(line)
	}
	return filtered.Bytes(), removed
}

func (c *Cleaner) replaceSharedHistory(path string, expected os.FileInfo, data []byte) error {
	temporary, err := os.CreateTemp(c.configDir, ".history.jsonl.*")
	if err != nil {
		return fmt.Errorf("create temporary shared Claude history: %w", err)
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	defer temporary.Close()
	if err := temporary.Chmod(expected.Mode().Perm()); err != nil {
		return fmt.Errorf("set temporary shared Claude history permissions: %w", err)
	}
	if _, err := temporary.Write(data); err != nil {
		return fmt.Errorf("write temporary shared Claude history: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		return fmt.Errorf("sync temporary shared Claude history: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close temporary shared Claude history: %w", err)
	}
	current, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("restat shared Claude history before replacement: %w", err)
	}
	if !sameFileState(expected, current) || !current.Mode().IsRegular() {
		return fmt.Errorf("shared Claude history changed during cleanup: %s", path)
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return fmt.Errorf("atomically replace shared Claude history: %w", err)
	}
	return nil
}

func sameFileState(first, second os.FileInfo) bool {
	return os.SameFile(first, second) && first.Size() == second.Size() && first.ModTime().Equal(second.ModTime())
}

func canonicalUUIDv4(value string) bool {
	if len(value) != 36 || value[14] != '4' {
		return false
	}
	for index := 0; index < len(value); index++ {
		if index == 8 || index == 13 || index == 18 || index == 23 {
			if value[index] != '-' {
				return false
			}
			continue
		}
		character := value[index]
		if (character < '0' || character > '9') && (character < 'a' || character > 'f') {
			return false
		}
	}
	return value[19] == '8' || value[19] == '9' || value[19] == 'a' || value[19] == 'b'
}
