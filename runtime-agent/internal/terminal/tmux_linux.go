//go:build linux

package terminal

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"

	"github.com/creack/pty"
)

type tmuxConnector struct {
	socket string
}

type tmuxSession struct {
	connector *tmuxConnector
	name      string
	cmd       *exec.Cmd
	tty       *os.File
	closeOnce sync.Once
	closeErr  error
}

func newTmuxConnector(socket string) connector {
	if socket == "" {
		socket = "remote-claude-code-hub-agent"
	}
	return &tmuxConnector{socket: socket}
}

func (c *tmuxConnector) attach(sessionID string, size Size) (terminalSession, error) {
	name, err := tmuxSessionName(sessionID)
	if err != nil {
		return nil, err
	}
	if c.command("has-session", "-t", name).Run() != nil {
		return nil, ErrNotFound
	}
	cmd := c.command("attach-session", "-t", name)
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
		return nil, fmt.Errorf("attach tmux terminal: %w", err)
	}
	session := &tmuxSession{connector: c, name: name, cmd: cmd, tty: tty}
	go func() {
		_ = cmd.Wait()
		_ = tty.Close()
	}()
	return session, nil
}

func (s *tmuxSession) Read(buffer []byte) (int, error) {
	return s.tty.Read(buffer)
}

func (s *tmuxSession) Write(data []byte) (int, error) {
	return s.tty.Write(data)
}

func (s *tmuxSession) Resize(size Size) error {
	if err := pty.Setsize(s.tty, &pty.Winsize{Cols: size.Cols, Rows: size.Rows}); err != nil {
		return err
	}
	output, err := s.connector.command(
		"resize-window", "-t", s.name, "-x", strconv.Itoa(int(size.Cols)), "-y", strconv.Itoa(int(size.Rows)),
	).CombinedOutput()
	if err != nil {
		return fmt.Errorf("resize tmux window: %w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

func (s *tmuxSession) Close() error {
	s.closeOnce.Do(func() {
		output, detachErr := s.connector.command("detach-client", "-s", s.name).CombinedOutput()
		if detachErr != nil {
			detachErr = fmt.Errorf("detach tmux client: %w: %s", detachErr, strings.TrimSpace(string(output)))
		}
		closeErr := s.tty.Close()
		if errors.Is(closeErr, os.ErrClosed) {
			closeErr = nil
		}
		s.closeErr = errors.Join(detachErr, closeErr)
	})
	return s.closeErr
}

func (c *tmuxConnector) command(args ...string) *exec.Cmd {
	return exec.Command("tmux", append([]string{"-L", c.socket}, args...)...)
}

func tmuxSessionName(sessionID string) (string, error) {
	if sessionID == "" {
		return "", errors.New("session id is required")
	}
	for _, character := range sessionID {
		if (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9') || character == '_' || character == '-' {
			continue
		}
		return "", errors.New("session id contains unsupported characters")
	}
	return "rcch-" + sessionID, nil
}
