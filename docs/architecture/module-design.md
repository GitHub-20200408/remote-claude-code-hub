# Module Design

## Frontend

The frontend retains its React/TypeScript/Vite and PWA foundation. Feature directories remain placeholders; Phase 2 does not add business UI.

## Control Plane

Control Plane module path: `github.com/remote-claude-code-hub/control-plane`.

- `cmd/server`: composition root for config, SQLite, Host/Session managers, Agent service, HTTP server, and shutdown.
- `internal/config`: strict YAML, external token file, and SQLite path configuration.
- `internal/storage`: embedded SQL migrations.
- `internal/storage/sqlite`: SQLite connection, WAL/busy/foreign-key configuration, and migration runner.
- `internal/host`: persistent Host records and per-connection generation tracking.
- `internal/session`: business Session model, persistent store, API lifecycle, command gateway, and reconnect reconciliation.
- `internal/agent`: Bearer authentication, registration, heartbeat, request/response correlation, command routing, and Session event dispatch.
- `internal/websocket`: bounded WebSocket reads and synchronized writes.
- `internal/api`: health, Host, and Session routes; handlers contain HTTP translation only.

The Session Manager defines its Agent gateway interface. The Agent Service implements it, avoiding a reverse business dependency. Agent-originated state updates include `host_id` ownership checks.

## Runtime Agent

Runtime Agent module path: `github.com/remote-claude-code-hub/runtime-agent`.

- `cmd/agent`: composition root for config, local SQLite, process/Session managers, WSS transport, and shutdown.
- `internal/storage`: independent migrations, SQLite setup, and restart-state normalization.
- `internal/session`: local Session store, persistent command records, lifecycle orchestration, idempotency, Session limits, and state events.
- `internal/process`: controlled executable startup, per-Session process registry, stop signaling, exit status, and done notification.
- `internal/connection`: WSS lifecycle, registration reconciliation, heartbeat, command dispatch, and event sink implementation.
- `internal/agent`: process-level lifecycle and transport shutdown.

The Session Manager depends on Process Manager and an Event Sink interface, not Gorilla WebSocket. The Connection Manager depends on a Session interface and serializes all socket writes. Commands execute independently of heartbeat reads; per-Session command serialization prevents duplicate process startup.

## Terminal PoC

The independent `poc/terminal` Go module defines `Backend` and `Session` interfaces. The `direct-pty` and `tmux` packages implement those interfaces and pass the same Linux scenarios. Neither package is imported by the production Runtime Agent or Session Manager. ADR-013 selects tmux; Phase 4 production integration must preserve this interface boundary.

## Protocol

Fourteen JSON Schema Draft 2020-12 definitions cover Envelope, errors, registration, heartbeat, and Session lifecycle. The protocol remains independent of Go and TypeScript.

## Dependency rules

```text
Control Plane HTTP handlers -> Session Manager -> Agent Gateway interface
Control Plane Agent service -> Session Manager events / Host Manager
Runtime Agent Connection Manager -> Session Manager interface
Runtime Agent Session Manager -> Process Manager / local Store / Event Sink interface
```

Neither service imports the other service's internal packages. Agent storage and Control Plane storage never share a database.
