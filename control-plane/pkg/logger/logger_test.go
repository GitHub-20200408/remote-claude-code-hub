package logger

import (
	"bytes"
	"strings"
	"testing"
)

func TestNewWritesStructuredLogs(t *testing.T) {
	var output bytes.Buffer
	log, err := New("info", &output)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	log.Info("ready", "service", "control-plane")
	if !strings.Contains(output.String(), `"msg":"ready"`) {
		t.Fatalf("unexpected log output: %s", output.String())
	}
}

func TestNewRejectsInvalidLevel(t *testing.T) {
	if _, err := New("verbose", &bytes.Buffer{}); err == nil {
		t.Fatal("New() accepted an invalid level")
	}
}
