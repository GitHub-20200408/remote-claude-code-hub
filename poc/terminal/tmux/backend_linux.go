//go:build linux

package tmux

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/creack/pty"
	terminal "github.com/remote-claude-code-hub/poc/terminal"
)

var validSessionID = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

type Backend struct {
	socket string
}

type Session struct {
	id      string
	backend *Backend
	cmd     *exec.Cmd
	tty     *os.File
	done    chan struct{}

	waitMu  sync.RWMutex
	waitErr error
}

func NewBackend(socket string) *Backend {
	if socket == "" {
		socket = "remote-claude-code-hub-poc"
	}
	return &Backend{socket: socket}
}

func (b *Backend) Start(config terminal.Config) (terminal.Session, error) {
	if config.ID == "" || len(config.Command) == 0 || config.Dir == "" {
		return nil, errors.New("session id, directory, and command are required")
	}
	name, err := sessionName(config.ID)
	if err != nil {
		return nil, err
	}
	if b.hasSession(name) {
		return nil, fmt.Errorf("session %q already exists", config.ID)
	}
	_, err = b.run(
		"new-session", "-d", "-s", name, "-c", config.Dir,
		"-x", strconv.Itoa(int(config.Size.Cols)), "-y", strconv.Itoa(int(config.Size.Rows)),
		shellCommand(config.Command),
	)
	if err != nil {
		return nil, err
	}
	if _, err := b.run("set-option", "-t", name, "status", "off"); err != nil {
		_ = b.Kill(config.ID)
		return nil, err
	}
	session, err := b.Attach(config.ID, config.Size)
	if err != nil {
		_ = b.Kill(config.ID)
		return nil, err
	}
	return session, nil
}

func (b *Backend) Attach(id string, size terminal.Size) (terminal.Session, error) {
	name, err := sessionName(id)
	if err != nil {
		return nil, err
	}
	if !b.hasSession(name) {
		return nil, terminal.ErrNotFound
	}
	cmd := b.command("attach-session", "-t", name)
	cmd.Env = os.Environ()
	hasTerminalType := false
	for index, value := range cmd.Env {
		if strings.HasPrefix(value, "TERM=") {
			cmd.Env[index] = "TERM=xterm-256color"
			hasTerminalType = true
		}
	}
	if !hasTerminalType {
		cmd.Env = append(cmd.Env, "TERM=xterm-256color")
	}
	tty, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: size.Cols, Rows: size.Rows})
	if err != nil {
		return nil, fmt.Errorf("attach tmux session: %w", err)
	}
	session := &Session{id: id, backend: b, cmd: cmd, tty: tty, done: make(chan struct{})}
	go session.wait()
	return session, nil
}

func (b *Backend) History(id string) ([]byte, error) {
	name, err := sessionName(id)
	if err != nil {
		return nil, err
	}
	if !b.hasSession(name) {
		return nil, terminal.ErrNotFound
	}
	return b.run("capture-pane", "-p", "-e", "-J", "-t", name, "-S", "-")
}

func (b *Backend) Kill(id string) error {
	name, err := sessionName(id)
	if err != nil {
		return err
	}
	if !b.hasSession(name) {
		return nil
	}
	_, err = b.run("kill-session", "-t", name)
	return err
}

func (b *Backend) ResourceUsage() (terminal.ResourceUsage, error) {
	output, err := b.run("list-panes", "-a", "-F", "#{pane_pid} #{pid}")
	if err != nil {
		return terminal.ResourceUsage{}, err
	}
	var pids []int
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		for _, field := range fields {
			pid, err := strconv.Atoi(field)
			if err != nil {
				return terminal.ResourceUsage{}, fmt.Errorf("parse tmux process id: %w", err)
			}
			pids = append(pids, pid)
		}
	}
	return terminal.ReadResourceUsage(pids)
}

func (s *Session) Read(buffer []byte) (int, error) {
	return s.tty.Read(buffer)
}

func (s *Session) Write(data []byte) (int, error) {
	return s.tty.Write(data)
}

func (s *Session) Close() error {
	_, detachErr := s.backend.run("detach-client", "-s", "rcch-"+s.id)
	closeErr := s.tty.Close()
	if errors.Is(closeErr, os.ErrClosed) {
		closeErr = nil
	}
	return errors.Join(detachErr, closeErr)
}

func (s *Session) Resize(size terminal.Size) error {
	if err := pty.Setsize(s.tty, &pty.Winsize{Cols: size.Cols, Rows: size.Rows}); err != nil {
		return err
	}
	_, err := s.backend.run(
		"resize-window", "-t", "rcch-"+s.id,
		"-x", strconv.Itoa(int(size.Cols)), "-y", strconv.Itoa(int(size.Rows)),
	)
	return err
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
}

func (b *Backend) hasSession(name string) bool {
	return b.command("has-session", "-t", name).Run() == nil
}

func (b *Backend) run(args ...string) ([]byte, error) {
	output, err := b.command(args...).CombinedOutput()
	if err != nil {
		return output, fmt.Errorf("tmux %s: %w: %s", args[0], err, strings.TrimSpace(string(output)))
	}
	return output, nil
}

func (b *Backend) command(args ...string) *exec.Cmd {
	arguments := append([]string{"-L", b.socket}, args...)
	return exec.Command("tmux", arguments...)
}

func sessionName(id string) (string, error) {
	if !validSessionID.MatchString(id) {
		return "", errors.New("tmux session id must contain only letters, digits, underscores, and hyphens")
	}
	return "rcch-" + id, nil
}

func shellCommand(command []string) string {
	quoted := make([]string, 0, len(command))
	for _, argument := range command {
		quoted = append(quoted, "'"+strings.ReplaceAll(argument, "'", "'\"'\"'")+"'")
	}
	return strings.Join(quoted, " ")
}
