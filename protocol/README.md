# Protocol

The protocol uses JSON Schema Draft 2020-12 as its authoritative, language-neutral definition. Go and TypeScript types must not replace these schemas.

## Current scope

Common and Agent connection messages:

- Envelope and stable errors.
- `agent.register` / `agent.registered`.
- `agent.heartbeat` / `agent.heartbeat.ack`.

Session lifecycle messages:

- `session.create` / `session.create.accepted` / `session.started`.
- `session.stop` / `session.stopped`.
- `session.restart` / `session.restart.accepted`, followed by `session.started`.
- `session.delete` / `session.deleted`.
- `session.exited`.
- `session.list` / `session.list.result`.

Terminal messages:

- `terminal.attach` / `terminal.attached`.
- `terminal.resize` and `terminal.detach`.
- `terminal.input` and `terminal.output` as WebSocket Binary Frames.

Workspace messages:

- `workspace.validate` / `workspace.validate.result`.
- `workspace.list` / `workspace.list.result`, exposing configured allow-list roots rather than browsing directories.

The create schema fixes `command` to `claude`; arbitrary Shell commands are outside the protocol. Session IDs originate at the Control Plane. Each Runtime Session binds the currently active Claude UUID: creation uses `--session-id`, later restarts use `--resume`, and a `/resume` switch updates that binding. Agents persist command results by `request_id` and report local Session state in `session.list.result` after every registration. Terminal output uses independent monotonic sequences and bounded replay; [Binary Frame v1](terminal/binary-frame.md) defines the authoritative byte layout, limits, backpressure, reset, and compatibility rules.

Examples are in `examples/`; negative fixtures are in `tests/invalid/`. Run `npm run test:protocol` from the repository root. The current connection, Session, Terminal, and Workspace scope validates twenty-six schemas, twenty-six valid examples, and seven invalid fixtures. Restart and delete commands reuse persistent `request_id` records for idempotent Agent retries, including deletion after the local Session row has been removed. `session.delete` carries `delete_history`; `session.deleted` reports whether the bound Claude UUID history was removed. Workspace validation returns the Agent-resolved canonical path; validation failures use `WORKSPACE_NOT_FOUND` or `WORKSPACE_ACCESS_DENIED`.
