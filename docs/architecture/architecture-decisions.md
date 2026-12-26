# Architecture Decisions

The V1 baseline fixes the following decisions. Phase 6 resolves ADR-014 with the official Claude structured CLI interface and a shared Terminal/Chat Session lifecycle.

| ADR | Decision | Status | Current consequence |
| --- | --- | --- | --- |
| ADR-001 | Use a Monorepo | Accepted | Frontend, services, Protocol, deployment, and docs share one repository. |
| ADR-002 | React + TypeScript + Vite | Accepted | Frontend tooling and minimal application use this stack. |
| ADR-003 | Control Plane uses Go | Accepted | Independent Go module with a modular-monolith layout. |
| ADR-004 | Runtime Agent uses Go | Accepted | Independent Go module for each Linux Runtime Host. |
| ADR-005 | SQLite for V1 persistence | Accepted | Control Plane Host/Session state uses migration-managed SQLite. |
| ADR-006 | Agent actively connects to Control Plane | Accepted | Runtime Agent initiates the connection; no public inbound Agent service exists. |
| ADR-007 | Use WSS long connections | Accepted | Authenticated WSS, heartbeat, command routing, and reconnect are implemented. |
| ADR-008 | Protocol is language-independent | Accepted | Forty JSON Schemas plus the language-neutral Binary Frame specification are authoritative and fixture-tested. |
| ADR-009 | Browser terminal uses xterm.js | Accepted | xterm.js is integrated into the Browser Terminal with Binary Frame, resize, replay, and reconnect support. |
| ADR-010 | Terminal data uses Binary Frame | Accepted | Versioned 20-byte headers, big-endian output sequences, 64 KiB payload limits, bounded replay, and reset semantics are implemented. |
| ADR-011 | No microservices in V1 | Accepted | Control Plane remains one modular monolith. |
| ADR-012 | No local filesystem mounting in V1 | Accepted | No mount or remote-filesystem feature is introduced. |
| ADR-013 | Use tmux for persistent Session terminals | Accepted | Production Sessions run in Agent-managed tmux Sessions with PTY attach, bounded output replay, and restart reattachment. |
| ADR-014 | Structured Agent Chat interface | Accepted | Official CLI NDJSON provides Chat events; Terminal and Chat share one Session but run one mode at a time. |
| ADR-015 | Agent-local Session persistence uses SQLite | Accepted | Independent local Sessions and command records persist across Agent restart; Terminal recovers through tmux attach and active Chat becomes failed pending explicit Resume. |

Changes to accepted decisions require an explicit ADR and must not be made incidentally during feature work.

## ADR-013: Use tmux for persistent Session terminals

**Status:** Accepted on 2026-12-04.

**Context:** V1 requires client disconnects to leave Sessions running, Agent process restart reattachment, resize, multi-Session isolation, output recovery, and abnormal-exit detection. Both direct PTY and tmux were implemented behind the same interfaces and tested on Ubuntu 22.04 with Go 1.27.4, tmux 3.2a, and Claude Code 2.1.336.

**Evidence:** All eight shared scenarios and both real Claude Code startup smoke tests passed. Direct PTY preserved exit status and used fewer resources, but its new Backend returned `ErrNotFound` after actual Agent-process termination and had no output-history capability. tmux reattached after Agent restart, continued input/output, restored prior output and ANSI sequences, and passed resize and isolation tests. In the final three-Session, 1,000-I/O-round sample, tmux added one server process, 5,760 KiB RSS, and 17.871 ms startup latency compared with direct PTY. These are smoke measurements, not performance guarantees.

**Decision:** Use tmux for persistent V1 Session terminals. Each Session maps to a uniquely named tmux Session on an Agent-managed isolated socket. Attach clients use a PTY with `TERM=xterm-256color`; the tmux status line is disabled so client and pane dimensions match. Clients must observe the attach redraw before sending input. The Runtime Agent will access tmux through terminal interfaces rather than making the business Session Manager depend on tmux commands.

**Consequences:** tmux is a Runtime Host dependency included in the one-click installation script. Phase 4 implements the production backend, bounded output handling, Browser WebSocket and Binary Frame transport, Terminal Token permission checks, and reconnect behavior. The Agent's bounded live cache replaces `capture-pane` for normal reconnects; Agent restart uses reset and tmux redraw. Direct PTY remains in `poc/terminal` as reproducible evidence and is not the selected persistent-terminal backend.

