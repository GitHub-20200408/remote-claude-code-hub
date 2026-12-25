package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/remote-claude-code-hub/control-plane/internal/agent"
	"github.com/remote-claude-code-hub/control-plane/internal/api"
	"github.com/remote-claude-code-hub/control-plane/internal/chat"
	"github.com/remote-claude-code-hub/control-plane/internal/config"
	"github.com/remote-claude-code-hub/control-plane/internal/host"
	"github.com/remote-claude-code-hub/control-plane/internal/session"
	"github.com/remote-claude-code-hub/control-plane/internal/storage/sqlite"
	"github.com/remote-claude-code-hub/control-plane/internal/terminal"
	"github.com/remote-claude-code-hub/control-plane/internal/workspace"
	"github.com/remote-claude-code-hub/control-plane/pkg/logger"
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

	token, err := config.LoadToken(cfg.AgentAuth.TokenFile)
	if err != nil {
		return err
	}
	if token == "" {
		log.Warn("agent authentication is not configured")
	}
	browserToken, err := config.LoadToken(cfg.BrowserAuth.TokenFile)
	if err != nil {
		return err
	}
	if browserToken == "" {
		log.Warn("browser terminal authentication is not configured")
	}
	database, err := sqlite.Open(cfg.Storage.Path)
	if err != nil {
		return err
	}
	defer database.Close()
	hosts := host.NewManager(database)
	if err := hosts.MarkAllOffline(); err != nil {
		return err
	}
	workspaces := workspace.NewManager(workspace.NewStore(database), hosts)
	sessions := session.NewManager(session.NewStore(database), hosts, workspaces)
	agentService := agent.NewService(log, hosts, token, sessions)
	workspaces.SetGateway(agentService)
	sessions.SetGateway(agentService)
	terminalGateway := terminal.NewGateway(sessions, agentService, browserToken)
	chatGateway := chat.NewGateway(chat.NewStore(database), sessions, agentService, browserToken)
	sessions.SetTerminalGateway(terminalGateway)
	sessions.SetChatGateway(chatGateway)
	agentService.SetTerminalHandler(terminalGateway)
	agentService.SetChatHandler(chatGateway)

	server := &http.Server{
		Addr:              cfg.Server.Address,
		Handler:           api.NewRouter(hosts, workspaces, sessions, agentService, terminalGateway, chatGateway),
		ReadHeaderTimeout: cfg.Server.ReadHeaderTimeout(),
	}
	serverErrors := make(chan error, 1)
	go func() {
		log.Info("control plane listening", "address", cfg.Server.Address)
		serverErrors <- server.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.Server.ShutdownTimeout())
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown server: %w", err)
		}
		log.Info("control plane stopped")
		return nil
	case err := <-serverErrors:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("serve HTTP: %w", err)
	}
}
