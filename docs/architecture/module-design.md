# Module Design

## Frontend

The frontend uses feature-based boundaries. Shared application code, components, services, stores, types, utilities, and styles are separated from feature directories for auth, hosts, workspaces, sessions, and chat.

Phase 0 includes only the application entry, minimal page, global styling, PWA setup, and a rendering test. Feature directories are placeholders and contain no business implementation. Frontend code will depend only on Control Plane APIs and public protocol definitions.

## Control Plane

Control Plane is a Go modular monolith with module path `github.com/remote-claude-code-hub/control-plane`.

- `cmd/server`: process composition, signals, HTTP startup, and graceful shutdown.
- `internal/config`: strict YAML loading, development defaults, and validation.
- `internal/api`: public HTTP routing; currently `/health` and `/api/v1/health`.
- `internal/api/handler`: HTTP response handlers.
- `pkg/logger`: structured JSON logging.

Empty module directories reserve the V1 boundaries for auth, host, agent, session, workspace, terminal, event, audit, WebSocket, and storage. Their presence does not imply implementation. Agent business logic and WebSocket transport infrastructure must remain separate.

## Runtime Agent

Runtime Agent is an independent Go module with module path `github.com/remote-claude-code-hub/runtime-agent`.

- `cmd/agent`: process composition and signal handling.
- `internal/config`: strict YAML loading and validation, including WSS-only Control Plane URLs.
- `internal/agent`: lifecycle orchestration and transport error propagation.
- `internal/connection`: transport contract consumed by lifecycle code.
- `pkg/logger`: structured JSON logging.

Session, process, PTY, terminal, workspace, heartbeat, and storage directories are reserved for later phases. Session management will not handle WebSocket details, and PTY code will not access Control Plane storage.

## Protocol

`protocol/` contains JSON Schema Draft 2020-12 definitions, examples, and negative fixtures. Phase 0 defines the common envelope, stable errors, Agent registration, and Agent heartbeat.

Schemas use relative `$id` values and `$ref` references without importing Go or TypeScript code. The Node.js validation script is development tooling only and does not make the protocol language-dependent.

## Dependency rules

```text
Frontend -> Control Plane public API / Protocol
Control Plane business modules -> Protocol
Runtime Agent business modules -> Protocol
Runtime Agent lifecycle -> connection.Manager interface
```

No dependency from Control Plane to Runtime Agent internals, from Runtime Agent to Control Plane storage, or from Frontend to Runtime Agent is allowed.
