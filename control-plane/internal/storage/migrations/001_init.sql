CREATE TABLE hosts (
    id TEXT PRIMARY KEY,
    agent_id TEXT NOT NULL UNIQUE,
    hostname TEXT NOT NULL,
    os TEXT NOT NULL,
    architecture TEXT NOT NULL,
    agent_version TEXT NOT NULL,
    status TEXT NOT NULL,
    last_seen_at TEXT NOT NULL,
    registered_at TEXT NOT NULL
);

CREATE TABLE sessions (
    id TEXT PRIMARY KEY,
    request_id TEXT NOT NULL UNIQUE,
    host_id TEXT NOT NULL REFERENCES hosts(id),
    workspace_id TEXT,
    name TEXT NOT NULL,
    state TEXT NOT NULL,
    working_directory TEXT NOT NULL,
    process_id INTEGER,
    exit_code INTEGER,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    exited_at TEXT
);

CREATE INDEX idx_sessions_host_id ON sessions(host_id);
CREATE INDEX idx_sessions_state ON sessions(state);
UPDATE hosts SET status = 'offline';
