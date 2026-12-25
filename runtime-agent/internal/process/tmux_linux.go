//go:build linux

package process

import (
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

const tmuxPollInterval = 50 * time.Millisecond

type TmuxManager struct {
	command     string
	args        []string
	environment []string
	socket      string

	mu        sync.Mutex
	processes map[string]*Process
}

func NewTmuxManager(command string, args, environment []string, socket string) *TmuxManager {
	return &TmuxManager{
		command: command, args: args, environment: environment, socket: socket,
		processes: make(map[string]*Process),
	}
}

func (m *TmuxManager) Start(sessionID, workingDirectory string, extraArgs []string) (*Process, error) {
	name, err := tmuxSessionName(sessionID)
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.processes[sessionID]; ok {
		if !existing.isDone() {
			return existing, nil
		}
		delete(m.processes, sessionID)
	}

	output, err := m.run(
		"new-session", "-d", "-s", name, "-c", workingDirectory, m.shellCommand(extraArgs),
		";", "set-option", "-t", name, "status", "off",
		";", "set-option", "-t", name, "remain-on-exit", "on",
		";", "display-message", "-p", "-t", name, "#{pane_pid}",
	)
	if err != nil {
		return nil, fmt.Errorf("start tmux session: %w", err)
	}
	pid, err := parsePanePID(output)
	if err != nil {
		return nil, fmt.Errorf("start tmux session: %w", err)
	}

	started := &Process{PID: pid, done: make(chan struct{})}
	m.processes[sessionID] = started
	go m.monitor(sessionID, name, started)
	return started, nil
}

func (m *TmuxManager) Stop(sessionID string) (*Process, error) {
	name, err := tmuxSessionName(sessionID)
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	started, ok := m.processes[sessionID]
	m.mu.Unlock()
	if !ok {
		started, err = m.Attach(sessionID)
		if err != nil {
			return nil, err
		}
	}

	if _, err := m.run("kill-session", "-t", name); err != nil {
		select {
		case <-started.Done():
			return started, nil
		default:
			return started, fmt.Errorf("stop tmux session: %w", err)
		}
	}
	return started, nil
}

func (m *TmuxManager) Get(sessionID string) (*Process, bool) {
	if _, err := tmuxSessionName(sessionID); err != nil {
		return nil, false
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	started, ok := m.processes[sessionID]
	if ok && started.isDone() {
		delete(m.processes, sessionID)
		return nil, false
	}
	return started, ok
}

func (m *TmuxManager) Attach(sessionID string) (*Process, error) {
	name, err := tmuxSessionName(sessionID)
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.processes[sessionID]; ok {
		if !existing.isDone() {
			return existing, nil
		}
		delete(m.processes, sessionID)
	}

	output, err := m.run("display-message", "-p", "-t", name, "#{pane_pid}")
	if err != nil || strings.TrimSpace(output) == "" {
		return nil, ErrNotFound
	}
	pid, err := parsePanePID(output)
	if err != nil {
		return nil, fmt.Errorf("attach tmux session: %w", err)
	}

	attached := &Process{PID: pid, done: make(chan struct{})}
	m.processes[sessionID] = attached
	go m.monitor(sessionID, name, attached)
	return attached, nil
}

func (m *TmuxManager) monitor(sessionID, name string, started *Process) {
	ticker := time.NewTicker(tmuxPollInterval)
	defer ticker.Stop()
	defer func() { _, _ = m.run("kill-session", "-t", name) }()

	for {
		dead, exitCode, err := m.paneState(name)
		if err != nil {
			m.finish(sessionID, started, -1)
			return
		}
		if dead {
			m.finish(sessionID, started, exitCode)
			return
		}
		<-ticker.C
	}
}

func (m *TmuxManager) finish(sessionID string, started *Process, exitCode int) {
	started.mu.Lock()
	started.exitCode = exitCode
	started.mu.Unlock()

	m.mu.Lock()
	if m.processes[sessionID] == started {
		delete(m.processes, sessionID)
	}
	started.mu.Lock()
	close(started.done)
	started.mu.Unlock()
	m.mu.Unlock()
}

func (m *TmuxManager) paneState(name string) (bool, int, error) {
	output, err := m.run("display-message", "-p", "-t", name, "#{pane_dead} #{pane_dead_status}")
	if err != nil {
		return false, 0, err
	}
	fields := strings.Fields(output)
	if len(fields) == 0 {
		return false, 0, errors.New("empty tmux pane state")
	}
	dead, err := strconv.Atoi(fields[0])
	if err != nil {
		return false, 0, fmt.Errorf("parse tmux pane_dead: %w", err)
	}
	if dead == 0 {
		return false, 0, nil
	}
	if len(fields) < 2 {
		return false, 0, errors.New("missing tmux pane_dead_status")
	}
	exitCode, err := strconv.Atoi(fields[1])
	if err != nil {
		return false, 0, fmt.Errorf("parse tmux pane_dead_status: %w", err)
	}
	return true, exitCode, nil
}

func (m *TmuxManager) run(arguments ...string) (string, error) {
	args := append([]string{"-L", m.socket}, arguments...)
	output, err := exec.Command("tmux", args...).CombinedOutput()
	if err != nil {
		detail := strings.TrimSpace(string(output))
		if detail == "" {
			return "", fmt.Errorf("tmux command: %w", err)
		}
		return "", fmt.Errorf("tmux command: %w: %s", err, detail)
	}
	return strings.TrimSpace(string(output)), nil
}

func (m *TmuxManager) shellCommand(extraArgs []string) string {
	var command strings.Builder
	for _, variable := range m.environment {
		command.WriteString("export ")
		command.WriteString(shellQuote(variable))
		command.WriteString("; ")
	}
	command.WriteString("exec ")
	command.WriteString(shellQuote(m.command))
	for _, arguments := range [][]string{m.args, extraArgs} {
		for _, argument := range arguments {
			command.WriteByte(' ')
			command.WriteString(shellQuote(argument))
		}
	}
	return command.String()
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func tmuxSessionName(sessionID string) (string, error) {
	if sessionID == "" {
		return "", errors.New("session ID must not be empty")
	}
	for i := 0; i < len(sessionID); i++ {
		character := sessionID[i]
		if (character >= 'a' && character <= 'z') ||
			(character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9') ||
			character == '_' || character == '-' {
			continue
		}
		return "", fmt.Errorf("invalid session ID %q: only ASCII letters, digits, underscores, and hyphens are allowed", sessionID)
	}
	return "rcch-" + sessionID, nil
}

func parsePanePID(output string) (int, error) {
	pid, err := strconv.Atoi(strings.TrimSpace(output))
	if err != nil {
		return 0, fmt.Errorf("parse tmux pane_pid: %w", err)
	}
	if pid <= 0 {
		return 0, fmt.Errorf("invalid tmux pane_pid %d", pid)
	}
	return pid, nil
}
