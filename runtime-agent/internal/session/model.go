package session

import (
	"encoding/json"
	"time"
)

type State string

const (
	StateCreating State = "creating"
	StateRunning  State = "running"
	StateStopping State = "stopping"
	StateStopped  State = "stopped"
	StateExited   State = "exited"
	StateFailed   State = "failed"
	StateUnknown  State = "unknown"
)

type Session struct {
	ID               string     `json:"id"`
	WorkspaceID      string     `json:"workspace_id,omitempty"`
	Mode             Mode       `json:"mode"`
	State            State      `json:"state"`
	WorkingDirectory string     `json:"working_directory"`
	ClaudeSessionID  string     `json:"-"`
	ClaudeSyncError  string     `json:"-"`
	ProcessID        *int       `json:"process_id,omitempty"`
	ExitCode         *int       `json:"exit_code,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
	ExitedAt         *time.Time `json:"exited_at,omitempty"`
}

type AgentState struct {
	SessionID        string `json:"session_id"`
	Mode             Mode   `json:"mode"`
	State            State  `json:"state"`
	ProcessID        *int   `json:"process_id,omitempty"`
	WorkingDirectory string `json:"working_directory"`
	ExitCode         *int   `json:"exit_code,omitempty"`
}

type CommandRecord struct {
	RequestID   string
	CommandType string
	SessionID   string
	Status      string
	Result      json.RawMessage
}
