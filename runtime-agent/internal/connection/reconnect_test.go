package connection

import (
	"testing"
	"time"
)

func TestReconnectBackoffIsExponentialBoundedAndResettable(t *testing.T) {
	backoff := newReconnectBackoff(time.Second, 3*time.Second)
	for index, maximum := range []time.Duration{time.Second, 2 * time.Second, 3 * time.Second, 3 * time.Second} {
		delay := backoff.Next()
		minimum := maximum / 2
		if delay < minimum || delay > maximum {
			t.Fatalf("delay %d = %s, want between %s and %s", index, delay, minimum, maximum)
		}
	}
	backoff.Reset()
	delay := backoff.Next()
	if delay < 500*time.Millisecond || delay > time.Second {
		t.Fatalf("delay after reset = %s", delay)
	}
}
