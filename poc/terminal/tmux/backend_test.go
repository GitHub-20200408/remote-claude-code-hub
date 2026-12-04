//go:build linux

package tmux

import (
	"fmt"
	"os"
	"os/exec"
	"testing"

	terminal "github.com/remote-claude-code-hub/poc/terminal"
	"github.com/remote-claude-code-hub/poc/terminal/internal/terminaltest"
)

func TestTerminalScenarios(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	socket := testSocket()
	t.Setenv("POC_TMUX_SOCKET", socket)
	t.Cleanup(func() {
		_ = exec.Command("tmux", "-L", socket, "kill-server").Run()
	})
	terminaltest.Run(t, func() terminal.Backend { return NewBackend(socket) }, terminaltest.Capabilities{
		ReattachAfterAgentRestart: true,
		History:                   true,
		RedrawOnAttach:            true,
	})
}

func TestClaudeCodeStartup(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	terminaltest.ClaudeCodeSmoke(t, func() terminal.Backend { return NewBackend(testSocket()) })
}

func TestHelperProcess(t *testing.T) {
	terminaltest.HelperProcess()
}

func TestAgentProcess(t *testing.T) {
	terminaltest.AgentProcess(t, func() terminal.Backend { return NewBackend(testSocket()) })
}

func testSocket() string {
	if socket := os.Getenv("POC_TMUX_SOCKET"); socket != "" {
		return socket
	}
	return fmt.Sprintf("rcch-poc-%d", os.Getpid())
}
