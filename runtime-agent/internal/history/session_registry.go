package history

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const maxSessionRegistryBytes = 64 * 1024

var ErrSessionRegistryUnavailable = errors.New("Claude active session registry is unavailable")
var ErrSessionRegistryMismatch = errors.New("Claude active session registry identity mismatch")

type SessionRegistry struct {
	configDir string
}

func NewSessionRegistry(configDir string) *SessionRegistry {
	return &SessionRegistry{configDir: configDir}
}

func (r *SessionRegistry) ActiveSession(processID int, workingDirectory string) (string, error) {
	if r == nil || r.configDir == "" || processID <= 0 || workingDirectory == "" {
		return "", fmt.Errorf("%w: invalid session identity", ErrSessionRegistryUnavailable)
	}
	processStart, err := currentProcessStart(processID)
	if err != nil {
		return "", err
	}
	path := filepath.Join(r.configDir, "sessions", strconv.Itoa(processID)+".json")
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrSessionRegistryUnavailable, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() > maxSessionRegistryBytes {
		return "", fmt.Errorf("%w: invalid registry file", ErrSessionRegistryMismatch)
	}
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrSessionRegistryUnavailable, err)
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !sameFileState(info, opened) || !opened.Mode().IsRegular() {
		return "", fmt.Errorf("%w: registry file changed before reading", ErrSessionRegistryMismatch)
	}
	data, err := io.ReadAll(io.LimitReader(file, maxSessionRegistryBytes+1))
	if err != nil || len(data) > maxSessionRegistryBytes {
		return "", fmt.Errorf("%w: registry cannot be read safely", ErrSessionRegistryUnavailable)
	}
	after, err := file.Stat()
	if err != nil || !sameFileState(info, after) {
		return "", fmt.Errorf("%w: registry file changed while reading", ErrSessionRegistryUnavailable)
	}
	var record struct {
		PID        int    `json:"pid"`
		SessionID  string `json:"sessionId"`
		Cwd        string `json:"cwd"`
		ProcStart  string `json:"procStart"`
	}
	if err := json.Unmarshal(data, &record); err != nil {
		return "", fmt.Errorf("%w: incomplete registry JSON", ErrSessionRegistryUnavailable)
	}
	if record.PID != processID || record.Cwd != workingDirectory || record.ProcStart != processStart {
		return "", fmt.Errorf("%w: pid, cwd, or process start does not match", ErrSessionRegistryMismatch)
	}
	if !canonicalUUIDv4(record.SessionID) {
		return "", fmt.Errorf("%w: invalid active session UUID", ErrSessionRegistryMismatch)
	}
	return record.SessionID, nil
}

func currentProcessStart(processID int) (string, error) {
	if runtime.GOOS != "linux" {
		return "", fmt.Errorf("%w: process identity is supported only on Linux", ErrSessionRegistryUnavailable)
	}
	data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(processID), "stat"))
	if err != nil {
		return "", fmt.Errorf("%w: process is not running", ErrSessionRegistryUnavailable)
	}
	closing := strings.LastIndexByte(string(data), ')')
	if closing < 0 || closing+2 > len(data) {
		return "", fmt.Errorf("%w: invalid process stat", ErrSessionRegistryMismatch)
	}
	fields := strings.Fields(string(data)[closing+2:])
	if len(fields) <= 19 || fields[19] == "" {
		return "", fmt.Errorf("%w: process start is missing", ErrSessionRegistryMismatch)
	}
	if _, err := strconv.ParseUint(fields[19], 10, 64); err != nil {
		return "", fmt.Errorf("%w: invalid process start", ErrSessionRegistryMismatch)
	}
	return fields[19], nil
}
