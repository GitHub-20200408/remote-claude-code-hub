ALTER TABLE sessions ADD COLUMN mode TEXT NOT NULL DEFAULT 'terminal' CHECK (mode IN ('terminal', 'chat'));
