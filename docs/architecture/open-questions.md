# Open Questions

These questions remain intentionally unresolved after Phase 6.

| Question | Planned phase | Required evidence or output |
| --- | --- | --- |
| What concurrency and latency targets are realistic? | Phase 7 hardening | Measurements from integration/load tests; no unsupported performance promises. |
| How should bootstrap tokens evolve into per-Agent rotation and revocation? | Phase 7 | Persistent credential design, token hashing/revocation behavior, rotation flow, and security tests. |

Agent-local Session and command persistence use SQLite. ADR-013, Binary Frame v1, and ADR-014 structured Chat are implemented and verified with real Claude Code. Chat replay is limited to events committed by Control Plane; exactly-once delivery across an Agent hard crash is not claimed. Full user identity and per-user Session ownership remain Phase 7 hardening.