## ADR-014: Use official Claude CLI NDJSON for structured Agent Chat

**Status:** Accepted on 2026-12-07.

**Context:** Phase 6 requires Assistant Markdown, tool calls/results, errors and completion without inferring them from Terminal text. Chat must share the Hub Session, Workspace and active Claude UUID with Terminal while preserving Stop/Restart/Delete and reconnect behavior.

**Evidence:** Claude Code 2.1.337 PoCs verified `stream-json` input/output, multiple turns on one PID, UUID-preserving `--resume`, tool events, and `control_request` interrupt followed by a successful next turn. Linux test/race suites and browser E2E passed. Real E2E covered Terminal↔Chat switching, Markdown and Read tool rendering, 42-event replay with unique contiguous sequences, Stop generating, Agent graceful/forced restart, explicit Resume, tmux reattachment, Stop/Delete and ChatEvent cascade cleanup.

**Decision:** The Runtime Agent directly manages `claude -p --input-format stream-json --output-format stream-json --verbose --resume <uuid>`. It maps only stable NDJSON content blocks into Hub-owned events; thinking and token-noise events are discarded. A Hub Session persists `mode=terminal|chat`. Switching closes Browser peers, stops the old mode, waits for exit, and resumes the same Claude UUID in the target mode. Terminal uses tmux; Chat uses a direct process group with parent-death cleanup. Control Plane commits each ChatEvent with a per-Session sequence before broadcasting and supplies replay after reconnect.

**Consequences:** No Node/Python SDK, Terminal-text parser, global permission bypass, or partial-token renderer is introduced. `chat.send.accepted` and `chat.stop.accepted` acknowledge stdin writes, not turn completion. One Chat process has one in-flight turn. Replay covers events received and committed by Control Plane; Agent hard-crash exactly-once delivery and an offline outbound journal are not claimed. Before Restart or mode switching, Runtime safely inspects Claude project history. Existing conversations use `--resume`; a UUID without conversation records starts with `--session-id`, so empty Terminal/Chat switching preserves the UUID without relying on stderr parsing.

## ADR-015: Expose verified Claude controls through structured Chat commands

**Status:** Accepted on 2026-12-08.

**Context:** Chat users need Claude Code slash-command workflows without turning control commands into model prompts. The initial scope is command discovery, `/model`, `/usage`, and file checkpoint restoration through `/rewind`; full interactive TUI parity is not assumed.

**Evidence:** Isolated Claude Code 2.1.337 PoCs captured real `initialize`, `set_model`, `get_usage`, and `rewind_files` control responses. Initialization returned command and model catalogs. Model changes affected the following turn, while invalid models returned structured errors without changing the model. Usage exposed Session totals and model usage; the test account returned no rate-limit data. Checkpointing worked with `CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING=true`, `--replay-user-messages`, and caller-supplied user UUIDs. File dry-run and actual restoration returned structured results, and the conversation remained intact after file restoration. Browser E2E on Claude Code 2.1.358 additionally verified model switching, real usage, Read/Edit/Write, confirmed file restoration, byte-exact file outcomes, unchanged conversation context, and contiguous replay. A `system/permission_denied` string-message fixture exposed and fixed eager message-object decoding; the full Runtime ordinary/race suites passed after the compatibility fix.

**Decision:** Keep the Go Runtime's raw NDJSON/control transport rather than adding an SDK sidecar. `chat.commands.list` returns a non-persistent capability catalog. `chat.command` uses a client command ID and structured arguments; acceptance is separate from its asynchronous, persistent `command_result`. Runtime correlates `control_response` by request ID and contains timeout, late-response, and process-exit paths. Hub-generated Claude user UUIDs link Chat messages to checkpoints. Rewind requires explicit confirmation and an idle Session, performs dry-run before restoration, and never rewrites ChatEvents or Claude conversation history.

**Consequences:** Model labels and usage values come from Claude responses rather than browser input. Missing subscription limits are reported as unavailable instead of inferred from token usage. `/rewind` in Chat restores only eligible files: it does not roll back conversation context, Bash changes, or most Subagent edits. Repeating a completed command ID returns its cached result without executing side effects again; disconnected commands are never automatically retried. Other slash commands remain unavailable until each has a verified structured or prompt-backed execution path.
