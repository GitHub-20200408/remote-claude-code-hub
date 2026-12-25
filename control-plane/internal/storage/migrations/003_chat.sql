ALTER TABLE sessions ADD COLUMN mode TEXT NOT NULL DEFAULT 'terminal' CHECK (mode IN ('terminal', 'chat'));

CREATE TABLE chat_events (
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    sequence INTEGER NOT NULL CHECK (sequence > 0),
    event_id TEXT NOT NULL UNIQUE,
    type TEXT NOT NULL CHECK (type IN ('user_message', 'assistant_message', 'tool_call', 'tool_result', 'status_change', 'error', 'completed')),
    payload TEXT NOT NULL,
    timestamp TEXT NOT NULL,
    PRIMARY KEY (session_id, sequence)
);

CREATE INDEX idx_chat_events_session_sequence ON chat_events(session_id, sequence);
