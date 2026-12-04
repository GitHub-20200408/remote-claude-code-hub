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

	log.Info("ready", "service", "runtime-agent")
	if !strings.Contains(output.String(), `"msg":"ready"`) {
		t.Fatalf("unexpected log output: %s", output.String())
	}
}
