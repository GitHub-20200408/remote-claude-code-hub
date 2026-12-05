# Module Design

## Frontend

The frontend uses React, TypeScript, Vite, and xterm.js. The application composes Host/Session REST clients with a per-Session Terminal panel. `services/websocket` owns Browser WebSocket lifecycle, JSON control messages, Binary Frame codecs, sequence deduplication, bounded exponential reconnect, and reset handling. `components/terminal` owns xterm rendering, input, fit/resize, and detach; it does not access Control Plane storage or Agent sockets. Browser tokens remain in memory and are sent only in the first `terminal.attach` payload.

## Control Plane

Control Plane module path: `github.com/remote-claude-code-hub/control-plane`.

- `cmd/server`: composition root for config, SQLite, Host/Session managers, Agent service, HTTP server, and shutdown.
- `internal/config`: strict YAML, external token file, and SQLite path configuration.
- `internal/storage`: embedded SQL migrations.
- `internal/storage/sqlite`: SQLite connection, WAL/busy/foreign-key configuration, and migration runner.
- `internal/host`: persistent Host records and per-connection generation tracking.
- `internal/session`: business Session model, persistent store, create/stop/restart/delete lifecycle, command gateway, Terminal attachment cleanup, and reconnect reconciliation.
- `internal/agent`: Bearer authentication, registration, heartbeat, request/response correlation, Text/Binary command routing, Session event dispatch, and Terminal frame forwarding.
- `internal/terminal`: Browser authentication, Session/Host ownership checks, Agent attach commands, bounded pre-attach buffering, ordered replay, live Binary Frame forwarding, resize/detach, and disconnect cleanup.
- `internal/websocket`: bounded Text/Binary WebSocket reads, synchronized writes, and Browser upgrades with Origin checks.
- `internal/api`: health, Host, Session, and Browser Terminal routes; handlers contain HTTP/WebSocket translation only.

The Session Manager defines its Agent gateway interface. The Agent Service implements it, avoiding a reverse business dependency. The Terminal Gateway depends on narrow Agent and Session ownership interfaces rather than the database. Agent-originated Session updates and Terminal output include Host ownership checks; Browser input is accepted only for its attached Session. Agent disconnects close affected Browser attachments without stopping remote Sessions.

## Runtime Agent

Runtime Agent module path: `github.com/remote-claude-code-hub/runtime-agent`.

- `cmd/agent`: composition root for config, local SQLite, tmux process/Terminal/Session managers, WSS transport, and shutdown.
- `internal/storage`: independent migrations, SQLite setup, and restart-state normalization.
- `internal/session`: local Session store, current active Claude UUID binding, persistent command records and deletion tombstones, create/stop/resume/delete orchestration, idempotency, Session limits, Terminal attach recovery, and state events.
- `internal/history`: Claude active-session registry observation, canonical UUID validation, exact project JSONL ownership checks and deletion, and shared history filtering with atomic replacement and change detection.
- `internal/process`: the Process Manager interface, the legacy direct-process test implementation, and the production Linux `TmuxManager` with isolated sockets, pane monitoring, resize, reattach, and cleanup.
- `internal/terminal`: Binary Frame validation, per-Session stream registry, bounded 2 MiB output replay, attach/reset semantics, input, resize, detach, and tmux PTY integration.
- `internal/connection`: WSS lifecycle, registration reconciliation, heartbeat, Text/Binary command dispatch, Terminal input/output routing, synchronized writes, and event sink implementation.
- `internal/agent`: process-level lifecycle and transport shutdown.

The Session Manager depends on Process Manager and Event Sink interfaces, not Gorilla WebSocket or a concrete tmux implementation. The Terminal Manager depends on the Session/tmux boundary and never accesses Control Plane storage. The Connection Manager depends on a Session interface and serializes all socket writes. Commands execute independently of heartbeat reads; per-Session command serialization prevents duplicate process startup. Browser detach and Agent disconnect do not stop tmux or Claude. After an Agent restart, persisted active records begin as `unknown`; the next Terminal attach rediscovers tmux, resumes monitoring, reports `reset=true`, and restarts output sequences from 1.

## Terminal PoC

The independent `poc/terminal` Go module retains the Phase 3 `Backend` and `Session` comparison evidence for `direct-pty` and `tmux`. Production code does not import the PoC module: Phase 4 implements the selected tmux backend behind `internal/process.ProcessManager` and connects it to `internal/terminal.Manager`. This preserves the Session Manager's process boundary while keeping the PoC scenarios reproducible.

## Protocol

Twenty-two JSON Schema Draft 2020-12 definitions cover Envelope, errors, registration, heartbeat, Session lifecycle (including restart and delete), and Terminal control messages. `protocol/terminal/binary-frame.md` is the authoritative definition of Terminal input/output bytes, size limits, sequence rules, and backpressure. The protocol remains independent of Go and TypeScript; both services and the frontend implement the same frame contract.

## Dependency rules

```text
Control Plane HTTP handlers -> Session Manager -> Agent Gateway interface
Control Plane Browser Terminal Gateway -> Agent Gateway / Session ownership interfaces
Control Plane Agent service -> Session Manager events / Host Manager / Terminal Gateway
Runtime Agent Connection Manager -> Session Manager interface / Terminal Event Sink
Runtime Agent Session Manager -> Process Manager / Terminal Manager / local Store / Event Sink interface
Runtime Agent Terminal Manager -> tmux PTY / bounded per-Session output cache
Frontend Terminal panel -> Browser WebSocket service -> Control Plane Terminal Gateway
```

Neither service imports the other service's internal packages. Agent storage and Control Plane storage never share a database.
