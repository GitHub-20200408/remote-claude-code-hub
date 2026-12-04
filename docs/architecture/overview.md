# Architecture Overview

## Status

Phase 0 establishes the repository and executable process boundaries. This document describes both the V1 target topology and the smaller set of components currently running.

## Target topology

```text
Browser / PWA
      |
  HTTPS / WSS
      |
      v
Control Plane (Go modular monolith)
      ^
      | WSS long connection, initiated by Agent
      |
Runtime Agent (Go, one per Linux host)
      |
      v
Claude Code CLI on Linux PTY
```

The browser never connects directly to a Runtime Agent. The Control Plane owns user-facing APIs and business state; Runtime Agents own host-local processes and terminal state. SQLite databases on the two sides remain independent.

## Phase 0 components

| Component | Current implementation | Explicitly deferred |
| --- | --- | --- |
| Frontend | React/TypeScript/Vite build, minimal page, PWA registration, xterm.js dependency | Host, Session, Workspace, Terminal, and Chat workflows |
| Control Plane | Independent Go module, YAML config, structured logging, graceful HTTP server, two health endpoints | Authentication, database, business APIs, WebSocket handlers |
| Runtime Agent | Independent Go module, YAML config, structured logging, cancellable lifecycle, connection interface | WSS transport, registration, heartbeat, reconnect, process management |
| Protocol | Envelope, error, Agent register, Agent heartbeat schemas; valid and invalid fixtures | Acknowledgements, commands, Session/Terminal/Workspace messages |

## Communication boundaries

1. Control Plane and Runtime Agent are separate Go modules and do not import each other's internal packages.
2. Protocol schemas are language-neutral and authoritative. Go structures are not cross-module protocol definitions.
3. Runtime Agent lifecycle depends on a `connection.Manager` interface rather than a concrete transport.
4. Phase 0 does not open an Agent connection; the target WSS link shown above is not yet active.
5. Session and Workspace business models, PTY implementations, and storage are not introduced prematurely.

## Startup and shutdown

The Control Plane loads optional YAML configuration, creates a structured logger, starts an HTTP server, and handles SIGINT/SIGTERM with a bounded graceful shutdown.

The Runtime Agent loads optional YAML configuration, creates a structured logger, and runs a cancellable lifecycle. With no Phase 1 transport configured, it waits for cancellation and then closes cleanly.

The frontend starts through Vite and registers its PWA service worker. Its placeholder page reports project initialization only; it does not claim connectivity to backend services.
