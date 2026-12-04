# Open Questions

These questions remain intentionally unresolved after Phase 0. They must be answered in their planned phases rather than by premature implementation.

| Question | Planned phase | Required evidence or output |
| --- | --- | --- |
| Should terminal persistence use direct PTY or tmux? | Phase 3 | Reproducible PoCs, reconnect/restart results, resource and operational comparison, ADR-013. |
| Can Claude Code expose stable structured Chat events? | Phase 6 | Evaluation of official CLI/SDK interfaces and ADR-014; retain Terminal if unstable. |
| What exact local persistence format supports Agent restart idempotency? | Phase 2 | Agent-local SQLite design, command-record lifecycle, recovery tests, ADR-015. |
| What are the Binary Frame magic bytes, byte order, size limit, sequence rules, and extension policy? | Phase 4 | `protocol/terminal/binary-frame.md`, compatibility rules, malformed-frame and backpressure tests. |
| What concurrency and latency targets are realistic? | Phase 7 hardening | Measurements from integration/load tests; no unsupported performance promises. |
| What registration credentials and rotation flow are operationally simplest and safe? | Phase 1 and Phase 7 | Authentication design, token hashing/revocation behavior, security tests. |

No unresolved question blocks the Phase 0 build or health-check foundation.
