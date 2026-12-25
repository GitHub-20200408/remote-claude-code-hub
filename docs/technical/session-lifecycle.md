# Session Lifecycle

## Create

1. A client posts `host_id`, `name`, and `workspace_id` to `/api/v1/sessions`; arbitrary `working_directory` input is rejected.
2. Control Plane validates Workspace ownership and validation status, resolves its canonical path, and verifies that the Host is online. An optional `Idempotency-Key` returns the existing Session on retry.
3. Control Plane generates `session_id` and a command `request_id`, then persists `creating` with the Workspace canonical path before dispatch.
4. Runtime Agent validates the fixed `claude` logical command, environment restrictions, Session limit, and the Workspace path against its own canonical-path, permission, symlink, sensitive-path, and allow-list checks.
5. Agent checks its persistent command record and existing Session before starting anything. Duplicate requests return the saved accepted result.
6. Agent generates and persists the initial Claude UUID and `mode=terminal` with the Session before process startup. Process Manager starts the administrator-configured executable with `--session-id <uuid>`; arbitrary client arguments are rejected. Administrator args that override session identity, resume behavior, or structured I/O (`--session-id`, `--resume`, `--continue`, `--fork-session`, `-p/--print`, and input/output format options) are rejected at startup. The stored UUID represents the currently active Claude conversation and can change when the user resumes another conversation inside Claude Code.
7. Agent persists `running`, saves the accepted command result, returns `session.create.accepted`, and emits `session.started` with the process ID and mode.
8. Control Plane verifies Host ownership and updates the business Session to `running`.

Failures before process startup become `failed`. A transport failure after dispatch becomes `failed` during creation or `unknown` during stop; it is never treated as proof of remote termination.

## Parallel Sessions

Each Session has an independent process-map entry, working directory, exit notification, and state record. Stopping one Session does not signal another. The configured `max_sessions` limits active local Sessions; excess requests return `RESOURCE_LIMIT_EXCEEDED`.

## Stop

Control Plane persists `stopping` and sends `session.stop`. The Agent persists the same state, signals only the target Terminal tmux Session or Chat process group, waits for its done notification with the request context, persists `stopped`, and returns `session.stopped`. A forced kill is used if interruption fails or the grace period expires.

Repeated stop requests return the saved result. Terminal states are safe to stop again through the HTTP API.

## Restart

A stopped, exited, or failed Session can be reopened through `POST /api/v1/sessions/{id}/restart`. Control Plane first revalidates the Workspace through the Agent, then resets the old process and exit fields, closes existing Browser attachments, and sends `session.restart` with the request ID. The Agent revalidates the stored working directory and safely inspects Claude history before starting a replacement. Existing conversations start with `--resume <uuid>`; UUIDs without user/assistant conversation records start with `--session-id <uuid>`. Inspection failure starts no process. On success, the Agent saves the accepted command result and emits `session.started` with the new process ID.

Restart resumes the same Claude task in a new process and the persisted mode. It never generates a replacement UUID or uses `--fork-session`. Terminal creates a fresh stream with sequence zero; Chat keeps its Control Plane ChatEvent history and sequence. Agent restart does not automatically resume Chat: an active Chat record becomes `failed` and requires this explicit Restart/Resume operation.

## Terminal/Chat mode switching

`POST /api/v1/sessions/{id}/switch-mode` accepts `terminal` or `chat` and supports `Idempotency-Key`. Control Plane and Agent revalidate Workspace ownership/path, close both Browser attachment types, and serialize switching with Create/Stop/Restart/Delete/Attach. Same-mode requests are idempotent.

For a real switch, the Agent checks whether the active UUID has persisted conversation records before stopping anything. It then stops the old mode and waits for confirmed exit before starting the target. Existing history uses `claude --resume <uuid>`; an empty conversation uses `claude --session-id <uuid>`, preserving the same UUID without parsing error text. Terminal runs in tmux; Chat runs as a direct CLI NDJSON subprocess. There is never a second concurrent process for the same Hub Session. An inspection or uncertain old-process stop failure preserves the old mode without starting a target; a target-process start failure persists the target mode as `failed` and does not silently restart the old mode.

Terminal attach can recover an `unknown` tmux Session. Chat attach only validates an already running Chat process. `chat.stop` is Stop generating, not this Session lifecycle Stop.

## Delete

`DELETE /api/v1/sessions/{id}` accepts any Session state. The optional `delete_history=true` query also removes the bound Claude UUID history; omitted or false preserves it. Control Plane requires an online Host and waits for `session.deleted` before removing its business record. If the remote process is active, the Agent stops the Terminal tmux Session or Chat process and waits for cleanup before deletion. A missing process is treated as already cleaned. Control Plane Session deletion cascades to its ChatEvents.

