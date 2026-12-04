package agent

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/remote-claude-code-hub/runtime-agent/internal/connection"
)

type Lifecycle struct {
	agentID    string
	logger     *slog.Logger
	connection connection.Manager
}

func NewLifecycle(agentID string, logger *slog.Logger, connectionManager connection.Manager) *Lifecycle {
	return &Lifecycle{agentID: agentID, logger: logger, connection: connectionManager}
}

func (l *Lifecycle) Run(ctx context.Context) error {
	l.logger.Info("runtime agent started", "agent_id", l.agentID)
	defer l.logger.Info("runtime agent stopped", "agent_id", l.agentID)

	if l.connection == nil {
		<-ctx.Done()
		return nil
	}

	connectionErrors := make(chan error, 1)
	go func() {
		connectionErrors <- l.connection.Run(ctx)
	}()

	select {
	case <-ctx.Done():
		return nil
	case err := <-connectionErrors:
		if err != nil {
			return fmt.Errorf("run connection: %w", err)
		}
		return nil
	}
}

func (l *Lifecycle) Close() error {
	if l.connection == nil {
		return nil
	}
	if err := l.connection.Close(); err != nil {
		return fmt.Errorf("close connection: %w", err)
	}
	return nil
}
