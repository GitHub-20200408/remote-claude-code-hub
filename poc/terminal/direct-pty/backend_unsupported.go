//go:build !linux

package directpty

import terminal "github.com/remote-claude-code-hub/poc/terminal"

type Backend struct{}

func NewBackend() *Backend {
	return &Backend{}
}

func (b *Backend) Start(terminal.Config) (terminal.Session, error) {
	return nil, terminal.ErrUnsupported
}

func (b *Backend) Attach(string, terminal.Size) (terminal.Session, error) {
	return nil, terminal.ErrUnsupported
}

func (b *Backend) History(string) ([]byte, error) {
	return nil, terminal.ErrUnsupported
}

func (b *Backend) Kill(string) error {
	return terminal.ErrUnsupported
}
