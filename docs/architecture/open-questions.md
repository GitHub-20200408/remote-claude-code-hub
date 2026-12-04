# Open Questions

These questions remain intentionally unresolved after Phase 3.

| Question | Planned phase | Required evidence or output |
| --- | --- | --- |
| Can Claude Code expose stable structured Chat events? | Phase 6 | Evaluation of official CLI/SDK interfaces and ADR-014; retain Terminal if unstable. |
| What are the Binary Frame magic bytes, byte order, size limit, sequence rules, and extension policy? | Phase 4 | `protocol/terminal/binary-frame.md`, compatibility rules, malformed-frame and backpressure tests. |
| What concurrency and latency targets are realistic? | Phase 7 hardening | Measurements from integration/load tests; no unsupported performance promises. |
| How should bootstrap tokens evolve into per-Agent rotation and revocation? | Phase 7 | Persistent credential design, token hashing/revocation behavior, rotation flow, and security tests. |

Agent-local Session and command persistence use SQLite. ADR-013 resolves the terminal technology choice with tmux; production reattachment and transport behavior are Phase 4 implementation work, not an open storage or technology-selection question.
