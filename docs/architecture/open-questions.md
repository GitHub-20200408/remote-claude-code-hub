# Open Questions

These questions remain intentionally unresolved after Phase 4.

| Question | Planned phase | Required evidence or output |
| --- | --- | --- |
| Can Claude Code expose stable structured Chat events? | Phase 6 | Evaluation of official CLI/SDK interfaces and ADR-014; retain Terminal if unstable. |
| What concurrency and latency targets are realistic? | Phase 7 hardening | Measurements from integration/load tests; no unsupported performance promises. |
| How should bootstrap tokens evolve into per-Agent rotation and revocation? | Phase 7 | Persistent credential design, token hashing/revocation behavior, rotation flow, and security tests. |

Agent-local Session and command persistence use SQLite. ADR-013 and Binary Frame v1 are implemented. Full user identity and per-user Session ownership remain Phase 7 hardening rather than an open Terminal transport design question.
