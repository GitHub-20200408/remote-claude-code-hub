CREATE TABLE sessions (
    id TEXT PRIMARY KEY,
    workspace_id TEXT,
    state TEXT NOT NULL,
    working_directory TEXT NOT NULL,
    claude_session_id TEXT NOT NULL,
    claude_sync_error TEXT NOT NULL DEFAULT '',
    process_id INTEGER,
    exit_code INTEGER,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    exited_at TEXT
);

CREATE TABLE command_records (
    request_id TEXT PRIMARY KEY,
    command_type TEXT NOT NULL,
    session_id TEXT NOT NULL,
    status TEXT NOT NULL,
    result TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE INDEX idx_command_records_session_id ON command_records(session_id);
