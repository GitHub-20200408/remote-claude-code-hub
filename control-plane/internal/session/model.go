package session

import "time"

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
	RequestID        string     `json:"request_id"`
	HostID           string     `json:"host_id"`
	WorkspaceID      string     `json:"workspace_id,omitempty"`
	Name             string     `json:"name"`
	State            State      `json:"state"`
	WorkingDirectory string     `json:"working_directory"`
	ProcessID        *int       `json:"process_id,omitempty"`
	ExitCode         *int       `json:"exit_code,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
	ExitedAt         *time.Time `json:"exited_at,omitempty"`
}

type AgentState struct {
	SessionID        string `json:"session_id"`
	State            State  `json:"state"`
	ProcessID        *int   `json:"process_id,omitempty"`
	WorkingDirectory string `json:"working_directory"`
	ExitCode         *int   `json:"exit_code,omitempty"`
}
