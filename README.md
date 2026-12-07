# Remote Claude Code Hub

Remote Claude Code Hub is a Web/PWA platform for managing Claude Code sessions on remote Linux hosts. This repository contains the **completed Phase 5 Workspace management** with validated project directories and tmux-backed Claude Code Sessions, not the complete V1 product.

The authoritative product and implementation baseline is [`docs/REMOTE_CLAUDE_CODE_HUB_V1.md`](docs/REMOTE_CLAUDE_CODE_HUB_V1.md).

## Architecture

- **Frontend:** React, TypeScript, Vite, PWA, Host/Workspace/Session management, xterm.js Terminal, resize, and reconnect.
- **Control Plane:** Go modular monolith with persistent Host/Workspace/Session records, health and management APIs, Agent command routing, and reconnect reconciliation.
- **Runtime Agent:** Go module with WSS transport, independent SQLite storage, Workspace allow-list validation, tmux-backed Claude Code Sessions, Terminal streaming, persistent command idempotency, and restart reattachment.
- **Protocol:** twenty-six language-neutral JSON Schema definitions plus a versioned Terminal Binary Frame specification.
- **Terminal PoC:** independent direct-PTY and tmux Go packages retained as Phase 3 evidence; ADR-013 selects tmux for production.

The browser connects only to the Control Plane. Runtime Agents actively connect over WSS. The two SQLite databases are independent, and Runtime Agents never access Control Plane storage.

## Repository layout

```text
remote-claude-code-hub/
├── frontend/          # Web/PWA application
├── control-plane/     # Control Plane Go module and SQLite migrations
├── runtime-agent/     # Runtime Agent Go module and local SQLite migrations
├── poc/terminal/      # Isolated direct-PTY and tmux Phase 3 PoCs
├── protocol/          # JSON Schema and protocol fixtures
├── deploy/            # Deployment assets for later phases
├── scripts/           # Repository development scripts
├── docs/              # Product, architecture, and technical documentation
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
go -C poc/terminal mod download
```

## Development commands

```sh
make dev
make build
make test
make lint
make clean
```

The equivalent `npm run dev|build|test|lint|clean` commands are available when Make is not installed.

## HTTP and Agent endpoints

```text
GET  /health
GET  /api/v1/health
GET  /api/v1/hosts
GET  /api/v1/hosts/{host_id}
GET  /api/v1/hosts/{host_id}/workspaces
POST /api/v1/hosts/{host_id}/workspaces
GET  /api/v1/workspaces/{workspace_id}
DELETE /api/v1/workspaces/{workspace_id}
POST /api/v1/workspaces/{workspace_id}/validate
GET  /api/v1/sessions
POST /api/v1/sessions
GET  /api/v1/sessions/{session_id}
POST /api/v1/sessions/{session_id}/stop
GET  /ws/agent
GET  /ws/terminal
```

`POST /api/v1/sessions` accepts only `host_id`, `name`, and `workspace_id`. It does not accept a command or an arbitrary `working_directory`. The Control Plane resolves the Host and canonical working directory from the validated Workspace, generates the Session ID, and sends the fixed logical command `claude` to the Agent. `Idempotency-Key` can be used to retry creation without creating another Session.

The Runtime Agent uses the administrator-configured executable, arguments, and environment. Arbitrary Shell commands and per-request environment overrides are rejected.

## Configuration

Example files:

- `frontend/.env.example`
- `control-plane/configs/config.example.yaml`
- `runtime-agent/configs/config.example.yaml`

Run with local configuration:

```sh
go -C control-plane run ./cmd/server -config configs/config.yaml
go -C runtime-agent run ./cmd/agent -config configs/config.yaml
```

Control Plane storage defaults to `./data/control-plane.db`. Agent storage defaults to `agent.db` under its configured `runtime.data_dir`. Agent authentication uses `agent_auth.token_file` on the Control Plane and `security.token_file` on the Runtime Agent; the bootstrap token files must contain the same value. Browser Terminal authentication uses `browser_auth.token_file`, supplied only in the first attach message. Production Agent URLs must use `wss://`; local development requires explicit `control_plane.allow_insecure: true` for `ws://`.

Local configuration, databases, and token files under `data/` are ignored by Git. Never commit credentials or Agent tokens.

## Protocol validation

```sh
npm run test:protocol
```

The validator compiles all twenty-six schemas and validates positive and negative fixtures. See [Agent Protocol](docs/technical/agent-protocol.md) and [Session Lifecycle](docs/technical/session-lifecycle.md).

## Documentation

- [Architecture overview](docs/architecture/overview.md)
- [Module design](docs/architecture/module-design.md)
- [Architecture decisions](docs/architecture/architecture-decisions.md)
- [Database design](docs/technical/database-design.md)
- [Session lifecycle](docs/technical/session-lifecycle.md)
- [Terminal transport](docs/technical/terminal-transport.md)
- [Terminal PTY/tmux PoC](poc/terminal/README.md)
- [Runtime Host setup](docs/technical/runtime-host-setup.md)
- [Open questions](docs/architecture/open-questions.md)

## Current phase and next step

Phase 5 is complete: Workspaces store Agent-validated canonical paths, empty allow-lists fail closed, symlinks must resolve inside an allowed root, referenced Workspaces cannot be deleted, and new Sessions must select a Workspace instead of supplying an arbitrary directory. Create and Restart revalidate the Workspace before any replacement process starts. The Phase 4 Web Terminal and Claude lifecycle behavior remains intact.

The next phase is Phase 6 Agent Chat evaluation and implementation. Full user identity, structured Chat, and production TLS deployment remain later phases.
