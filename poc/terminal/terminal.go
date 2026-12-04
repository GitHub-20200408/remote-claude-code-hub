package terminal

import (
	"errors"
	"io"
)

var (
	ErrNotFound    = errors.New("terminal session not found")
	ErrUnsupported = errors.New("terminal operation is unsupported")
)

type Size struct {
	Cols uint16
	Rows uint16
}

type Config struct {
	ID      string
	Dir     string
	Command []string
	Size    Size
}

type Session interface {
	io.Reader
	io.Writer
	io.Closer
	Resize(Size) error
	Wait() error
}

type Backend interface {
	Start(Config) (Session, error)
	Attach(id string, size Size) (Session, error)
	History(id string) ([]byte, error)
	Kill(id string) error
}

type ResourceUsage struct {
	ProcessCount int
	RSSKB        int64
	CPUTicks     int64
}

type ResourceReporter interface {
	ResourceUsage() (ResourceUsage, error)
}
