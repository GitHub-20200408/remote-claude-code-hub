package process

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"time"
)

var ErrNotFound = errors.New("process not found")
var ErrUnsupported = errors.New("process manager unsupported on this platform")

type Process struct {
	PID    int
	native *os.Process
	done   chan struct{}

	mu       sync.RWMutex
	exitCode int
}

func (p *Process) Done() <-chan struct{} {
	return p.done
}

func (p *Process) isDone() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

func (p *Process) ExitCode() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.exitCode
}

type Manager struct {
	command     string
	args        []string
	environment []string
	stopGrace   time.Duration

	mu        sync.Mutex
	processes map[string]*Process
}

func NewManager(command string, args, environment []string) *Manager {
	return &Manager{
		command: command, args: args, environment: environment, stopGrace: 5 * time.Second,
		processes: make(map[string]*Process),
	}
}

func (m *Manager) Start(sessionID, workingDirectory string, extraArgs []string) (*Process, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.processes[sessionID]; ok {
		if !existing.isDone() {
			return existing, nil
		}
		delete(m.processes, sessionID)
	}

	args := make([]string, 0, len(m.args)+len(extraArgs))
	args = append(args, m.args...)
	args = append(args, extraArgs...)
	cmd := exec.Command(m.command, args...)
	cmd.Dir = workingDirectory
	cmd.Env = append(os.Environ(), m.environment...)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start process: %w", err)
	}
	started := &Process{PID: cmd.Process.Pid, native: cmd.Process, done: make(chan struct{})}
	m.processes[sessionID] = started
	go func() {
		err := cmd.Wait()
		exitCode := 0
		if err != nil {
			exitCode = -1
			var exitError *exec.ExitError
			if errors.As(err, &exitError) {
				exitCode = exitError.ExitCode()
			}
		}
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
	}()
	return started, nil
}

func (m *Manager) Stop(sessionID string) (*Process, error) {
	m.mu.Lock()
	started, ok := m.processes[sessionID]
	m.mu.Unlock()
	if !ok {
		return nil, ErrNotFound
	}
	if err := startedSignal(started); err != nil {
		_ = startedKill(started)
	}
	time.AfterFunc(m.stopGrace, func() { _ = startedKill(started) })
	return started, nil
}

func (m *Manager) Get(sessionID string) (*Process, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	started, ok := m.processes[sessionID]
	if ok && started.isDone() {
		delete(m.processes, sessionID)
		return nil, false
	}
	return started, ok
}

func (m *Manager) Attach(sessionID string) (*Process, error) {
	return nil, ErrNotFound
}
