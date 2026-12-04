package connection

import "context"

// Manager defines the Agent lifecycle's transport boundary. The WSS
// implementation is intentionally deferred to Phase 1.
type Manager interface {
	Run(ctx context.Context) error
	Close() error
}
