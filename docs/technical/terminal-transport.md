# Terminal Transport

## Data path

```text
xterm.js
  | JSON control + Binary Frame over WebSocket
  v
Control Plane Terminal Gateway
  | JSON control + Binary Frame over the authenticated Agent WebSocket
  v
Runtime Agent Session Manager / Terminal Manager
  | PTY attach
  v
Agent-managed tmux Session -> Claude Code CLI
```

Browser connections only reach Control Plane. Terminal data never bypasses the Agent connection or goes directly from Browser to tmux.

## Control messages

- `terminal.attach` / `terminal.attached` establishes or resumes a terminal stream.
- `terminal.resize` changes the attached PTY and tmux window, limited to 500 columns by 200 rows.
- `terminal.detach` releases the Browser route without stopping the Agent terminal reader, tmux Session, or Claude process.

Control messages use the common JSON Envelope. Input and output use [Binary Frame v1](../../protocol/terminal/binary-frame.md), with a 20-byte big-endian header, variable-length Session ID, output sequence, and at most 64 KiB payload per frame.

## Authentication and routing

The Browser sends its Terminal Token only in the first `terminal.attach` payload. Control Plane compares it with the token loaded from `browser_auth.token_file` using a constant-time comparison, then removes it before forwarding the attach to the Agent. Tokens are not accepted in URLs, Binary Frames, examples, or logs.

This is a single administrative Terminal credential for V1, not per-user authentication or per-user Session ownership. Full identity and token lifecycle hardening remain Phase 7 work.

Control Plane binds each Browser attachment to the Session and its Host. It rejects input for another Session, output from another Agent, and unknown Session routes. The Agent accepts input only for a locally attached tmux Session. Session state events retain the existing Host ownership check.

## Output cache, replay, and backpressure

- Each Agent terminal stream retains at most 2 MiB of recent output in memory.
- Output sequences start at 1 for each new Agent terminal stream.
- `after_sequence` requests replay newer than the last Browser-applied frame.
- Control Plane buffers at most 2 MiB while an attach response is in flight, then sorts and deduplicates pending output before switching to live forwarding.
- Replayed and live frames with an already applied sequence are discarded.
- Writes have five-second deadlines. Slow or failed connections are closed rather than creating unbounded queues.

`reset=true` means the Browser must clear xterm.js and reset its local sequence to zero before applying output. Reset occurs when the requested sequence is ahead of the Agent stream or older than the retained cache.

## Disconnect and Agent restart

Closing a Browser tab does not stop Claude: the Agent keeps its tmux attach reader and bounded cache alive. Reopening the Browser replays missing output where retained and continues input/output.

An Agent process restart destroys its in-memory cache and terminal stream state. The tmux Session remains. On the next attach, the Agent restores process monitoring, changes the local Session from `unknown` to `running`, attaches a new PTY, and returns `reset=true`. The Browser clears and displays the tmux redraw. Output produced while the Agent was down is not guaranteed beyond the current tmux terminal image.

Stopping a Session kills only its named tmux Session, closes its terminal reader, and preserves the existing stopped-state and command idempotency behavior. Natural pane exit records `pane_dead_status` where available and emits `session.exited`.

Restart is distinct from Reconnect: it is available only for stopped, exited, or failed Sessions. Control Plane closes old Browser attachments, and the Browser opens a fresh Terminal connection after restart. Claude keeps the Session's stable UUID: an existing conversation starts with `--resume <uuid>`, while an empty conversation starts with `--session-id <uuid>`. A history-inspection failure starts no replacement process. The new Agent stream starts at sequence 1; `reset=true` clears xterm before replay. Deleting a Session closes its Browser attachments with a non-retryable error and rejects late output after the Control Plane record is removed. Optional Claude history deletion does not alter Terminal sequence or replay rules.

## Verification

The Phase 4 test layers include:

- Binary Frame malformed-input, limit, and sequence tests in both Go modules and TypeScript.
- Browser Gateway authentication, Host ownership, input Session validation, attach-time ordering, and duplicate suppression.
- Runtime attach, bounded cache, replay, resize, detach, and WebSocket message tests.
- Real Linux tmux process tests covering duplicate create, restart attach, natural exit, and isolated stop.
- Full REST -> Agent -> tmux -> Browser WebSocket tests with deterministic terminal input/output, resize, reconnect, real Agent restart, and real Claude Code output.
- Linux race tests for Control Plane and Runtime Agent Terminal paths.
- Frontend codec, reconnect/reset, rendering, lint, and production-build checks.

Workspace allow-list enforcement, full user identity, TLS deployment, and structured Chat are outside Phase 4.
