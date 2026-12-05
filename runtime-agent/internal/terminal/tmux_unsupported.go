//go:build !linux

package terminal

type unsupportedConnector struct{}

func newTmuxConnector(string) connector {
	return unsupportedConnector{}
}

func (unsupportedConnector) attach(string, Size) (terminalSession, error) {
	return nil, ErrUnsupported
}
