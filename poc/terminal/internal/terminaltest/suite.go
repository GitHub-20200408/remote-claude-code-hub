package terminaltest

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	terminal "github.com/remote-claude-code-hub/poc/terminal"
)

type Factory func() terminal.Backend

type Capabilities struct {
	ReattachAfterAgentRestart bool
	History                   bool
	ExactExitCode             bool
	RedrawOnAttach            bool
}

var errWaitTimeout = errors.New("timed out waiting for terminal session")

func Run(t *testing.T, factory Factory, capabilities Capabilities) {
	t.Helper()

	t.Run("input output and exit", func(t *testing.T) {
		backend := factory()
		session, _ := start(t, backend, "io")
		writeCommand(t, session, "emit:hello")
		readUntil(t, session, "EVENT:hello")
		writeCommand(t, session, "exit:0")
		if err := waitSession(session); err != nil {
			t.Fatalf("wait for exit: %v", err)
		}
	})

	t.Run("client disconnect", func(t *testing.T) {
		backend := factory()
		session, config := start(t, backend, "disconnect")
		if err := session.Close(); err != nil {
			t.Fatalf("detach client: %v", err)
		}
		time.Sleep(100 * time.Millisecond)
		attached, err := backend.Attach(config.ID, config.Size)
		if err != nil {
			t.Fatalf("reattach client: %v", err)
		}
		if capabilities.RedrawOnAttach {
			readUntil(t, attached, "READY:poc")
		}
		writeCommand(t, attached, "emit:after-disconnect")
		readUntil(t, attached, "EVENT:after-disconnect")
	})

	t.Run("agent restart", func(t *testing.T) {
		const sessionID = "restart"
		runAgentProcess(t, sessionID)
		restartedBackend := factory()
		t.Cleanup(func() { _ = restartedBackend.Kill(sessionID) })
		attached, err := restartedBackend.Attach(sessionID, terminal.Size{Cols: 80, Rows: 24})
		if !capabilities.ReattachAfterAgentRestart {
			if !errors.Is(err, terminal.ErrNotFound) {
				t.Fatalf("restart attach error = %v, want ErrNotFound", err)
			}
			return
		}
		if err != nil {
			t.Fatalf("attach after agent restart: %v", err)
		}
		if capabilities.RedrawOnAttach {
			readUntil(t, attached, "READY:poc")
		}
		if capabilities.History {
			history, err := restartedBackend.History(sessionID)
			if err != nil || !bytes.Contains(history, []byte("READY:poc")) {
				t.Fatalf("recover history after agent restart: history=%q, err=%v", history, err)
			}
		}
		writeCommand(t, attached, "emit:after-restart")
		readUntil(t, attached, "EVENT:after-restart")
	})

	t.Run("resize", func(t *testing.T) {
		backend := factory()
		session, _ := start(t, backend, "resize")
		writeCommand(t, session, "size")
		readUntil(t, session, "SIZE:24 80")
		if err := session.Resize(terminal.Size{Cols: 100, Rows: 40}); err != nil {
			t.Fatalf("resize terminal: %v", err)
		}
		writeCommand(t, session, "size")
		readUntil(t, session, "SIZE:40 100")
	})

	t.Run("multiple sessions", func(t *testing.T) {
		backend := factory()
		first, _ := start(t, backend, "multiple-a")
		second, _ := start(t, backend, "multiple-b")
		writeCommand(t, first, "emit:first-only")
		writeCommand(t, second, "emit:second-only")
		readUntil(t, first, "EVENT:first-only")
		readUntil(t, second, "EVENT:second-only")
	})

	t.Run("history recovery", func(t *testing.T) {
		backend := factory()
		session, config := start(t, backend, "history")
		writeCommand(t, session, "emit:history-marker")
		readUntil(t, session, "EVENT:history-marker")
		if err := session.Close(); err != nil {
			t.Fatalf("detach before history: %v", err)
		}
		history, err := backend.History(config.ID)
		if !capabilities.History {
			if !errors.Is(err, terminal.ErrUnsupported) {
				t.Fatalf("history error = %v, want ErrUnsupported", err)
			}
			return
		}
		if err != nil {
			t.Fatalf("read history: %v", err)
		}
		if !bytes.Contains(history, []byte("EVENT:history-marker")) {
			t.Fatalf("history does not contain marker: %q", history)
		}
		if !bytes.Contains(history, []byte("\x1b[")) {
			t.Fatalf("history does not preserve ANSI sequences: %q", history)
		}
	})

	t.Run("abnormal exit", func(t *testing.T) {
		backend := factory()
		session, _ := start(t, backend, "exit")
		writeCommand(t, session, "exit:7")
		err := waitSession(session)
		if errors.Is(err, errWaitTimeout) {
			t.Fatal(err)
		}
		if capabilities.ExactExitCode {
			var exitError *exec.ExitError
			if !errors.As(err, &exitError) || exitError.ExitCode() != 7 {
				t.Fatalf("exit error = %v, want status 7", err)
			}
		}
	})

	t.Run("resource overhead", func(t *testing.T) {
		backend := factory()
		startedAt := time.Now()
		sessions := make([]terminal.Session, 0, 3)
		for _, id := range []string{"resource-a", "resource-b", "resource-c"} {
			session, _ := start(t, backend, id)
			sessions = append(sessions, session)
		}
		startup := time.Since(startedAt)
		for round := 0; round < 1000; round++ {
			for index, session := range sessions {
				marker := fmt.Sprintf("resource-%d-%d", index, round)
				writeCommand(t, session, "emit:"+marker)
				readUntil(t, session, "EVENT:"+marker)
			}
		}
		reporter, ok := backend.(terminal.ResourceReporter)
		if !ok {
			t.Skip("backend does not report resource usage")
		}
		usage, err := reporter.ResourceUsage()
		if err != nil {
			t.Fatalf("read resource usage: %v", err)
		}
		if usage.ProcessCount < 3 {
			t.Fatalf("resource process count = %d, want at least 3", usage.ProcessCount)
		}
		t.Logf(
			"three sessions: startup=%s io_rounds=1000 processes=%d rss_kb=%d cpu_ticks=%d",
			startup, usage.ProcessCount, usage.RSSKB, usage.CPUTicks,
		)
	})
}

