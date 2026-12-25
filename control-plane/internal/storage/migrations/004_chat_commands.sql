CREATE TABLE chat_events_with_command_results (
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    sequence INTEGER NOT NULL CHECK (sequence > 0),
    event_id TEXT NOT NULL UNIQUE,
    type TEXT NOT NULL CHECK (type IN ('user_message', 'assistant_message', 'tool_call', 'tool_result', 'status_change', 'error', 'completed', 'command_result')),
    payload TEXT NOT NULL,
    timestamp TEXT NOT NULL,
    PRIMARY KEY (session_id, sequence)
);

INSERT INTO chat_events_with_command_results (session_id, sequence, event_id, type, payload, timestamp)
SELECT session_id, sequence, event_id, type, payload, timestamp FROM chat_events;

DROP TABLE chat_events;
ALTER TABLE chat_events_with_command_results RENAME TO chat_events;

CREATE INDEX idx_chat_events_session_sequence ON chat_events(session_id, sequence);
