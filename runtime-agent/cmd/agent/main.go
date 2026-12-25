package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	stdruntime "runtime"
	"sort"
	"syscall"

	"github.com/remote-claude-code-hub/runtime-agent/internal/agent"
	"github.com/remote-claude-code-hub/runtime-agent/internal/chat"
	"github.com/remote-claude-code-hub/runtime-agent/internal/config"
	"github.com/remote-claude-code-hub/runtime-agent/internal/connection"
	"github.com/remote-claude-code-hub/runtime-agent/internal/history"
	"github.com/remote-claude-code-hub/runtime-agent/internal/process"
	"github.com/remote-claude-code-hub/runtime-agent/internal/session"
	"github.com/remote-claude-code-hub/runtime-agent/internal/storage"
	"github.com/remote-claude-code-hub/runtime-agent/internal/terminal"
	"github.com/remote-claude-code-hub/runtime-agent/internal/workspace"
	"github.com/remote-claude-code-hub/runtime-agent/pkg/logger"
)

func main() {
	configPath := flag.String("config", "", "path to YAML configuration")
	flag.Parse()

	if err := run(*configPath); err != nil {
		log.Fatal(err)
	}
}

func run(configPath string) error {
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	log, err := logger.New(cfg.Log.Level, os.Stdout)
	if err != nil {
		return err
	}

	database, err := storage.Open(filepath.Join(cfg.Runtime.DataDir, "agent.db"))
	if err != nil {
		return err
	}
	defer database.Close()
	tmuxSocket := "rcch-" + cfg.Agent.ID
	sessionEnvironment := environmentList(cfg.Session.Environment)
	processManager := process.NewTmuxManager(cfg.Session.Command, cfg.Session.Args, sessionEnvironment, tmuxSocket)
	chatManager := chat.NewManager(cfg.Session.Command, cfg.Session.Args, sessionEnvironment, log)
	terminalManager := terminal.NewManager(tmuxSocket)
	historyRoot, err := claudeConfigDirectory(cfg.Session.Environment)
	if err != nil {
		return err
	}
	workspaceValidator, err := workspace.NewValidator(cfg.Workspace.AllowedDirectories)
	if err != nil {
		return fmt.Errorf("configure workspace validator: %w", err)
	}
	sessionManager := session.NewManager(session.NewStore(database), processManager, "claude", cfg.Session.MaxSessions)
	sessionManager.SetChatManager(chatManager)
	defer sessionManager.Close()
	sessionManager.SetTerminalManager(terminalManager)
	historyCleaner := history.NewCleaner(historyRoot)
	sessionManager.SetHistoryCleaner(historyCleaner)
	sessionManager.SetHistoryInspector(historyCleaner)
	sessionManager.SetSessionRegistry(history.NewSessionRegistry(historyRoot))
	sessionManager.SetWorkspaceValidator(workspaceValidator)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var connectionManager connection.Manager
	if cfg.ControlPlane.URL != "" {
		token, err := config.LoadToken(cfg.Security.TokenFile)
		if err != nil {
			return err
		}
		hostname, err := os.Hostname()
		if err != nil {
			return fmt.Errorf("read hostname: %w", err)
		}
		webSocketManager := connection.NewWebSocketManager(connection.Config{
			URL: cfg.ControlPlane.URL, Token: token, AgentID: cfg.Agent.ID, AgentVersion: "0.1.0",
			Hostname: hostname, OS: stdruntime.GOOS, Architecture: stdruntime.GOARCH, Capabilities: []string{"session", "terminal", "chat", "workspace"},
		}, log)
		webSocketManager.SetSessionManager(sessionManager)
		webSocketManager.SetWorkspaceManager(workspaceValidator)
		sessionManager.SetEventSink(webSocketManager)
		sessionManager.SetTerminalEventSink(webSocketManager)
		connectionManager = webSocketManager
	} else {
		log.Warn("control plane URL is not configured; agent remains idle")
	}

	lifecycle := agent.NewLifecycle(cfg.Agent.ID, log, connectionManager)
	if err := lifecycle.Run(ctx); err != nil {
		return fmt.Errorf("run agent lifecycle: %w", err)
	}
	return lifecycle.Close()
}

func claudeConfigDirectory(environment map[string]string) (string, error) {
	if configDir := environment["CLAUDE_CONFIG_DIR"]; configDir != "" {
		if !filepath.IsAbs(configDir) {
			return "", fmt.Errorf("session.environment CLAUDE_CONFIG_DIR must be an absolute path")
		}
		return configDir, nil
	}
	home := environment["HOME"]
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home directory for Claude history: %w", err)
		}
	}
	if home == "" {
		return "", fmt.Errorf("home directory for Claude history is empty")
	}
	if !filepath.IsAbs(home) {
		return "", fmt.Errorf("HOME for Claude history must be an absolute path")
	}
	return filepath.Join(home, ".claude"), nil
}

func environmentList(environment map[string]string) []string {
	keys := make([]string, 0, len(environment))
	for key := range environment {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := make([]string, 0, len(keys))
	for _, key := range keys {
		result = append(result, key+"="+environment[key])
	}
	return result
}
