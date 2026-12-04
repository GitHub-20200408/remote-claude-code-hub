# Remote Claude Code Hub

Remote Claude Code Hub is a Web/PWA platform for managing Claude Code sessions on remote Linux hosts. This repository currently contains the **Phase 1 communication foundation**, not the complete V1 product.

The authoritative product and implementation baseline is [`docs/REMOTE_CLAUDE_CODE_HUB_V1.md`](docs/REMOTE_CLAUDE_CODE_HUB_V1.md).

## Architecture

- **Frontend:** React, TypeScript, Vite, PWA, and xterm.js dependency.
- **Control Plane:** independent Go module, health and Host-status APIs, Bearer-authenticated Agent WebSocket endpoint, registration, heartbeat, and in-memory online state.
- **Runtime Agent:** independent Go module with WSS connection, registration, heartbeat acknowledgements, read timeouts, and exponential-backoff reconnect with jitter.
- **Protocol:** language-neutral JSON Schema definitions and validation fixtures.

The browser connects only to the Control Plane. Runtime Agents actively connect to the Control Plane over WSS; direct browser-to-Agent access and Agent access to Control Plane storage are not permitted.

## Repository layout

```text
remote-claude-code-hub/
├── frontend/          # Web/PWA application
├── control-plane/     # Control Plane Go module
├── runtime-agent/     # Runtime Agent Go module
├── protocol/          # JSON Schema and protocol fixtures
├── deploy/            # Deployment assets for later phases
├── scripts/           # Repository development scripts
├── docs/              # Product and architecture documentation
└── .github/workflows/ # Continuous integration
```

## Prerequisites

- Node.js 22.12 or newer and npm
- Go 1.23 or newer
- GNU Make

## Install dependencies

```sh
npm install
npm --prefix frontend install
go -C control-plane mod download
go -C runtime-agent mod download
```

## Development commands

```sh
make dev    # Start frontend, Control Plane, and Runtime Agent
make build  # Build the frontend and compile both Go modules
make test   # Run frontend, Go, and Protocol tests
make lint   # Run ESLint, go vet, and Protocol validation
make clean  # Remove generated frontend and binary output directories
```

The equivalent `npm run dev|build|test|lint|clean` commands are available when Make is not installed.

The frontend uses Vite's default port (`5173`). The Control Plane listens on `:8080` by default and exposes:

```text
GET /health
GET /api/v1/health
GET /api/v1/hosts
GET /api/v1/hosts/{host_id}
GET /ws/agent             # Agent WebSocket upgrade, Bearer authentication required
```

Without local YAML configuration, the Runtime Agent remains idle and the Control Plane health endpoints remain available, but Agent authentication is disabled. Configure both services to enable the Phase 1 connection flow.

## Configuration

Example files are provided at:

- `frontend/.env.example`
- `control-plane/configs/config.example.yaml`
- `runtime-agent/configs/config.example.yaml`

The Go services use defaults when `-config` is omitted. To supply local YAML files:

```sh
go -C control-plane run ./cmd/server -config configs/config.yaml
go -C runtime-agent run ./cmd/agent -config configs/config.yaml
```

Phase 1 uses a bootstrap Bearer token loaded from `agent_auth.token_file` on the Control Plane and `security.token_file` on the Runtime Agent. The files must contain the same token. The token is sent only in the WebSocket HTTP `Authorization` header, never in the JSON payload. Production Agent URLs must use `wss://`; TLS termination can be provided by the deployment proxy.

Local configuration, token files under `data/`, and environment files are ignored by Git. Never commit credentials or Agent tokens.

## Protocol validation

```sh
npm run test:protocol
```

The validator compiles all six Phase 1 schemas, accepts every valid example, and rejects negative fixtures. JSON Schema remains the protocol source of truth. See [Agent Protocol](docs/technical/agent-protocol.md) for the connection sequence and timeout rules.

## Documentation

- [Architecture overview](docs/architecture/overview.md)
- [Module design](docs/architecture/module-design.md)
- [Architecture decisions](docs/architecture/architecture-decisions.md)
- [Open questions](docs/architecture/open-questions.md)
- [Agent protocol](docs/technical/agent-protocol.md)

## Current phase and next step

Phase 1 provides authenticated Agent connection, registration, heartbeat, reconnect, and Host online/offline status. Host state is currently in memory; persistence and business lifecycle management are intentionally deferred.

Phase 2 will add Host and Session models, SQLite persistence, Session create/stop commands, process and Session managers, idempotency, and post-reconnect Session reconciliation. Workspace, PTY, Terminal, and Chat workflows remain outside the current implementation.
