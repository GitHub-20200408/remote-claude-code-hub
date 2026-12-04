# Architecture Decisions

The V1 baseline fixes the following decisions. Phase 3 resolves ADR-013 through independent direct-PTY and tmux PoCs without changing the production Runtime Agent.

| ADR | Decision | Status | Current consequence |
| --- | --- | --- | --- |
| ADR-001 | Use a Monorepo | Accepted | Frontend, services, Protocol, deployment, and docs share one repository. |
| ADR-002 | React + TypeScript + Vite | Accepted | Frontend tooling and minimal application use this stack. |
| ADR-003 | Control Plane uses Go | Accepted | Independent Go module with a modular-monolith layout. |
| ADR-004 | Runtime Agent uses Go | Accepted | Independent Go module for each Linux Runtime Host. |
| ADR-005 | SQLite for V1 persistence | Accepted | Control Plane Host/Session state uses migration-managed SQLite. |
| ADR-006 | Agent actively connects to Control Plane | Accepted | Runtime Agent initiates the connection; no public inbound Agent service exists. |
| ADR-007 | Use WSS long connections | Accepted | Authenticated WSS, heartbeat, command routing, and reconnect are implemented. |
| ADR-008 | Protocol is language-independent | Accepted | Fourteen JSON Schemas are authoritative and fixture-tested. |
| ADR-009 | Browser terminal uses xterm.js | Accepted | Dependency is installed; UI integration is Phase 4. |
| ADR-010 | Terminal data uses Binary Frame | Direction accepted | No frame implementation through Phase 3; transport is Phase 4 scope. |
| ADR-011 | No microservices in V1 | Accepted | Control Plane remains one modular monolith. |
| ADR-012 | No local filesystem mounting in V1 | Accepted | No mount or remote-filesystem feature is introduced. |
| ADR-013 | Use tmux for persistent Session terminals | Accepted | Phase 4 integrates an Agent-managed tmux backend through terminal interfaces; direct PTY is retained only as a PoC reference. |
| ADR-014 | Structured Agent Chat interface | Pending validation | No terminal-text parsing or Chat imitation is introduced. |
| ADR-015 | Agent-local Session persistence uses SQLite | Accepted | Independent local Sessions and command records persist across Agent restart; active processes become unknown until reattachment exists. |

Changes to accepted decisions require an explicit ADR and must not be made incidentally during feature work.

## ADR-013: Use tmux for persistent Session terminals

**Status:** Accepted on 2026-12-04.

**Context:** V1 requires client disconnects to leave Sessions running, Agent process restart reattachment, resize, multi-Session isolation, output recovery, and abnormal-exit detection. Both direct PTY and tmux were implemented behind the same interfaces and tested on Ubuntu 22.04 with Go 1.27.4, tmux 3.2a, and Claude Code 2.1.336.

**Evidence:** All eight shared scenarios and both real Claude Code startup smoke tests passed. Direct PTY preserved exit status and used fewer resources, but its new Backend returned `ErrNotFound` after actual Agent-process termination and had no output-history capability. tmux reattached after Agent restart, continued input/output, restored prior output and ANSI sequences, and passed resize and isolation tests. In the final three-Session, 1,000-I/O-round sample, tmux added one server process, 5,760 KiB RSS, and 17.871 ms startup latency compared with direct PTY. These are smoke measurements, not performance guarantees.

**Decision:** Use tmux for persistent V1 Session terminals. Each Session maps to a uniquely named tmux Session on an Agent-managed isolated socket. Attach clients use a PTY with `TERM=xterm-256color`; the tmux status line is disabled so client and pane dimensions match. Clients must observe the attach redraw before sending input. The Runtime Agent will access tmux through terminal interfaces rather than making the business Session Manager depend on tmux commands.

**Consequences:** tmux becomes a Runtime Host dependency and is included in the one-click installation script. Phase 4 must implement production integration, bounded output handling, Browser WebSocket and Binary Frame transport, permissions, and reconnect behavior. `capture-pane` demonstrates recovery but does not replace Phase 4 bounded output design. Direct PTY remains in `poc/terminal` as reproducible evidence and is not the selected persistent-terminal backend.
