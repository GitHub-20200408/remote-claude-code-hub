package session

import "github.com/remote-claude-code-hub/runtime-agent/internal/chat"

type Mode string

const (
	ModeTerminal Mode = "terminal"
	ModeChat     Mode = "chat"
)

type SwitchModePayload struct {
	SessionID string `json:"session_id"`
	Mode      Mode   `json:"mode"`
}

type SwitchModeAccepted struct {
	SessionID string `json:"session_id"`
	Accepted  bool   `json:"accepted"`
	Mode      Mode   `json:"mode"`
	State     State  `json:"state"`
	ProcessID *int   `json:"process_id"`
}

type ChatAttachPayload struct {
	SessionID string `json:"session_id"`
}

type ChatAttached struct {
	SessionID      string `json:"session_id"`
	Reset          bool   `json:"reset"`
	LatestSequence uint64 `json:"latest_sequence"`
}

type ChatSendPayload struct {
	SessionID       string `json:"session_id"`
	ClientMessageID string `json:"client_message_id"`
	Text            string `json:"text"`
}

type ChatSendAccepted struct {
	SessionID       string `json:"session_id"`
	Accepted        bool   `json:"accepted"`
	ClientMessageID string `json:"client_message_id"`
}

type ChatStopPayload struct {
	SessionID string `json:"session_id"`
}

type ChatStopAccepted struct {
	SessionID string `json:"session_id"`
	Accepted  bool   `json:"accepted"`
}

type ChatCommandsListPayload struct {
	SessionID string `json:"session_id"`
}

type ChatCommandsListResult struct {
	SessionID string                   `json:"session_id"`
	Commands  []chat.CommandDescriptor `json:"commands"`
	Models    []chat.ModelDescriptor   `json:"models"`
}

type ChatCommandPayload struct {
	SessionID       string         `json:"session_id"`
	ClientCommandID string         `json:"client_command_id"`
	Name            string         `json:"name"`
	Arguments       map[string]any `json:"arguments"`
}

type ChatCommandAccepted struct {
	SessionID       string `json:"session_id"`
	Accepted        bool   `json:"accepted"`
	ClientCommandID string `json:"client_command_id"`
}
