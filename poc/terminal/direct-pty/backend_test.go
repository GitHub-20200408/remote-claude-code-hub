//go:build linux

package directpty

import (
	"testing"

	terminal "github.com/remote-claude-code-hub/poc/terminal"
	"github.com/remote-claude-code-hub/poc/terminal/internal/terminaltest"
)

func TestTerminalScenarios(t *testing.T) {
	terminaltest.Run(t, func() terminal.Backend { return NewBackend() }, terminaltest.Capabilities{
		ExactExitCode: true,
	})
}

func TestClaudeCodeStartup(t *testing.T) {
	terminaltest.ClaudeCodeSmoke(t, func() terminal.Backend { return NewBackend() })
}

func TestHelperProcess(t *testing.T) {
	terminaltest.HelperProcess()
}

func TestAgentProcess(t *testing.T) {
	terminaltest.AgentProcess(t, func() terminal.Backend { return NewBackend() })
}
