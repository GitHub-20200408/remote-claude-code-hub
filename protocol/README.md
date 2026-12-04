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
- `session.exited`.
- `session.list` / `session.list.result`.

The create schema fixes `command` to `claude`; arbitrary Shell commands are outside the protocol. Session IDs originate at the Control Plane. Agents persist command results by `request_id` and report local Session state in `session.list.result` after every registration.

Examples are in `examples/`; negative fixtures are in `tests/invalid/`. Run `npm run test:protocol` from the repository root. Phase 2 validates fourteen schemas, fourteen valid examples, and four invalid fixtures.

Workspace and binary Terminal messages remain deferred to their planned phases.