For history deletion, the Agent validates the canonical stored UUID and removes only project JSONL records carrying that `sessionId`; every present `cwd` field must match the Session working directory, while metadata-only records such as `type=mode` may omit `cwd`. It also removes shared `history.jsonl` entries matching both that UUID and project. Missing files or already absent entries are successful. The project directory, other UUIDs, working directory, `.claude.json`, backups, settings, and caches are never removed. Symlinks, non-regular files, conflicting metadata, and shared-file changes during cleanup fail closed.

The Agent removes the local Session row and stores the delete command result, including `history_deleted`, in one transaction only after requested history cleanup succeeds. Its `command_records` tombstone remains so the same request ID can replay `session.deleted` after the Session row is gone. Control Plane also returns 204 when the Session is already absent. If the Host is offline or the Agent fails, the Control Plane record is preserved. If cleanup fails after stopping the process, the Agent records and emits `stopped`, retains the Session, and allows the same deletion to be retried.

The history root follows `CLAUDE_CONFIG_DIR`, then the configured `HOME/.claude`, then the Agent's effective home directory. Explicit `CLAUDE_CONFIG_DIR` and `HOME` overrides must be absolute so every Session resolves the same root.

Shared history uses same-directory atomic replacement and change detection. V1 does not claim a complete cross-process write lock with external Claude processes that are outside Hub control.

## Host metadata deletion

`DELETE /api/v1/hosts/{host_id}` is distinct from Session deletion and never contacts the Runtime Agent. The Host must be offline and have no active Agent connection; otherwise the request fails with `409 HOST_ONLINE`. Stop the Runtime Agent first, because a reconnect registers the same Host again.

If the Host owns Sessions or Workspaces, an unconfirmed request returns `409 HOST_DELETE_CONFIRMATION_REQUIRED` with Session, Workspace, and ChatEvent counts. `?confirm=true` deletes Sessions, Workspaces, and the Host in one Control Plane transaction; Session deletion cascades to Hub ChatEvents. Missing Hosts and repeated deletes return 204.

This operation removes only Hub metadata. It does not stop remote processes or tmux Sessions and does not remove Runtime Agent records, working directories, or Claude JSONL/history. A Host marked offline may still have remote processes, so a running Session count in the confirmation dialog is a warning to inspect the remote host, not proof of process state.

## Chat commands and file checkpoints

Chat starts with `--replay-user-messages` and `CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING=true`. Runtime assigns the UUID written to each user frame, so Hub user messages can identify official file checkpoints without scanning Claude's private transcript files. The replayed text acknowledgement does not create a second Hub user event.

Model and usage commands use correlated control requests and do not create an in-flight model turn. File restoration requires an idle Chat process, a canonical user UUID, and explicit confirmation. Runtime marks restoration in progress before returning acceptance, rejects new turns and concurrent rewinds, performs dry-run followed by actual restoration, then releases the guard. Stop/Restart/SwitchMode retain their existing lifecycle serialization; process exit settles pending controls without starting a replacement or retrying side effects.

The file checkpoint API does not rewind conversation context and does not cover arbitrary Bash changes or most Subagent edits. Control Plane appends `command_result` to the same event stream and preserves sequence and Claude UUID. A repeated completed client command ID receives its cached outcome without a second restoration. Browser disconnect makes pending outcomes unknown and never triggers automatic resubmission.

## Unexpected exit

Process Wait records the real exit code. Unless the Session is intentionally stopping, Agent persists `exited` and emits `session.exited`. Control Plane records the process ID, exit code, and exit timestamp.

## Reconnect reconciliation

After every accepted registration, Agent sends `session.list.result` containing all local Sessions. Control Plane updates matching Host-owned records. Active Control Plane records absent from the Agent report become `unknown`, not `stopped`.

Agent restart normalizes active local records by mode. Terminal records become `unknown`; a Terminal attach rediscovers the named tmux Session, restores pane monitoring, persists `running`, and emits `session.started`. If the tmux Session no longer exists, attach fails without fabricating a running state. Active Chat records become `failed` because direct subprocess handles cannot be recovered; only explicit Resume starts one replacement Chat process. Control Plane ChatEvent replay remains available after either path.

## Out of scope

Production tmux lifecycle, structured Chat, Terminal/Chat switching, bounded replay, resize, restart reattachment, Stop generating, and Workspace allow-list enforcement are implemented. Full user identity, per-user Session ownership, production TLS hardening, and deployment remain Phase 7 work.
