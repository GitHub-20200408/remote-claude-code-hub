package terminal

import (
	"errors"
	"fmt"
	"sync"
)

const maxCachedBytes = 2 * 1024 * 1024

var (
	ErrNotFound    = errors.New("terminal session not found")
	ErrClosed      = errors.New("terminal session is closed")
	ErrUnsupported = errors.New("terminal sessions are unsupported on this platform")
)

type Size struct {
	Cols uint16
	Rows uint16
}

type AttachPayload struct {
	SessionID     string `json:"session_id"`
	AfterSequence uint64 `json:"after_sequence"`
	Cols          int    `json:"cols"`
	Rows          int    `json:"rows"`
	Token         string `json:"token,omitempty"`
}

type Attached struct {
	SessionID      string `json:"session_id"`
	Reset          bool   `json:"reset"`
	LatestSequence uint64 `json:"latest_sequence"`
}

type ResizePayload struct {
	SessionID string `json:"session_id"`
	Cols      int    `json:"cols"`
	Rows      int    `json:"rows"`
}

type DetachPayload struct {
	SessionID string `json:"session_id"`
}

type AttachResult struct {
	Response Attached
	Replay   []Frame
}

type EmitFunc func(sessionID string, sequence uint64, payload []byte) error

type connector interface {
	attach(sessionID string, size Size) (terminalSession, error)
}

type terminalSession interface {
	Read([]byte) (int, error)
	Write([]byte) (int, error)
	Resize(Size) error
	Close() error
}

type Manager struct {
	connector connector

	mu      sync.Mutex
	streams map[string]*stream

	emitMu sync.RWMutex
	emit   EmitFunc
}

type stream struct {
	session terminalSession

	mu      sync.Mutex
	cache   []Frame
	bytes   int
	latest  uint64
	closed  bool
	writeMu sync.Mutex
}

func NewManager(socket string) *Manager {
	return newManager(newTmuxConnector(socket))
}

func newManager(connector connector) *Manager {
	return &Manager{connector: connector, streams: make(map[string]*stream)}
}

func (m *Manager) SetEmitter(emit EmitFunc) {
	m.emitMu.Lock()
	defer m.emitMu.Unlock()
	m.emit = emit
}

func (m *Manager) Attach(payload AttachPayload) (AttachResult, error) {
	size, err := attachSize(payload.Cols, payload.Rows)
	if err != nil {
		return AttachResult{}, err
	}
	m.mu.Lock()
	current := m.streams[payload.SessionID]
	if current == nil {
		session, err := m.connector.attach(payload.SessionID, size)
		if err != nil {
			m.mu.Unlock()
			return AttachResult{}, err
		}
		current = &stream{session: session}
		m.streams[payload.SessionID] = current
		go m.readLoop(payload.SessionID, current)
	}
	m.mu.Unlock()

	current.mu.Lock()
	defer current.mu.Unlock()
	if current.closed {
		return AttachResult{}, ErrClosed
	}
	reset, replay := replayAfter(current, payload.AfterSequence)
	return AttachResult{
		Response: Attached{SessionID: payload.SessionID, Reset: reset, LatestSequence: current.latest},
		Replay:   replay,
	}, nil
}

func (m *Manager) Write(sessionID string, payload []byte) error {
	current, err := m.get(sessionID)
	if err != nil {
		return err
	}
	current.writeMu.Lock()
	defer current.writeMu.Unlock()
	current.mu.Lock()
	closed := current.closed
	current.mu.Unlock()
	if closed {
		return ErrClosed
	}
	_, err = current.session.Write(payload)
	return err
}

func (m *Manager) Resize(payload ResizePayload) error {
	size, err := attachSize(payload.Cols, payload.Rows)
	if err != nil {
		return err
	}
	current, err := m.get(payload.SessionID)
	if err != nil {
		return err
	}
	return current.session.Resize(size)
}

func (m *Manager) Detach(string) error {
	return nil
}

func (m *Manager) Close(sessionID string) error {
	m.mu.Lock()
	current := m.streams[sessionID]
	delete(m.streams, sessionID)
	m.mu.Unlock()
	if current == nil {
		return nil
	}
	current.mu.Lock()
	current.closed = true
	current.mu.Unlock()
	return current.session.Close()
}

func (m *Manager) get(sessionID string) (*stream, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	current := m.streams[sessionID]
	if current == nil {
		return nil, ErrNotFound
	}
	return current, nil
}

func (m *Manager) readLoop(sessionID string, current *stream) {
	buffer := make([]byte, 16*1024)
	for {
		count, err := current.session.Read(buffer)
		if count > 0 {
			payload := append([]byte(nil), buffer[:count]...)
			current.mu.Lock()
			if !current.closed {
				current.latest++
				frame := Frame{Type: FrameOutput, SessionID: sessionID, Sequence: current.latest, Payload: payload}
				current.cache = append(current.cache, frame)
				current.bytes += len(payload)
				for current.bytes > maxCachedBytes && len(current.cache) > 1 {
					current.bytes -= len(current.cache[0].Payload)
					current.cache = current.cache[1:]
				}
			}
			sequence := current.latest
			closed := current.closed
			current.mu.Unlock()
			if !closed {
				m.emitMu.RLock()
				emit := m.emit
				m.emitMu.RUnlock()
				if emit != nil {
					_ = emit(sessionID, sequence, payload)
				}
			}
		}
		if err != nil {
			current.mu.Lock()
			current.closed = true
			current.mu.Unlock()
			return
		}
	}
}

func replayAfter(current *stream, after uint64) (bool, []Frame) {
	reset := after == 0 || after > current.latest
	if !reset && len(current.cache) > 0 && after < current.cache[0].Sequence-1 {
		reset = true
	}
	if reset {
		return true, append([]Frame(nil), current.cache...)
	}
	if after == current.latest {
		return false, nil
	}
	replay := make([]Frame, 0)
	for _, frame := range current.cache {
		if frame.Sequence > after {
			replay = append(replay, frame)
		}
	}
	return false, replay
}

func attachSize(cols, rows int) (Size, error) {
	if cols <= 0 || cols > 500 || rows <= 0 || rows > 200 {
		return Size{}, fmt.Errorf("terminal size must be within 1x1 and 500x200")
	}
	return Size{Cols: uint16(cols), Rows: uint16(rows)}, nil
}
