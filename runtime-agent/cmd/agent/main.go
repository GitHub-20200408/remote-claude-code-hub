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
	"github.com/remote-claude-code-hub/runtime-agent/internal/config"
	"github.com/remote-claude-code-hub/runtime-agent/internal/connection"
	"github.com/remote-claude-code-hub/runtime-agent/internal/process"
	"github.com/remote-claude-code-hub/runtime-agent/internal/session"
	"github.com/remote-claude-code-hub/runtime-agent/internal/storage"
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
	processManager := process.NewManager(cfg.Session.Command, cfg.Session.Args, environmentList(cfg.Session.Environment))
	sessionManager := session.NewManager(session.NewStore(database), processManager, "claude", cfg.Session.MaxSessions)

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
			Hostname: hostname, OS: stdruntime.GOOS, Architecture: stdruntime.GOARCH, Capabilities: []string{"session"},
		}, log)
		webSocketManager.SetSessionManager(sessionManager)
		sessionManager.SetEventSink(webSocketManager)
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
