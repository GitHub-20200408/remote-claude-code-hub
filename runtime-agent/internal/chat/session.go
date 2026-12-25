package chat

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

const maxMessageBytes = 32 * 1024

var (
	ErrNotFound  = errors.New("chat session not found")
	ErrBusy      = errors.New("chat generation is already running")
	ErrClosed    = errors.New("chat session is closed")
	ErrInterrupt = errors.New("chat generation is not running")
)

type Callbacks struct {
	OnEvent func(*Session, Event)
	OnExit  func(*Session, int)
}

type Manager struct {
	command     string
	args        []string
	environment []string
	logger      *slog.Logger
	generation  atomic.Uint64

	mu       sync.Mutex
	sessions map[string]*Session
}

type Session struct {
	id              string
	generation      uint64
	claudeSessionID string
	manager         *Manager
	process         *commandProcess
	callbacks       Callbacks
	activated       chan struct{}
	activateOnce    sync.Once
	stopOnce        sync.Once
	writeMu         sync.Mutex
	stateMu         sync.Mutex
	busy            bool
	rewinding       bool
	stopRequested   bool
	closing         bool
	pendingMu       sync.Mutex
	pending         map[string]pendingControlRequest
	controlTimeout  time.Duration
	catalogMu       sync.Mutex
	catalog         *CommandCatalog
	commandsMu      sync.Mutex
	commands        map[string]*commandExecution
}

func NewManager(command string, args, environment []string, logger *slog.Logger) *Manager {
	if logger == nil {
		logger = slog.Default()
	}
	return &Manager{command: command, args: append([]string(nil), args...), environment: append([]string(nil), environment...), logger: logger, sessions: make(map[string]*Session)}
}

func (m *Manager) Start(sessionID, workingDirectory, claudeSessionID string, resume bool, callbacks Callbacks) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if current, ok := m.sessions[sessionID]; ok {
		select {
		case <-current.process.done:
			delete(m.sessions, sessionID)
		default:
			return nil, ErrBusy
		}
	}
	identityOption := "--session-id"
	if resume {
		identityOption = "--resume"
	}
	args := make([]string, 0, len(m.args)+10)
	args = append(args, m.args...)
	args = append(args, "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--replay-user-messages", identityOption, claudeSessionID)
	environment := make([]string, 0, len(m.environment)+1)
	for _, value := range m.environment {
		if !strings.HasPrefix(value, "CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING=") {
			environment = append(environment, value)
		}
	}
	environment = append(environment, "CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING=true")
	started, err := startCommandProcess(m.command, args, environment, workingDirectory)
	if err != nil {
		return nil, err
	}
	current := &Session{
		id: sessionID, generation: m.generation.Add(1), claudeSessionID: claudeSessionID,
		manager: m, process: started, callbacks: callbacks, activated: make(chan struct{}),
		pending: make(map[string]pendingControlRequest), controlTimeout: 10 * time.Second, commands: make(map[string]*commandExecution),
	}
	m.sessions[sessionID] = current
	go current.readStdout()
	go current.readStderr()
	go current.watchExit()
	return current, nil
}

func (m *Manager) Get(sessionID string) (*Session, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	current, ok := m.sessions[sessionID]
	if !ok {
		return nil, false
	}
	select {
	case <-current.process.done:
		delete(m.sessions, sessionID)
		return nil, false
	default:
		return current, true
	}
}

func (m *Manager) remove(sessionID string, current *Session) {
	m.mu.Lock()
	if m.sessions[sessionID] == current {
		delete(m.sessions, sessionID)
	}
	m.mu.Unlock()
}

func (m *Manager) Close() {
	m.mu.Lock()
	sessions := make([]*Session, 0, len(m.sessions))
	for _, current := range m.sessions {
		sessions = append(sessions, current)
	}
	m.mu.Unlock()
	for _, current := range sessions {
		current.Stop()
	}
}

func (s *Session) ID() string            { return s.id }
func (s *Session) Generation() uint64    { return s.generation }
func (s *Session) PID() int              { return s.process.cmd.Process.Pid }
func (s *Session) Done() <-chan struct{} { return s.process.done }

func (s *Session) Activate() {
	s.activateOnce.Do(func() { close(s.activated) })
}

func (s *Session) Send(clientMessageID, text string) error {
	if clientMessageID == "" || strings.TrimSpace(text) == "" || len(text) > maxMessageBytes {
		return errors.New("client_message_id and non-empty text up to 32 KiB are required")
	}
	s.stateMu.Lock()
	if s.closing {
		s.stateMu.Unlock()
		return ErrClosed
	}
	if s.busy || s.rewinding {
		s.stateMu.Unlock()
		return ErrBusy
	}
	s.busy = true
	s.stopRequested = false
	s.stateMu.Unlock()

	claudeMessageID := uuid.NewString()
	message := map[string]any{"type": "user", "uuid": claudeMessageID, "message": map[string]any{"role": "user", "content": text}, "parent_tool_use_id": nil}
	if err := s.writeJSON(message); err != nil {
		s.stateMu.Lock()
		s.busy = false
		s.stateMu.Unlock()
		return err
	}
	s.emit(Event{EventID: newEventID(), SessionID: s.id, Type: EventUserMessage, Timestamp: time.Now().UTC(), Payload: UserMessage{ClientMessageID: clientMessageID, ClaudeMessageID: claudeMessageID, Text: text}})
	s.emit(Event{EventID: newEventID(), SessionID: s.id, Type: EventStatusChange, Timestamp: time.Now().UTC(), Payload: StatusChange{Status: "generating"}})
	return nil
}