func ClaudeCodeSmoke(t *testing.T, factory Factory) {
	t.Helper()
	if os.Getenv("RCCH_POC_CLAUDE") != "1" {
		t.Skip("set RCCH_POC_CLAUDE=1 to run the real Claude Code smoke test")
	}
	if _, err := exec.LookPath("claude"); err != nil {
		t.Fatalf("claude executable is required: %v", err)
	}
	backend := factory()
	config := terminal.Config{
		ID: "claude-smoke", Dir: t.TempDir(), Command: []string{"claude"}, Size: terminal.Size{Cols: 80, Rows: 24},
	}
	session, err := backend.Start(config)
	if err != nil {
		t.Fatalf("start Claude Code: %v", err)
	}
	t.Cleanup(func() {
		_ = session.Close()
		_ = backend.Kill(config.ID)
	})
	time.Sleep(500 * time.Millisecond)
}

func HelperCommand() []string {
	return []string{"/usr/bin/env", "GO_WANT_HELPER_PROCESS=1", os.Args[0], "-test.run=TestHelperProcess", "--"}
}

func HelperProcess() {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	fmt.Println("READY:poc")
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		command := scanner.Text()
		switch {
		case command == "size":
			cmd := exec.Command("stty", "size")
			cmd.Stdin = os.Stdin
			output, err := cmd.Output()
			if err != nil {
				fmt.Printf("SIZE-ERROR:%v\n", err)
				continue
			}
			fields := strings.Fields(string(output))
			if len(fields) == 2 {
				fmt.Printf("SIZE:%s %s\n", fields[0], fields[1])
			}
		case strings.HasPrefix(command, "emit:"):
			fmt.Printf("\x1b[32mEVENT:%s\x1b[0m\n", strings.TrimPrefix(command, "emit:"))
		case strings.HasPrefix(command, "exit:"):
			code, err := strconv.Atoi(strings.TrimPrefix(command, "exit:"))
			if err != nil {
				os.Exit(2)
			}
			os.Exit(code)
		default:
			os.Exit(2)
		}
	}
	os.Exit(0)
}

func AgentProcess(t *testing.T, factory Factory) {
	if os.Getenv("GO_WANT_AGENT_PROCESS") != "1" {
		return
	}
	backend := factory()
	config := terminal.Config{
		ID: os.Getenv("POC_AGENT_SESSION_ID"), Dir: "/", Command: HelperCommand(), Size: terminal.Size{Cols: 80, Rows: 24},
	}
	session, err := backend.Start(config)
	if err != nil {
		t.Fatalf("start agent child process: %v", err)
	}
	readUntil(t, session, "READY:poc")
	os.Exit(0)
}

func runAgentProcess(t *testing.T, sessionID string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=TestAgentProcess")
	cmd.Env = append(os.Environ(), "GO_WANT_AGENT_PROCESS=1", "POC_AGENT_SESSION_ID="+sessionID)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("run and stop agent process: %v; output=%s", err, output)
	}
}

func start(t *testing.T, backend terminal.Backend, id string) (terminal.Session, terminal.Config) {
	t.Helper()
	config := terminal.Config{
		ID: id, Dir: t.TempDir(), Command: HelperCommand(), Size: terminal.Size{Cols: 80, Rows: 24},
	}
	session, err := backend.Start(config)
	if err != nil {
		t.Fatalf("start %s: %v", id, err)
	}
	t.Cleanup(func() {
		_ = session.Close()
		_ = backend.Kill(config.ID)
	})
	readUntil(t, session, "READY:poc")
	return session, config
}

func writeCommand(t *testing.T, session terminal.Session, command string) {
	t.Helper()
	if _, err := session.Write([]byte(command + "\n")); err != nil {
		t.Fatalf("write command %q: %v", command, err)
	}
}

func readUntil(t *testing.T, session terminal.Session, token string) {
	t.Helper()
	type result struct {
		output []byte
		err    error
	}
	completed := make(chan result, 1)
	go func() {
		var output []byte
		buffer := make([]byte, 4096)
		for !bytes.Contains(output, []byte(token)) {
			count, err := session.Read(buffer)
			if count > 0 {
				output = append(output, buffer[:count]...)
			}
			if err != nil {
				completed <- result{output: output, err: err}
				return
			}
		}
		completed <- result{output: output}
	}()
	select {
	case result := <-completed:
		if result.err != nil {
			t.Fatalf("read until %q: %v; output=%q", token, result.err, result.output)
		}
	case <-time.After(5 * time.Second):
		_ = session.Close()
		select {
		case result := <-completed:
			t.Fatalf("timed out waiting for %q: %v; output=%q", token, result.err, result.output)
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for %q", token)
		}
	}
}

func waitSession(session terminal.Session) error {
	completed := make(chan error, 1)
	go func() { completed <- session.Wait() }()
	select {
	case err := <-completed:
		return err
	case <-time.After(5 * time.Second):
		return errWaitTimeout
	}
}
