# Module Design

## Frontend

The frontend uses feature-based boundaries. Shared application code, components, services, stores, types, utilities, and styles are separated from feature directories for auth, hosts, workspaces, sessions, and chat.

The current frontend includes the application entry, minimal page, global styling, PWA setup, and a rendering test. Feature directories are placeholders and contain no business implementation. Frontend code will depend only on Control Plane APIs and public protocol definitions.

## Control Plane

Control Plane is a Go modular monolith with module path `github.com/remote-claude-code-hub/control-plane`.

- `cmd/server`: process composition, token loading, signals, HTTP startup, and graceful shutdown.
- `internal/config`: strict YAML loading, development defaults, validation, and external token-file loading.
- `internal/api`: public HTTP routing for health, Host status, and Agent WebSocket upgrade.
- `internal/api/handler`: health and read-only Host response handlers.
- `internal/agent`: Agent authentication, protocol validation, registration, heartbeat, and error responses.
- `internal/host`: concurrency-safe in-memory Host state and per-connection ownership.
- `internal/websocket`: bounded WebSocket reads, synchronized writes, upgrade, and close infrastructure.
- `pkg/logger`: structured JSON logging without credentials.

Agent business logic and WebSocket transport infrastructure remain separate. Empty Session, Workspace, Terminal, Event, Audit, and storage directories reserve later V1 boundaries without implying implementation.

## Runtime Agent

Runtime Agent is an independent Go module with module path `github.com/remote-claude-code-hub/runtime-agent`.

- `cmd/agent`: process composition, host metadata collection, token loading, and signal handling.
- `internal/config`: strict YAML loading, WSS-only URLs, required token-file validation, and token loading.
- `internal/agent`: lifecycle orchestration and transport error propagation.
- `internal/connection`: transport contract, WSS manager, protocol messages, heartbeat loop, and reconnect backoff.
- `pkg/logger`: structured JSON logging without credentials.

The connection manager owns one active logical connection. It writes registration and heartbeat messages with deadlines, reads acknowledgements with a three-heartbeat timeout, and serializes writes. Reconnect uses exponential backoff with jitter and resets after accepted registration.

Session, process, PTY, terminal, workspace, heartbeat-monitor, and storage directories are reserved for later phases. Session management will not handle WebSocket details, and PTY code will not access Control Plane storage.

## Protocol

`protocol/` contains JSON Schema Draft 2020-12 definitions, examples, and negative fixtures. Phase 1 defines the common envelope, stable errors, Agent registration and acknowledgement, and Agent heartbeat and acknowledgement.

Schemas use relative `$id` values and `$ref` references without importing Go or TypeScript code. The Node.js validation script is development tooling only and does not make the protocol language-dependent.

## Dependency rules

```text
Frontend -> Control Plane public API / Protocol
Control Plane Agent service -> Host Manager / WebSocket infrastructure / Protocol
Runtime Agent lifecycle -> connection.Manager interface
Runtime Agent business modules -> Protocol
```

No dependency from Control Plane to Runtime Agent internals, from Runtime Agent to Control Plane storage, or from Frontend to Runtime Agent is allowed.
