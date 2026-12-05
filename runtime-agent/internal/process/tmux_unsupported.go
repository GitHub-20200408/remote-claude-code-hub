//go:build !linux

package process

type TmuxManager struct{}

func NewTmuxManager(command string, args, environment []string, socket string) *TmuxManager {
	return &TmuxManager{}
}

func (m *TmuxManager) Start(sessionID, workingDirectory string, extraArgs []string) (*Process, error) {
	return nil, ErrUnsupported
}

func (m *TmuxManager) Stop(sessionID string) (*Process, error) {
	return nil, ErrUnsupported
}

func (m *TmuxManager) Get(sessionID string) (*Process, bool) {
	return nil, false
}

func (m *TmuxManager) Attach(sessionID string) (*Process, error) {
	return nil, ErrUnsupported
}
