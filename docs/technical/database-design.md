# Database Design

## Principles

Both services use SQLite with one configured connection per process, foreign keys, a five-second busy timeout, and WAL journaling. SQL migrations are embedded in the binaries and applied transactionally in filename order. Migration versions are recorded in `schema_migrations`.

The Control Plane and Runtime Agent databases are physically independent. No cross-database queries or shared ORM structures exist. Time values are stored as UTC RFC3339Nano text.

## Control Plane

### hosts

Stores the stable Agent/Host identity, hostname, OS, architecture, Agent version, online status, last heartbeat, and original registration time. `agent_id` is unique. Opening the database marks previously online Hosts offline until their Agents reconnect.

### workspaces

Stores Workspace ID, Host ownership, display name, Agent-resolved canonical path, validation timestamp/error, and timestamps. `(host_id, path)` is unique. `last_used_at` is derived from associated Sessions rather than stored redundantly. A Workspace referenced by any Session cannot be deleted; deletion never modifies the remote directory.

### sessions

Stores Control Plane-generated Session ID, HTTP request ID, Host, optional Workspace reference, name, state, working directory, process ID, exit code, and timestamps. New Sessions require a validated Workspace. `request_id` is unique for HTTP idempotency. Indexes cover Host, state, and Workspace queries.

Control Plane stores business ownership and lifecycle state. It does not assume that a Host disconnect means the remote process stopped.

## Runtime Agent

### sessions

Stores the Control Plane-generated Session ID, optional Workspace ID, local state, canonical working directory, process ID, exit code, and timestamps. On Agent startup, `creating`, `running`, and `stopping` records become `unknown`; a subsequent tmux Terminal attach can restore process monitoring and `running` state.

### command_records

Stores `request_id`, command type, Session ID, status, and serialized result. A unique request ID makes create and stop retries safe across Agent restarts. Repeating an accepted create returns the stored result without starting a second process.

## Deferred schema work

User ownership, Agent credential persistence/revocation, audit logs, and terminal history are added in their respective phases rather than creating unused tables now.
