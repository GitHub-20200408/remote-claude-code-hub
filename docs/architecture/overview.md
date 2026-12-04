# Architecture Overview

## Status

Phase 1 establishes authenticated communication between the independent Control Plane and Runtime Agent processes. Session, Workspace, Terminal, and persistence workflows remain outside the current implementation.

## Current topology

```text
Browser / PWA
      |
  HTTPS / WSS
      |
      v
Control Plane (Go modular monolith)
      ^
      | Authenticated WSS long connection, initiated by Agent
      | register / registered / heartbeat / heartbeat.ack / error
      |
Runtime Agent (Go, one per Linux host)
      |
      v
Claude Code CLI on Linux PTY (Phase 2+)
```

The browser never connects directly to a Runtime Agent. The Control Plane owns user-facing APIs and business state; Runtime Agents own host-local processes and terminal state. SQLite databases on the two sides remain independent and are not yet introduced.

## Implemented components

| Component | Current implementation | Explicitly deferred |
| --- | --- | --- |
| Frontend | React/TypeScript/Vite build, minimal page, PWA registration, xterm.js dependency | Host, Session, Workspace, Terminal, and Chat workflows |
| Control Plane | Health APIs, read-only Host APIs, Bearer authentication, Agent WebSocket service, registration, heartbeat, online/offline state | User authentication, SQLite, Host CRUD, Session business APIs |
| Runtime Agent | YAML config, structured logging, lifecycle, WSS transport, registration, heartbeat ACK, timeout and reconnect handling | Process, Session, PTY, Workspace, and local storage |
| Protocol | Envelope, error, register/registered, heartbeat/ACK schemas and fixtures | Commands, Session/Terminal/Workspace messages |

## Communication boundaries

1. Control Plane and Runtime Agent are separate Go modules and do not import each other's internal packages.
2. Protocol schemas are language-neutral and authoritative. Go structures are not cross-module protocol definitions.
3. Runtime Agent lifecycle depends on a `connection.Manager` interface rather than the concrete WSS implementation.
4. Control Plane Agent business logic is separate from its WebSocket transport wrapper.
5. Agent authentication occurs before WebSocket upgrade. A Host record is created only after a valid registration message.
6. Each registration receives a connection generation. A stale connection cannot change the online state of a newer connection for the same Agent.
7. Host state is currently in memory. Session state and SQLite reconciliation are Phase 2 concerns.

## Connection lifecycle

The Runtime Agent loads its Control Plane WSS URL and token file, connects with a Bearer authorization header, and sends `agent.register`. The Control Plane validates the message and returns `agent.registered` with the heartbeat interval.

Heartbeat messages refresh `last_seen_at` and produce `agent.heartbeat.ack`. A 45-second server read timeout represents three missed 15-second heartbeats. Any disconnect marks only that connection's Host offline.

The Runtime Agent reconnects with exponential backoff from 1 to 30 seconds and random jitter. A successful registration resets the backoff. Cancellation closes the active connection without affecting any future Session lifecycle.

The Control Plane still provides bounded graceful HTTP shutdown. The frontend remains a Phase 0 placeholder and does not claim backend connectivity.
