# Protocol

Phase 0 establishes the language-neutral protocol boundary. JSON Schema Draft 2020-12 documents in this directory are the authoritative message definitions; Go and TypeScript types must not replace them.

## Current scope

- `common/envelope.schema.json`: shared control-message envelope.
- `common/error.schema.json`: stable error codes and payload.
- `agent/register.schema.json`: Linux Runtime Agent registration.
- `agent/heartbeat.schema.json`: heartbeat identity and optional resource metrics.

Examples are in `examples/`; negative fixtures are in `tests/invalid/`. Run validation from the repository root with `npm run test:protocol`.

WSS transport, registration acknowledgements, heartbeat acknowledgements, command handling, and binary terminal frames belong to later phases.