func (s *Session) StopGeneration() error {
	s.stateMu.Lock()
	if s.closing {
		s.stateMu.Unlock()
		return ErrClosed
	}
	if !s.busy || s.stopRequested {
		s.stateMu.Unlock()
		return ErrInterrupt
	}
	s.stopRequested = true
	s.stateMu.Unlock()
	requestID := newEventID()
	request := map[string]any{"type": "control_request", "request_id": requestID, "request": map[string]any{"subtype": "interrupt"}}
	if err := s.writeJSON(request); err != nil {
		s.stateMu.Lock()
		s.stopRequested = false
		s.stateMu.Unlock()
		return err
	}
	return nil
}

func (s *Session) Stop() {
	s.stopOnce.Do(func() {
		s.stateMu.Lock()
		s.closing = true
		s.stateMu.Unlock()
		s.Activate()
		s.failPending(ErrClosed)
		s.process.stop()
		s.manager.remove(s.id, s)
	})
}

func (s *Session) writeJSON(value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	for len(data) > 0 {
		written, err := s.process.stdin.Write(data)
		if err != nil {
			return fmt.Errorf("write chat input: %w", err)
		}
		data = data[written:]
	}
	return nil
}

func (s *Session) readStdout() {
	<-s.activated
	reader := bufio.NewReaderSize(s.process.stdout, 64*1024)
	for {
		line, err := readLine(reader)
		if err != nil {
			if !errors.Is(err, io.EOF) {
				s.emitError("CHAT_PROTOCOL_ERROR", err.Error(), false)
			}
			s.stateMu.Lock()
			closing := s.closing
			s.stateMu.Unlock()
			if !closing && !errors.Is(err, io.EOF) {
				go s.Stop()
			}
			return
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var header struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(line, &header) == nil && header.Type == "control_response" {
			s.handleControlResponse(line)
			continue
		}
		events, decodeErr := decodeEvent(line, s.id, s.claudeSessionID)
		if decodeErr != nil {
			s.emitError("CHAT_PROTOCOL_ERROR", decodeErr.Error(), false)
			go s.Stop()
			return
		}
		for _, event := range events {
			if event.Type == EventCompleted {
				completed, _ := event.Payload.(Completed)
				s.stateMu.Lock()
				interrupted := s.stopRequested
				s.busy = false
				s.stopRequested = false
				s.stateMu.Unlock()
				if completed.IsError && !interrupted {
					s.emitError("CHAT_TURN_FAILED", "Claude turn ended with "+completed.Subtype, true)
				}
				s.emit(event)
				s.emit(Event{EventID: newEventID(), SessionID: s.id, Type: EventStatusChange, Timestamp: time.Now().UTC(), Payload: StatusChange{Status: "idle"}})
				continue
			}
			s.emit(event)
		}
	}
}

func (s *Session) readStderr() {
	buffer := &limitedBuffer{limit: 64 * 1024}
	_, _ = io.Copy(buffer, s.process.stderr)
	if buffer.Len() > 0 {
		s.manager.logger.Debug("Claude chat stderr", "session_id", s.id, "output", buffer.String())
	}
}

func (s *Session) watchExit() {
	<-s.process.done
	s.failPending(ErrClosed)
	<-s.activated
	s.manager.remove(s.id, s)
	if s.callbacks.OnExit != nil {
		s.callbacks.OnExit(s, s.process.exitCode)
	}
}

func (s *Session) emit(event Event) {
	if s.callbacks.OnEvent != nil {
		s.callbacks.OnEvent(s, event)
	}
}

func (s *Session) emitError(code, message string, retryable bool) {
	s.emit(Event{EventID: newEventID(), SessionID: s.id, Type: EventError, Timestamp: time.Now().UTC(), Payload: Error{Code: code, Message: message, Retryable: retryable}})
}

func readLine(reader *bufio.Reader) ([]byte, error) {
	line := make([]byte, 0, 1024)
	for {
		fragment, err := reader.ReadSlice('\n')
		line = append(line, fragment...)
		if len(line) > maxEventBytes {
			return nil, fmt.Errorf("chat event exceeds %d bytes", maxEventBytes)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) && len(line) > 0 {
			return line, nil
		}
		if err != nil {
			return nil, err
		}
		return line, nil
	}
}

type limitedBuffer struct {
	buffer bytes.Buffer
	limit  int
}

func (b *limitedBuffer) Write(data []byte) (int, error) {
	original := len(data)
	remaining := b.limit - b.buffer.Len()
	if remaining > 0 {
		if len(data) > remaining {
			data = data[:remaining]
		}
		_, _ = b.buffer.Write(data)
	}
	return original, nil
}
func (b *limitedBuffer) Len() int       { return b.buffer.Len() }
func (b *limitedBuffer) String() string { return b.buffer.String() }
