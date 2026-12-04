# Protocol

The language-neutral protocol boundary uses JSON Schema Draft 2020-12 as its authoritative message definitions. Go and TypeScript types must not replace these schemas.

## Current scope

- `common/envelope.schema.json`: shared control-message envelope.
- `common/error.schema.json`: stable error codes and payload.
- `agent/register.schema.json`: Linux Runtime Agent registration.
- `agent/registered.schema.json`: accepted registration and heartbeat interval.
- `agent/heartbeat.schema.json`: heartbeat identity and optional resource metrics.
- `agent/heartbeat-ack.schema.json`: heartbeat acknowledgement.

Examples are in `examples/`; negative fixtures are in `tests/invalid/`. Run validation from the repository root with `npm run test:protocol`.

Phase 1 implements these messages over an authenticated WSS connection. Authentication uses the HTTP `Authorization: Bearer` header during upgrade and is not part of the JSON payload. Command, Session, Workspace, and binary Terminal messages remain deferred to their planned phases.
