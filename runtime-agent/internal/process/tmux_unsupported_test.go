//go:build !linux

package process

import (
	"errors"
	"testing"
)

func TestTmuxManagerUnsupported(t *testing.T) {
	manager := NewTmuxManager("command", nil, nil, "socket")
	if _, err := manager.Start("session", "", nil); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Start error = %v, want ErrUnsupported", err)
	}
	if _, err := manager.Stop("session"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Stop error = %v, want ErrUnsupported", err)
	}
	if _, err := manager.Attach("session"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Attach error = %v, want ErrUnsupported", err)
	}
	if started, ok := manager.Get("session"); ok || started != nil {
		t.Fatal("Get returned a process on an unsupported platform")
	}
}
