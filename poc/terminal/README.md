# Terminal PTY/tmux PoC

This is the isolated Phase 3 proof of concept. It is a separate Go module and is not imported by the Runtime Agent. Both implementations satisfy the same `terminal.Backend` and `terminal.Session` interfaces, so the business Session Manager does not depend on either terminal technology.

**Result:** all planned Linux scenarios and both real Claude Code startup smoke tests passed. ADR-013 selects tmux for persistent Session terminals; production integration remains Phase 4 scope.

## Scope

The automated suite covers:

1. Terminal creation, input, output, and normal exit.
2. Client disconnect and reconnect while the Agent process remains alive.
3. Actual Agent test-process termination followed by terminal reattachment.
4. Terminal resize from 80x24 to 100x40, verified with `stty` inside the Session.
5. Multiple isolated Sessions.
6. Output history and ANSI escape-sequence recovery, including history after Agent restart where supported.
7. Abnormal child exit detection; direct PTY additionally verifies exit status 7.
8. Three-Session startup latency, process count, resident memory, and cumulative CPU ticks after 1,000 input/output rounds per Session.

The tests use a deterministic helper process. An opt-in smoke test starts the real `claude` executable without automating login or sending prompts. Browser and xterm.js integration are Phase 4 concerns; this PoC verifies the PTY byte stream and ANSI history, not a browser UI.

## Requirements and installation

- Linux x86_64 or ARM64 with Go 1.23 or newer.
- `stty` and `/usr/bin/env` for the deterministic helper.
- `tmux` on `PATH` for the tmux suite.
- Optionally, `claude` on `PATH` for the real Claude Code smoke test.

Use `deploy/install-runtime-tools.sh` for repeatable installation. See [Runtime Host setup](../../docs/technical/runtime-host-setup.md).

## Run

```sh
cd poc/terminal
go test -v -count=1 ./direct-pty
go test -v -count=1 ./tmux
```

Run the real Claude Code startup smoke test only on a configured Linux Runtime Host:

```sh
RCCH_POC_CLAUDE=1 go test -v -count=1 -run TestClaudeCodeStartup ./direct-pty
RCCH_POC_CLAUDE=1 go test -v -count=1 -run TestClaudeCodeStartup ./tmux
```

The resource subtest logs `startup`, `processes`, `rss_kb`, and `cpu_ticks`. CPU ticks are raw Linux scheduler ticks and must only be compared on the same host. Resource counts include the processes backing the Sessions and the tmux server; they exclude the Go test runner and tmux attach clients.

## Test environment

- Ubuntu 22.04, Linux 6.8, x86_64.
- Go 1.27.4.
- tmux 3.2a.
- Claude Code 2.1.336.
- Execution date: 2026-12-04.

## Scenario results

| Scenario | direct PTY | tmux |
| --- | --- | --- |
| Creation, input/output, normal exit | Passed | Passed |
| Client disconnect/reconnect | Passed through the same live Backend | Passed through a new attached client |
| Actual Agent process restart | Passed the expected limitation check: the new Backend returns `terminal.ErrNotFound`; reattachment is unavailable | Passed; a new Agent process attached to the existing Session and continued input/output |
| Output recovery | Passed the expected limitation check: `terminal.ErrUnsupported` because direct PTY has no history store | Passed; `capture-pane` restored prior output and preserved ANSI escape sequences, including after Agent restart |
| Resize 80x24 to 100x40 | Passed | Passed after disabling the tmux status line |
| Multiple isolated Sessions | Passed | Passed with independent named tmux Sessions on an isolated socket |
| Abnormal exit | Passed; exit status 7 preserved | Passed; attach terminated when the pane and Session exited, without assuming child exit-code propagation |
| Real Claude Code startup | Passed | Passed |

Browser disconnect is represented by closing/detaching the terminal client while the Agent stays alive. No Browser WebSocket or xterm.js UI is implemented in this phase. Real Claude Code verification is a startup smoke test, not an automated prompt or account-flow test.

## Resource comparison

Final same-host sample with three live Sessions and 1,000 I/O rounds per Session:

| Metric | direct PTY | tmux | Observed tmux difference |
| --- | ---: | ---: | ---: |
| Startup of three Sessions | 3.576 ms | 21.447 ms | +17.871 ms |
| Backing process count | 3 | 4 | +1 tmux server |
| Resident memory | 13,820 KiB | 19,580 KiB | +5,760 KiB (about 5.6 MiB) |
| Sampled cumulative CPU ticks | 0 | 6 | +6 ticks |

These are PoC smoke measurements, not capacity benchmarks or performance guarantees. Zero sampled direct-PTY ticks means below the sampling resolution, not zero CPU consumption.

## Implementation and operational findings

- Direct PTY is smaller and has no tmux dependency, but a replacement Agent process cannot rediscover the old PTY master. It therefore fails the required restart-reattachment capability.
- tmux adds a server process, package dependency, and higher startup/memory cost, but provides the required persistence and output recovery.
- tmux attach must use a compatible `TERM`; the PoC uses `xterm-256color` because non-interactive SSH may otherwise provide `TERM=dumb`.
- The tmux status line is disabled so an 80x24 client receives an 80x24 pane rather than an 80x23 pane.
- Clients wait for the attach redraw before sending input, avoiding initialization races without arbitrary sleeps.
- Detach and asynchronous PTY close are idempotent; closing an already closed PTY is not treated as a detach failure.

## Decision

ADR-013 selects **tmux** for Phase 4 persistent-terminal integration. The deciding factors are demonstrated Agent-restart reattachment and ANSI history recovery. The measured extra process and approximately 5.6 MiB memory overhead are accepted for these capabilities.

The production Runtime Agent remains unchanged in Phase 3. Phase 4 must integrate tmux through the terminal interface, add bounded output handling, and implement Browser WebSocket, Binary Frame, input/output, resize, permissions, and reconnect behavior. Direct PTY remains a valid PoC reference but is not selected for persistent V1 Sessions.
