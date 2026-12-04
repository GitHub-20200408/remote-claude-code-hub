package agent

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/remote-claude-code-hub/runtime-agent/pkg/logger"
)

type connectionStub struct {
	closed bool
}

func (c *connectionStub) Run(ctx context.Context) error {
	<-ctx.Done()
	return nil
}

func (c *connectionStub) Close() error {
	c.closed = true
	return nil
}

func TestLifecycleStopsOnCancellation(t *testing.T) {
	log, err := logger.New("info", &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	connection := &connectionStub{}
	lifecycle := NewLifecycle("agent-test", log, connection)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- lifecycle.Run(ctx) }()
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run() did not stop after cancellation")
	}
	if err := lifecycle.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if !connection.closed {
		t.Fatal("Close() did not close the connection")
	}
}

func TestLifecyclePropagatesConnectionErrors(t *testing.T) {
	log, err := logger.New("info", &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	lifecycle := NewLifecycle("agent-test", log, failingConnection{})
	if err := lifecycle.Run(context.Background()); !errors.Is(err, errConnectionFailed) {
		t.Fatalf("Run() error = %v, want %v", err, errConnectionFailed)
	}
}

var errConnectionFailed = errors.New("connection failed")

type failingConnection struct{}

func (failingConnection) Run(context.Context) error { return errConnectionFailed }
func (failingConnection) Close() error              { return nil }
