//go:build linux

package directpty

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"

	"github.com/creack/pty"
	terminal "github.com/remote-claude-code-hub/poc/terminal"
)

type Backend struct {
	mu       sync.Mutex
	sessions map[string]*Session
}

type Session struct {
	id      string
	cmd     *exec.Cmd
	tty     *os.File
	backend *Backend
	done    chan struct{}

	waitMu  sync.RWMutex
	waitErr error
}

func NewBackend() *Backend {
	return &Backend{sessions: make(map[string]*Session)}
}

func (b *Backend) Start(config terminal.Config) (terminal.Session, error) {
	if config.ID == "" || len(config.Command) == 0 {
		return nil, errors.New("session id and command are required")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.sessions[config.ID]; ok {
		return nil, fmt.Errorf("session %q already exists", config.ID)
	}
	cmd := exec.Command(config.Command[0], config.Command[1:]...)
	cmd.Dir = config.Dir
	tty, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: config.Size.Cols, Rows: config.Size.Rows})
	if err != nil {
		return nil, fmt.Errorf("start direct PTY: %w", err)
	}
	session := &Session{id: config.ID, cmd: cmd, tty: tty, backend: b, done: make(chan struct{})}
	b.sessions[config.ID] = session
	go session.wait()
	return session, nil
}

func (b *Backend) Attach(id string, size terminal.Size) (terminal.Session, error) {
	b.mu.Lock()
	session, ok := b.sessions[id]
	b.mu.Unlock()
	if !ok {
		return nil, terminal.ErrNotFound
	}
	if err := session.Resize(size); err != nil {
		return nil, err
	}
	return session, nil
}

func (b *Backend) History(string) ([]byte, error) {
	return nil, terminal.ErrUnsupported
}

func (b *Backend) Kill(id string) error {
	b.mu.Lock()
	session, ok := b.sessions[id]
	b.mu.Unlock()
	if !ok {
		return terminal.ErrNotFound
	}
	killErr := session.cmd.Process.Kill()
	if errors.Is(killErr, os.ErrProcessDone) {
		killErr = nil
	}
	return errors.Join(killErr, session.tty.Close())
}

func (b *Backend) ResourceUsage() (terminal.ResourceUsage, error) {
	b.mu.Lock()
	pids := make([]int, 0, len(b.sessions))
	for _, session := range b.sessions {
		pids = append(pids, session.cmd.Process.Pid)
	}
	b.mu.Unlock()
	return terminal.ReadResourceUsage(pids)
}

func (s *Session) Read(buffer []byte) (int, error) {
	return s.tty.Read(buffer)
}

func (s *Session) Write(data []byte) (int, error) {
	return s.tty.Write(data)
}

func (s *Session) Close() error {
	return nil
}

func (s *Session) Resize(size terminal.Size) error {
	return pty.Setsize(s.tty, &pty.Winsize{Cols: size.Cols, Rows: size.Rows})
}

func (s *Session) Wait() error {
	<-s.done
	s.waitMu.RLock()
	defer s.waitMu.RUnlock()
	return s.waitErr
}

func (s *Session) wait() {
	err := s.cmd.Wait()
	s.waitMu.Lock()
	s.waitErr = err
	s.waitMu.Unlock()
	close(s.done)
	_ = s.tty.Close()
	s.backend.mu.Lock()
	if s.backend.sessions[s.id] == s {
		delete(s.backend.sessions, s.id)
	}
	s.backend.mu.Unlock()
}
