package connection

import (
	"math/rand"
	"time"
)

type reconnectBackoff struct {
	initial time.Duration
	maximum time.Duration
	current time.Duration
}

func newReconnectBackoff(initial, maximum time.Duration) *reconnectBackoff {
	return &reconnectBackoff{initial: initial, maximum: maximum, current: initial}
}

func (b *reconnectBackoff) Reset() {
	b.current = b.initial
}

func (b *reconnectBackoff) Next() time.Duration {
	delay := b.current
	b.current *= 2
	if b.current > b.maximum {
		b.current = b.maximum
	}
	jitter := 0.5 + rand.Float64()/2
	return time.Duration(float64(delay) * jitter)
}
