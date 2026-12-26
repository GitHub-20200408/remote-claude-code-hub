# Remote Claude Code Hub

**[English](README.md) | [简体中文](README.zh-CN.md)**

Remote Claude Code Hub is a Web/PWA platform for managing Claude Code sessions on remote Linux hosts. This repository contains the **completed Phase 6 structured Agent Chat** with exclusive Terminal/Chat switching, validated Workspaces, persistent ChatEvent replay, and tmux-backed Claude Code Sessions, plus **Phase 7 production deployment assets**. Full V1 multi-user hardening remains incomplete.

The authoritative product and implementation baseline is [`docs/REMOTE_CLAUDE_CODE_HUB_V1.md`](docs/REMOTE_CLAUDE_CODE_HUB_V1.md).

## Architecture

- **Frontend:** React, TypeScript, Vite, PWA, Host/Workspace/Session management, exclusive xterm.js Terminal and Markdown Chat, tool details, Stop generating, resize, replay, and reconnect.
- **Control Plane:** Go modular monolith with persistent Host/Workspace/Session records, ChatEvent sequences and replay, management APIs, Agent command routing, and reconnect reconciliation.
- **Runtime Agent:** Go module with WSS transport, independent SQLite storage, Workspace allow-list validation, tmux-backed Terminal, official CLI NDJSON Chat subprocesses, mode switching, persistent command idempotency, and mode-aware recovery.
- **Protocol:** forty language-neutral JSON Schema definitions plus a versioned Terminal Binary Frame specification.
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
├── deploy/            # Production Nginx, systemd, Token and backup assets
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
DELETE /api/v1/hosts/{host_id}?confirm=true
GET  /api/v1/hosts/{host_id}/workspaces
POST /api/v1/hosts/{host_id}/workspaces
GET  /api/v1/workspaces/{workspace_id}
DELETE /api/v1/workspaces/{workspace_id}
POST /api/v1/workspaces/{workspace_id}/validate
GET  /api/v1/sessions
POST /api/v1/sessions
GET  /api/v1/sessions/{session_id}
POST /api/v1/sessions/{session_id}/stop
POST /api/v1/sessions/{session_id}/restart
POST /api/v1/sessions/{session_id}/switch-mode
DELETE /api/v1/sessions/{session_id}
GET  /ws/agent
GET  /ws/terminal
GET  /ws/chat
```

`POST /api/v1/sessions` accepts only `host_id`, `name`, and `workspace_id`. It does not accept a command or an arbitrary `working_directory`. The Control Plane resolves the Host and canonical working directory from the validated Workspace, generates the Session ID, and sends the fixed logical command `claude` to the Agent. `Idempotency-Key` can be used to retry creation without creating another Session.

Host deletion is available only after the Runtime Agent has stopped and the Host is offline. An unconfirmed request for a Host with associations returns `409 HOST_DELETE_CONFIRMATION_REQUIRED` and Session/Workspace/ChatEvent counts. `confirm=true` removes the Host, its Sessions and Workspaces, and cascaded Hub ChatEvents in one transaction; missing Hosts return 204. This does not stop remote processes or delete remote work directories, Runtime Agent records, tmux Sessions, or Claude history. A reconnecting Agent registers the Host again.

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

Control Plane storage defaults to `./data/control-plane.db`. Agent storage defaults to `agent.db` under its configured `runtime.data_dir`. Agent authentication uses `agent_auth.token_file` on the Control Plane and `security.token_file` on the Runtime Agent; the bootstrap token files must contain the same value. Browser Terminal and Chat authentication use `browser_auth.token_file`, supplied only in the first attach message. Production Agent URLs must use `wss://`; local development requires explicit `control_plane.allow_insecure: true` for `ws://`.

Local configuration, databases, and token files under `data/` are ignored by Git. Never commit credentials or Agent tokens.

## Protocol validation

```sh
npm run test:protocol
```

The validator compiles all forty schemas and validates positive and negative fixtures. See [Agent Protocol](docs/technical/agent-protocol.md) and [Session Lifecycle](docs/technical/session-lifecycle.md).

## Documentation

- [Architecture overview](docs/architecture/overview.md)
- [Module design](docs/architecture/module-design.md)
- [Architecture decisions](docs/architecture/architecture-decisions.md)
- [Database design](docs/technical/database-design.md)
- [Session lifecycle](docs/technical/session-lifecycle.md)
- [Terminal transport](docs/technical/terminal-transport.md)
- [Terminal PTY/tmux PoC](poc/terminal/README.md)
- [Runtime Host setup](docs/technical/runtime-host-setup.md)
- [Production deployment](docs/technical/production-deployment.md)
- [Open questions](docs/architecture/open-questions.md)

## Current phase and next step

Phase 6 is complete: Terminal and Chat share one Hub Session, Host, Workspace and Claude UUID, but never run concurrently. Switching stops the old mode and resumes the target with the same UUID. Structured Chat supports Markdown/GFM, tool calls/results, multi-turn generation, Stop generating, persistent replay, and explicit Resume after Agent restart. Terminal tmux recovery, Stop/Delete history semantics, and Workspace validation remain intact.

Phase 7 deployment assets now cover Nginx HTTPS/WSS, systemd hardening, Token generation/rotation, Agent installation, and WAL-safe SQLite backup/restore. See the production deployment guide for the required perimeter API authentication and cutover checklist. A real domain/certificate deployment and full user identity, per-user Session ownership, independent credential lifecycles, and performance hardening remain later work.
