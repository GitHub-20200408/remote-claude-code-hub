# Architecture Decisions

The V1 baseline fixes the following decisions. Phase 0 introduces no replacement technology and requires no new ADR.

| ADR | Decision | Status | Phase 0 consequence |
| --- | --- | --- | --- |
| ADR-001 | Use a Monorepo | Accepted | Frontend, services, Protocol, deployment, and docs share one repository. |
| ADR-002 | React + TypeScript + Vite | Accepted | Frontend tooling and minimal application use this stack. |
| ADR-003 | Control Plane uses Go | Accepted | Independent Go module with a modular-monolith layout. |
| ADR-004 | Runtime Agent uses Go | Accepted | Independent Go module for each Linux Runtime Host. |
| ADR-005 | SQLite for V1 persistence | Accepted | No schema or storage implementation until the relevant phase. |
| ADR-006 | Agent actively connects to Control Plane | Accepted | No public inbound Agent service is designed. |
| ADR-007 | Use WSS long connections | Accepted | Runtime Agent config accepts absolute WSS URLs; transport is Phase 1. |
| ADR-008 | Protocol is language-independent | Accepted | JSON Schema is authoritative; validation uses fixtures. |
| ADR-009 | Browser terminal uses xterm.js | Accepted | Dependency is installed; UI integration is Phase 4. |
| ADR-010 | Terminal data uses Binary Frame | Direction accepted | No frame implementation in Phase 0. |
| ADR-011 | No microservices in V1 | Accepted | Control Plane remains one modular monolith. |
| ADR-012 | No local filesystem mounting in V1 | Accepted | No mount or remote-filesystem feature is introduced. |
| ADR-013 | Direct PTY versus tmux | Pending PoC | Phase 3 must compare both before selecting one. |
| ADR-014 | Structured Agent Chat interface | Pending validation | No terminal-text parsing or Chat imitation is introduced. |
| ADR-015 | Agent-local Session persistence | Pending refinement | No local storage design is frozen in Phase 0. |

Changes to accepted decisions require an explicit ADR and must not be made incidentally during feature work.
