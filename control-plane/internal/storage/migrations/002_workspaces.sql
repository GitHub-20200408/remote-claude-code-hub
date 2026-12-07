CREATE TABLE workspaces (
    id TEXT PRIMARY KEY,
    host_id TEXT NOT NULL REFERENCES hosts(id),
    name TEXT NOT NULL,
    path TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    last_validated_at TEXT,
    last_validation_error TEXT,
    UNIQUE(host_id, path)
);

CREATE INDEX idx_workspaces_host_id ON workspaces(host_id);
CREATE INDEX idx_sessions_workspace_id ON sessions(workspace_id);
