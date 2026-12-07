package workspace

import "time"

type Workspace struct {
	ID                  string     `json:"id"`
	HostID              string     `json:"host_id"`
	Name                string     `json:"name"`
	Path                string     `json:"path"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
	LastValidatedAt     *time.Time `json:"last_validated_at,omitempty"`
	LastValidationError *string    `json:"last_validation_error,omitempty"`
	LastUsedAt          *time.Time `json:"last_used_at,omitempty"`
}

func (w Workspace) Valid() bool {
	return w.LastValidatedAt != nil && w.LastValidationError == nil
}

type CreateRequest struct {
	Name string `json:"name"`
	Path string `json:"path"`
}
