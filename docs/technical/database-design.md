# Database Design

## Principles

Both services use SQLite with one configured connection per process, foreign keys, a five-second busy timeout, and WAL journaling. SQL migrations are embedded in the binaries and applied transactionally in filename order. Migration versions are recorded in `schema_migrations`.

The Control Plane and Runtime Agent databases are physically independent. No cross-database queries or shared ORM structures exist. Time values are stored as UTC RFC3339Nano text.

## Control Plane

### hosts

Stores the stable Agent/Host identity, hostname, OS, architecture, Agent version, online status, last heartbeat, and original registration time. `agent_id` is unique. Every Control Plane startup marks previously online Hosts offline before accepting Agent connections; registration and heartbeats bring the current generation back online.

Host deletion requires both an offline database status and no active Agent connection. When associations exist, an unconfirmed request returns their Session, Workspace, and ChatEvent counts without changing data. Confirmed deletion holds the Host manager lock and uses one SQLite transaction to delete Sessions, Workspaces, then the Host. ChatEvents cascade through their Session foreign keys. Any failure rolls back the complete operation; deleting a missing Host is idempotent. No migration is required.

### workspaces

Stores Workspace ID, Host ownership, display name, Agent-resolved canonical path, validation timestamp/error, and timestamps. `(host_id, path)` is unique. `last_used_at` is derived from associated Sessions rather than stored redundantly. A Workspace referenced by any Session cannot be deleted; deletion never modifies the remote directory.

### sessions

Stores Control Plane-generated Session ID, HTTP request ID, Host, optional Workspace reference, name, `terminal/chat` mode, state, working directory, process ID, exit code, and timestamps. New Sessions require a validated Workspace and default to Terminal. `request_id` is unique for HTTP idempotency. Indexes cover Host, state, and Workspace queries.

Control Plane stores business ownership and lifecycle state. It does not assume that a Host disconnect means the remote process stopped.

### chat_events

Stores Hub-owned structured Chat events with `(session_id, sequence)` as primary key and globally unique `event_id`. Payload is JSON, and timestamps use UTC RFC3339Nano. Control Plane allocates the next per-Session sequence and commits before broadcasting. Identical duplicate IDs are idempotent; conflicting content is rejected. Replay orders by sequence after an exclusive cursor. The Session foreign key uses `ON DELETE CASCADE`; ChatEvent sequences are not reset by reconnect, mode switching, file restoration, or Agent restart.

Migration `003_chat.sql` creates the append-only event log. Migration `004_chat_commands.sql` rebuilds its type constraint to add `command_result` while copying every existing event unchanged. File restoration appends a result and never deletes or renumbers prior events. Command catalogs and pending request state are intentionally absent from this table because they describe only the current Claude process.

## Runtime Agent

### sessions

Stores the Control Plane-generated Session ID, optional Workspace ID, `terminal/chat` mode, local state, canonical working directory, process ID, exit code, and timestamps. On Agent startup, active Terminal records become `unknown` for tmux attach recovery; active Chat records become `failed` and require explicit Resume.

### command_records

Stores `request_id`, command type, Session ID, status, and serialized result. A unique request ID makes create, stop, restart, delete, and mode-switch retries safe across Agent restarts. Repeating an accepted create or switch returns the stored result without starting a second process.

## Deferred schema work

User ownership, Agent credential persistence/revocation, audit logs, and durable Terminal output history are added in their respective phases rather than creating unused tables now. Phase 6 persists structured ChatEvents in Control Plane but does not add an Agent-side offline outbound event journal.
