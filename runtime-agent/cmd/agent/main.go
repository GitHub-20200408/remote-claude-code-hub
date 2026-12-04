package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	stdruntime "runtime"
	"syscall"

	"github.com/remote-claude-code-hub/runtime-agent/internal/agent"
	"github.com/remote-claude-code-hub/runtime-agent/internal/config"
	"github.com/remote-claude-code-hub/runtime-agent/internal/connection"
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
		connectionManager = connection.NewWebSocketManager(connection.Config{
			URL: cfg.ControlPlane.URL, Token: token, AgentID: cfg.Agent.ID, AgentVersion: "0.1.0",
			Hostname: hostname, OS: stdruntime.GOOS, Architecture: stdruntime.GOARCH, Capabilities: []string{},
		}, log)
	} else {
		log.Warn("control plane URL is not configured; agent remains idle")
	}

	lifecycle := agent.NewLifecycle(cfg.Agent.ID, log, connectionManager)
	if err := lifecycle.Run(ctx); err != nil {
		return fmt.Errorf("run agent lifecycle: %w", err)
	}
	return lifecycle.Close()
}
