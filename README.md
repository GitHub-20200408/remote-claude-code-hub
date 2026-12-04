# Remote Claude Code Hub

Remote Claude Code Hub is a Web/PWA platform for managing Claude Code sessions on remote Linux hosts. This repository contains the **Phase 2 Host and Session lifecycle foundation** and the **completed Phase 3 Terminal PoC and tmux selection**, not the complete V1 product.

The authoritative product and implementation baseline is [`docs/REMOTE_CLAUDE_CODE_HUB_V1.md`](docs/REMOTE_CLAUDE_CODE_HUB_V1.md).

## Architecture

- **Frontend:** React, TypeScript, Vite, PWA, and xterm.js dependency; business UI is not implemented yet.
- **Control Plane:** Go modular monolith with persistent Host/Session records, health and management APIs, Agent command routing, and reconnect reconciliation.
- **Runtime Agent:** Go module with WSS transport, independent SQLite storage, controlled Claude Code process startup, Session lifecycle, persistent command idempotency, and parallel Session management.
- **Protocol:** fourteen language-neutral JSON Schema definitions with positive and negative fixtures.
- **Terminal PoC:** independent direct-PTY and tmux Go packages sharing one interface and one Linux scenario suite. All scenarios and real Claude Code startup tests pass; ADR-013 selects tmux for Phase 4 integration.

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
GET  /api/v1/sessions
POST /api/v1/sessions
GET  /api/v1/sessions/{session_id}
POST /api/v1/sessions/{session_id}/stop
GET  /ws/agent
```

`POST /api/v1/sessions` accepts only `host_id`, `name`, optional `workspace_id`, and `working_directory`. It does not accept a command. The Control Plane generates the Session ID and sends the fixed logical command `claude` to the Agent. `Idempotency-Key` can be used to retry creation without creating another Session.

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

Control Plane storage defaults to `./data/control-plane.db`. Agent storage defaults to `agent.db` under its configured `runtime.data_dir`. Agent authentication uses `agent_auth.token_file` on the Control Plane and `security.token_file` on the Runtime Agent; the bootstrap token files must contain the same value. Production Agent URLs must use `wss://`.

Local configuration, databases, and token files under `data/` are ignored by Git. Never commit credentials or Agent tokens.

## Protocol validation

```sh
npm run test:protocol
```

The validator compiles all fourteen schemas and validates positive and negative fixtures. See [Agent Protocol](docs/technical/agent-protocol.md) and [Session Lifecycle](docs/technical/session-lifecycle.md).

## Documentation

- [Architecture overview](docs/architecture/overview.md)
- [Module design](docs/architecture/module-design.md)
- [Architecture decisions](docs/architecture/architecture-decisions.md)
- [Database design](docs/technical/database-design.md)
- [Session lifecycle](docs/technical/session-lifecycle.md)
- [Terminal PTY/tmux PoC](poc/terminal/README.md)
- [Runtime Host setup](docs/technical/runtime-host-setup.md)
- [Open questions](docs/architecture/open-questions.md)

## Current phase and next step

Phase 2 provides persistent Host/Session records, Session create/list/get/stop, parallel process management, persistent idempotency, and Session reconciliation after Agent reconnect. Agent restart cannot yet reattach an existing terminal in the production Runtime Agent: affected active records become `unknown` until Phase 4 integrates the selected tmux backend.

Phase 3 is complete: isolated direct-PTY and tmux PoCs pass shared disconnect, actual Agent-process restart, resize, multi-Session, history, abnormal-exit, resource, and real Claude Code startup scenarios. ADR-013 selects tmux because it demonstrates restart reattachment and ANSI history recovery; the measured three-Session overhead is one server process and about 5.6 MiB RSS. Production Runtime Agent integration remains unchanged.

The next phase is Phase 4 Web Terminal: xterm.js, Browser WebSocket, Control Plane Terminal Gateway, Agent Terminal streaming, Binary Frame, resize, reconnect, bounded output, and permissions. Workspace management and Chat remain later phases.
