package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/remote-claude-code-hub/runtime-agent/internal/agent"
	"github.com/remote-claude-code-hub/runtime-agent/internal/config"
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

	lifecycle := agent.NewLifecycle(cfg.Agent.ID, log, nil)
	if err := lifecycle.Run(ctx); err != nil {
		return fmt.Errorf("run agent lifecycle: %w", err)
	}
	return lifecycle.Close()
}
