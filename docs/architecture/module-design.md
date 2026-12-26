# Module Design

## Frontend

The frontend uses React, TypeScript, Vite, xterm.js, and React Markdown. A shared `SessionWorkspace` mounts Terminal or Chat exclusively and disposes the old connection before requesting a mode switch. `services/websocket` owns independent Terminal and Chat WebSocket lifecycles, request correlation, replay cursors, sequence deduplication, bounded exponential reconnect, and reset handling. `components/terminal` owns xterm rendering and input; `features/chat` owns the pure event reducer, Markdown/GFM transcript, tool-call/result pairing, Composer, and Stop generating. Browser tokens remain in memory and are sent only in the initial attach payload.

## Control Plane

Control Plane module path: `github.com/remote-claude-code-hub/control-plane`.

- `cmd/server`: composition root for config, SQLite, Host/Session managers, Agent service, HTTP server, and shutdown.
- `internal/config`: strict YAML, external token file, and SQLite path configuration.
- `internal/storage`: embedded SQL migrations.
- `internal/storage/sqlite`: SQLite connection, WAL/busy/foreign-key configuration, and migration runner.
- `internal/host`: persistent Host records and per-connection generation tracking.
- `internal/session`: business Session model, persistent store, mode-aware create/stop/restart/delete/switch lifecycle, command gateway, Terminal/Chat attachment cleanup, and reconnect reconciliation.
- `internal/agent`: Bearer authentication, registration, heartbeat, request/response correlation, asynchronous ChatEvent dispatch before correlation, Text/Binary command routing, Session event dispatch, and Terminal frame forwarding.
- `internal/terminal`: Browser authentication, Session/Host ownership checks, Agent attach commands, bounded pre-attach buffering, ordered replay, live Binary Frame forwarding, resize/detach, and disconnect cleanup.
- `internal/chat`: Browser Chat authentication, Agent Chat commands, sequenced transactional ChatEvent storage, replay/pending/live ordering, deduplication, and disconnect cleanup.
- `internal/websocket`: bounded Text/Binary WebSocket reads, synchronized writes, and Browser upgrades with Origin checks.
- `internal/api`: health, Host, Workspace, Session, Browser Terminal and Browser Chat routes; handlers contain HTTP/WebSocket translation only.

The Session Manager defines its Agent gateway interface. The Agent Service implements it, avoiding a reverse business dependency. Terminal and Chat Gateways depend on narrow Agent and Session ownership interfaces rather than the database. Agent-originated updates include Host ownership checks; Browser input is accepted only for its attached Session and current mode. Agent disconnects close affected Browser attachments without stopping remote Sessions.

## Runtime Agent

Runtime Agent module path: `github.com/remote-claude-code-hub/runtime-agent`.

- `cmd/agent`: composition root for config, local SQLite, tmux process/Terminal/Chat/Session managers, WSS transport, and shutdown.
- `internal/storage`: independent migrations, SQLite setup, and mode-aware restart-state normalization.
- `internal/session`: local Session store, current active Claude UUID binding, persistent command records, exclusive Terminal/Chat lifecycle, idempotency, generation validation, Terminal attach recovery, Chat attach/send/interrupt, structured command dispatch, and state events.
- `internal/chat`: bounded NDJSON decoding, Hub-owned event mapping, persistent stdin serialization, one in-flight turn, interrupt, correlated control requests, dynamic command/model discovery, usage snapshots, confirmed file-checkpoint restoration, direct Linux process-group execution, stderr bounds, activation barrier, and parent-death cleanup.
- `internal/history`: Claude active-session registry observation, safe conversation-existence inspection for `--resume` versus `--session-id`, canonical UUID validation, exact project JSONL ownership checks and deletion, and shared history filtering with atomic replacement and change detection.
- `internal/process`: the Process Manager interface, the legacy direct-process test implementation, and the production Linux `TmuxManager` with isolated sockets, pane monitoring, resize, reattach, and cleanup.
- `internal/terminal`: Binary Frame validation, per-Session stream registry, bounded 2 MiB output replay, attach/reset semantics, input, resize, detach, and tmux PTY integration.
- `internal/connection`: WSS lifecycle, registration reconciliation, heartbeat, Text/Binary command dispatch, Terminal input/output routing, synchronized writes, and event sink implementation.
- `internal/agent`: process-level lifecycle and transport shutdown.

The Session Manager depends on Process Manager, Chat Manager and Event Sink interfaces, not Gorilla WebSocket or a concrete tmux implementation. It exclusively owns the one-active-process invariant and drops stale Chat callbacks by handle, generation, PID and mode. Browser detach and Agent disconnect do not stop remote processes. After Agent restart, Terminal records begin `unknown` until tmux attach; Chat records begin `failed` until explicit Resume. Agent Close stops Chat subprocesses without destroying tmux Terminal Sessions. Browser mode switches use Control Plane API commands and explicit confirmation; Chat slash commands use separate structured control messages and never invoke Terminal text parsing.

## Terminal PoC

The independent `poc/terminal` Go module retains the Phase 3 `Backend` and `Session` comparison evidence for `direct-pty` and `tmux`. Production code does not import the PoC module: Phase 4 implements the selected tmux backend behind `internal/process.ProcessManager` and connects it to `internal/terminal.Manager`. This preserves the Session Manager's process boundary while keeping the PoC scenarios reproducible.

## Protocol

Forty JSON Schema Draft 2020-12 definitions cover Envelope, errors, registration, heartbeat, Session lifecycle and mode switching, Terminal control, Chat commands/events, and command discovery. `protocol/terminal/binary-frame.md` is the authoritative definition of Terminal input/output bytes, size limits, sequence rules, and backpressure. Chat uses JSON only. The protocol remains independent of Go and TypeScript.

## Dependency rules

```text
Control Plane HTTP handlers -> Session Manager -> Agent Gateway interface
Control Plane Browser Terminal/Chat Gateways -> Agent Gateway / Session ownership interfaces
Control Plane Agent service -> Session Manager events / Host Manager / Terminal + Chat Gateways
Runtime Agent Connection Manager -> Session Manager interface / Terminal Event Sink / Chat events
Runtime Agent Session Manager -> Process Manager / Chat Manager / Terminal Manager / local Store / Event Sink interface
Runtime Agent Terminal Manager -> tmux PTY / bounded per-Session output cache
Runtime Agent Chat Manager -> direct CLI subprocess / bounded NDJSON adapter
Frontend Terminal or Chat panel -> Browser WebSocket service -> matching Control Plane Gateway
```

Neither service imports the other service's internal packages. Agent storage and Control Plane storage never share a database.
