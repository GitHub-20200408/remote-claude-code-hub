package logger

import (
	"fmt"
	"io"
	"log/slog"
)

func New(level string, output io.Writer) (*slog.Logger, error) {
	var parsedLevel slog.Level
	if err := parsedLevel.UnmarshalText([]byte(level)); err != nil {
		return nil, fmt.Errorf("parse log level: %w", err)
	}

	handler := slog.NewJSONHandler(output, &slog.HandlerOptions{Level: parsedLevel})
	return slog.New(handler), nil
}
