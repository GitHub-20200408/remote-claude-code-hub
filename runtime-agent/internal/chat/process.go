package chat

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"
)

var ErrUnsupported = errors.New("chat subprocess is unsupported on this platform")

type commandProcess struct {
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	stdout   io.ReadCloser
	stderr   io.ReadCloser
	done     chan struct{}
	exitCode int
	stopOnce sync.Once
}

func startCommandProcess(command string, args []string, environment []string, workingDirectory string) (*commandProcess, error) {
	cmd := exec.Command(command, args...)
	cmd.Dir = workingDirectory
	cmd.Env = append(os.Environ(), environment...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := configureCommand(cmd); err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start chat process: %w", err)
	}
	started := &commandProcess{cmd: cmd, stdin: stdin, stdout: stdout, stderr: stderr, done: make(chan struct{})}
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
		started.exitCode = exitCode
		close(started.done)
	}()
	return started, nil
}

func (p *commandProcess) stop() {
	p.stopOnce.Do(func() {
		_ = p.stdin.Close()
		if waitDone(p.done, 500*time.Millisecond) {
			return
		}
		_ = terminateCommand(p.cmd)
		if waitDone(p.done, 2*time.Second) {
			return
		}
		_ = killCommand(p.cmd)
		<-p.done
	})
}

func waitDone(done <-chan struct{}, timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}
