# Architecture Decisions

The V1 baseline fixes the following decisions. Phase 2 introduces no replacement technology and requires no new ADR.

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
| ADR-010 | Terminal data uses Binary Frame | Direction accepted | No frame implementation in Phase 2. |
| ADR-011 | No microservices in V1 | Accepted | Control Plane remains one modular monolith. |
| ADR-012 | No local filesystem mounting in V1 | Accepted | No mount or remote-filesystem feature is introduced. |
| ADR-013 | Direct PTY versus tmux | Pending PoC | Phase 3 must compare both before selecting one. |
| ADR-014 | Structured Agent Chat interface | Pending validation | No terminal-text parsing or Chat imitation is introduced. |
| ADR-015 | Agent-local Session persistence uses SQLite | Accepted | Independent local Sessions and command records persist across Agent restart; active processes become unknown until reattachment exists. |

Changes to accepted decisions require an explicit ADR and must not be made incidentally during feature work.
