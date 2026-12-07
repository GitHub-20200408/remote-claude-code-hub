# Session Lifecycle

## Create

1. A client posts `host_id`, `name`, and `workspace_id` to `/api/v1/sessions`; arbitrary `working_directory` input is rejected.
2. Control Plane validates Workspace ownership and validation status, resolves its canonical path, and verifies that the Host is online. An optional `Idempotency-Key` returns the existing Session on retry.
3. Control Plane generates `session_id` and a command `request_id`, then persists `creating` with the Workspace canonical path before dispatch.
4. Runtime Agent validates the fixed `claude` logical command, environment restrictions, Session limit, and the Workspace path against its own canonical-path, permission, symlink, sensitive-path, and allow-list checks.
5. Agent checks its persistent command record and existing Session before starting anything. Duplicate requests return the saved accepted result.
6. Agent generates and persists the initial Claude UUID with the Session before process startup. Process Manager starts the administrator-configured executable with `--session-id <uuid>`; arbitrary client arguments are rejected. Administrator args that override session identity or resume behavior (`--session-id`, `--resume`, `--continue`, and `--fork-session`) are rejected at startup. The stored UUID represents the currently active Claude conversation and can change when the user resumes another conversation inside Claude Code.
7. Agent persists `running`, saves the accepted command result, returns `session.create.accepted`, and emits `session.started` with the process ID.
8. Control Plane verifies Host ownership and updates the business Session to `running`.

Failures before process startup become `failed`. A transport failure after dispatch becomes `failed` during creation or `unknown` during stop; it is never treated as proof of remote termination.

## Parallel Sessions

Each Session has an independent process-map entry, working directory, exit notification, and state record. Stopping one Session does not signal another. The configured `max_sessions` limits active local Sessions; excess requests return `RESOURCE_LIMIT_EXCEEDED`.

## Stop

Control Plane persists `stopping` and sends `session.stop`. The Agent persists the same state, signals only the target process, waits for its done notification with the request context, persists `stopped`, and returns `session.stopped`. A forced kill is used if interruption fails or the grace period expires.

Repeated stop requests return the saved result. Terminal states are safe to stop again through the HTTP API.

## Restart

A stopped, exited, or failed Session can be reopened through `POST /api/v1/sessions/{id}/restart`. Control Plane first revalidates the Workspace through the Agent, then resets the old process and exit fields, closes existing Browser attachments, and sends `session.restart` with the request ID. The Agent revalidates the stored working directory before starting a replacement, closes the old Terminal stream, and starts `claude --resume <uuid>` with the Session's last confirmed active Claude UUID. Validation failure starts no process and does not reset the Session to `running`. On success, the Agent saves the accepted command result and emits `session.started` with the new process ID.

Restart resumes the same Claude task in a new process and Terminal stream. It never generates a replacement UUID or uses `--fork-session`. It does not reconstruct terminal output that was destroyed by Stop. The Browser creates a fresh connection with sequence zero, and the new Agent stream starts at sequence 1 with `reset=true`.

## Delete

`DELETE /api/v1/sessions/{id}` accepts any Session state. The optional `delete_history=true` query also removes the bound Claude UUID history; omitted or false preserves it. Control Plane requires an online Host and waits for `session.deleted` before removing its business record. If the remote process is active, the Agent stops it and waits for the named tmux Session to disappear before deletion. A missing process or tmux Session is treated as already cleaned.

For history deletion, the Agent validates the canonical stored UUID and removes only project JSONL records carrying that `sessionId`; every present `cwd` field must match the Session working directory, while metadata-only records such as `type=mode` may omit `cwd`. It also removes shared `history.jsonl` entries matching both that UUID and project. Missing files or already absent entries are successful. The project directory, other UUIDs, working directory, `.claude.json`, backups, settings, and caches are never removed. Symlinks, non-regular files, conflicting metadata, and shared-file changes during cleanup fail closed.

The Agent removes the local Session row and stores the delete command result, including `history_deleted`, in one transaction only after requested history cleanup succeeds. Its `command_records` tombstone remains so the same request ID can replay `session.deleted` after the Session row is gone. Control Plane also returns 204 when the Session is already absent. If the Host is offline or the Agent fails, the Control Plane record is preserved. If cleanup fails after stopping the process, the Agent records and emits `stopped`, retains the Session, and allows the same deletion to be retried.

The history root follows `CLAUDE_CONFIG_DIR`, then the configured `HOME/.claude`, then the Agent's effective home directory. Explicit `CLAUDE_CONFIG_DIR` and `HOME` overrides must be absolute so every Session resolves the same root.

Shared history uses same-directory atomic replacement and change detection. V1 does not claim a complete cross-process write lock with external Claude processes that are outside Hub control.

## Unexpected exit

Process Wait records the real exit code. Unless the Session is intentionally stopping, Agent persists `exited` and emits `session.exited`. Control Plane records the process ID, exit code, and exit timestamp.

## Reconnect reconciliation

After every accepted registration, Agent sends `session.list.result` containing all local Sessions. Control Plane updates matching Host-owned records. Active Control Plane records absent from the Agent report become `unknown`, not `stopped`.

Agent restart normalizes active local records to `unknown` before recovery. A Terminal attach then rediscovers the named tmux Session, restores pane monitoring, persists `running`, and emits `session.started`. If the tmux Session no longer exists, attach fails without fabricating a running state.

## Out of scope

Production tmux lifecycle, Terminal input/output, bounded replay, resize, restart reattachment, and Workspace allow-list enforcement are implemented. Full user identity and structured Chat events remain later phases.
