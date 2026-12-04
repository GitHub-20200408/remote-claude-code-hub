# Remote Claude Code Hub

Remote Claude Code Hub is a Web/PWA platform for managing Claude Code sessions on remote Linux hosts. This repository currently contains the **Phase 0 project foundation**, not the complete V1 product.

The authoritative product and implementation baseline is [`docs/REMOTE_CLAUDE_CODE_HUB_V1.md`](docs/REMOTE_CLAUDE_CODE_HUB_V1.md).

## Architecture

- **Frontend:** React, TypeScript, Vite, PWA, and xterm.js dependency.
- **Control Plane:** independent Go module, HTTP server, YAML configuration, structured logger, and health routes.
- **Runtime Agent:** independent Go module, YAML configuration, structured logger, lifecycle management, and a transport interface. WSS communication starts in Phase 1.
- **Protocol:** language-neutral JSON Schema definitions and validation fixtures.

The browser will connect only to the Control Plane. Runtime Agents will actively connect to the Control Plane over WSS; neither direct browser-to-Agent access nor Agent database access is permitted.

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
```

The Runtime Agent starts with local development defaults and waits for a shutdown signal. It does not open a WSS connection in Phase 0.

## Configuration

Example files are provided at:

- `frontend/.env.example`
- `control-plane/configs/config.example.yaml`
- `runtime-agent/configs/config.example.yaml`

The Go services use defaults when `-config` is omitted. To supply a local YAML file:

```sh
go -C control-plane run ./cmd/server -config configs/config.yaml
go -C runtime-agent run ./cmd/agent -config configs/config.yaml
```

Local configuration and environment files are ignored by Git. Never commit credentials or Agent tokens.

## Protocol validation

```sh
npm run test:protocol
```

The validator compiles all Phase 0 schemas, accepts every valid example, and rejects negative fixtures. JSON Schema remains the protocol source of truth.

## Documentation

- [Architecture overview](docs/architecture/overview.md)
- [Module design](docs/architecture/module-design.md)
- [Architecture decisions](docs/architecture/architecture-decisions.md)
- [Open questions](docs/architecture/open-questions.md)

## Current phase and next step

Phase 0 is limited to a runnable, testable Monorepo foundation. Phase 1 will define the remaining registration/heartbeat responses and implement authenticated Agent WSS connection, registration, heartbeat, reconnect, and connection-state management. No Host, Session, Workspace, PTY, or Chat business workflow is implemented yet.
