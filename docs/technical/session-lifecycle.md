# Session Lifecycle

## Create

1. A client posts `host_id`, `name`, optional `workspace_id`, and `working_directory` to `/api/v1/sessions`.
2. Control Plane validates that the Host exists and is online. An optional `Idempotency-Key` returns the existing Session on retry.
3. Control Plane generates `session_id` and a command `request_id`, then persists `creating` before dispatch.
4. Runtime Agent validates the fixed `claude` logical command, working directory, environment restrictions, and Session limit.
5. Agent checks its persistent command record and existing Session before starting anything. Duplicate requests return the saved accepted result.
6. Process Manager starts the administrator-configured executable directly with structured arguments, without a Shell.
7. Agent persists `running`, saves the accepted command result, returns `session.create.accepted`, and emits `session.started` with the process ID.
8. Control Plane verifies Host ownership and updates the business Session to `running`.

Failures before process startup become `failed`. A transport failure after dispatch becomes `failed` during creation or `unknown` during stop; it is never treated as proof of remote termination.

## Parallel Sessions

Each Session has an independent process-map entry, working directory, exit notification, and state record. Stopping one Session does not signal another. The configured `max_sessions` limits active local Sessions; excess requests return `RESOURCE_LIMIT_EXCEEDED`.

## Stop

Control Plane persists `stopping` and sends `session.stop`. The Agent persists the same state, signals only the target process, waits for its done notification with the request context, persists `stopped`, and returns `session.stopped`. A forced kill is used if interruption fails or the grace period expires.

Repeated stop requests return the saved result. Terminal states are safe to stop again through the HTTP API.

## Unexpected exit

Process Wait records the real exit code. Unless the Session is intentionally stopping, Agent persists `exited` and emits `session.exited`. Control Plane records the process ID, exit code, and exit timestamp.

## Reconnect reconciliation

After every accepted registration, Agent sends `session.list.result` containing all local Sessions. Control Plane updates matching Host-owned records. Active Control Plane records absent from the Agent report become `unknown`, not `stopped`.

Agent restart also normalizes active local records to `unknown`. This is deliberately conservative: ordinary child processes may still exist, but the production Agent cannot safely claim control before Phase 4 integrates the tmux reattachment mechanism selected by ADR-013.

## Out of scope

Direct-PTY and tmux PoCs and the ADR-013 selection are complete. Production tmux integration, terminal input/output transport, bounded output handling, Workspace allow-list enforcement, and structured Chat events remain later phases.
