# Agent Protocol

## Scope

Phase 1 supports Agent authentication, registration, heartbeat, error responses, disconnect handling, and reconnect. Phase 6 adds mode switching and structured Chat. JSON Schema files under `protocol/` are authoritative; this document describes transport behavior rather than replacing those definitions.

## Endpoint and authentication

Runtime Agents initiate a WSS upgrade to `/ws/agent`. The HTTP request must contain:

```text
Authorization: Bearer <token>
```

The Control Plane compares SHA-256 hashes of the configured and provided tokens using constant-time comparison. Missing or invalid credentials receive HTTP 401 before upgrade. If no bootstrap token is configured, the endpoint returns HTTP 503.

Tokens are loaded from external files, never serialized into protocol payloads or written to logs. Phase 1 uses one bootstrap token; per-Agent persistent credentials, revocation, and rotation are Phase 7 work.

## Envelope

Every control message uses protocol version `1.0` and contains:

- `message_id`: non-empty unique message identifier.
- `request_id`: optional correlation identifier. Registration responses copy the registration request identifier.
- `type`: message type.
- `timestamp`: UTC RFC3339 timestamp.
- `payload`: message-specific JSON object.

The Control Plane limits control messages to 64 KiB. Unsupported versions receive `PROTOCOL_VERSION_UNSUPPORTED`; malformed or unknown messages receive `INVALID_MESSAGE`. An unknown message does not terminate an otherwise valid connection.

## Registration sequence

1. Runtime Agent establishes WSS with Bearer authentication.
2. Runtime Agent sends `agent.register` with stable `agent_id`, version, hostname, `linux` OS, architecture, and capabilities.
3. Control Plane validates the payload, marks that connection's Host online, and returns `agent.registered`.
4. The response contains the same `agent_id`, `accepted: true`, and `heartbeat_interval_seconds: 15`.
5. A failed first message, invalid registration, or rejected identity closes the connection. The Agent applies reconnect backoff.

Current Runtime Agents advertise `session`, `terminal`, `chat`, and `workspace` capabilities. Workspace commands use the same envelope and request correlation: `workspace.validate` returns an Agent-resolved canonical path, while `workspace.list` returns configured allow-list roots only.

## Heartbeat sequence

1. Runtime Agent sends `agent.heartbeat` every 15 seconds.
2. Current payload includes `agent_id`, zero `session_count`, and process `uptime_seconds`; resource metrics remain optional.
3. Control Plane verifies that the payload Agent ID matches the registered connection.
4. A valid heartbeat updates `status: online` and `last_seen_at`, then returns `agent.heartbeat.ack`.
5. The Control Plane read deadline is 45 seconds: three missed default heartbeats close the connection and mark the Host offline.

Session and Workspace commands share this control loop. Terminal streaming uses the same authenticated Agent connection with bounded frames and serialized writes; Terminal traffic must not block heartbeat processing.

## Disconnect and reconnect

A socket error, close, or heartbeat timeout marks the Host offline. The Runtime Agent waits using exponential backoff from 1 second to 30 seconds, with 50–100% random jitter, then reconnects and registers again. Accepted registration resets the backoff.

Each Control Plane registration receives a monotonically increasing connection generation. Heartbeat and offline updates must match that generation, preventing an old connection's cleanup from marking a newer connection offline.

Host status is available through:

```text
GET /api/v1/hosts
GET /api/v1/hosts/{host_id}
```

Host, Workspace, and Session records are persistent. Registration triggers Session reconciliation; an offline Host is never interpreted as proof that its remote processes stopped.

## Session mode switching

`session.switch_mode` carries `session_id` and `mode=terminal|chat`; its accepted response includes the resulting mode, state and process ID. Terminal and Chat never run concurrently for one Hub Session. The Agent stops and waits for the old process before starting the target with the same Claude UUID. Same-mode requests are idempotent. An uncertain stop becomes `unknown` without starting a target process; a target start failure persists the target mode and `failed`.

`terminal.attach` and `chat.attach` are subscriptions only. A mode mismatch returns `SESSION_MODE_MISMATCH`; attach never switches or restarts a process.

## Structured Chat

Browser Chat uses `/ws/chat` with `chat.attach`, `chat.send`, `chat.stop`, `chat.commands.list`, `chat.command`, and `chat.detach`. The Browser Token appears only in the initial attach payload and is not forwarded to the Agent. Control Plane verifies Session/Host ownership, then forwards Agent commands over the existing authenticated Agent connection.

- `chat.send` includes `client_message_id` and text. Runtime assigns a canonical Claude user UUID, exposes it as `claude_message_id`, and uses it for checkpoint association. `chat.send.accepted` means the input was written, not that Claude finished.
- `chat.stop` writes an official interrupt control request. `chat.stop.accepted` does not stop the Hub Session or change its PID, mode, UUID, or running state.
- `chat.commands.list` returns the current command and model catalogs. Catalog responses are request-scoped and are not persisted as ChatEvents. Unsupported older endpoints degrade to an empty command UI without disconnecting ordinary Chat.
- `chat.command` carries `client_command_id`, a verified command name, and structured arguments. `chat.command.accepted` only acknowledges acceptance. The final outcome arrives as a persistent `command_result` event with the same client command ID. Repeating an in-flight command shares its result; repeating a completed command returns the cached result without executing it again.
- `/model` uses the official model-switch control and broadcasts the resolved model. `/usage` uses the official usage snapshot; token/cost totals are not represented as subscription limits when rate-limit data is absent.
- `/rewind` requires a real user UUID and explicit confirmation. Runtime performs a file dry-run before actual restoration while blocking new turns and concurrent rewinds. It restores eligible files only; conversation history, Bash changes, and most Subagent edits remain intact.
- Agent `chat.event` is asynchronous and must have an empty `request_id`. Control Plane handles it before command correlation so it cannot consume an accepted response.
- Event types are `user_message`, `assistant_message`, `tool_call`, `tool_result`, `status_change`, `error`, `completed`, and `command_result`. Thinking and partial token events are not exposed. Completion events may include official cost, token, and per-model usage.

Control Plane assigns a monotonically increasing per-Session `sequence`, commits the event before broadcasting, deduplicates `event_id`, and rejects reuse with different content. `chat.attach.after_sequence` is exclusive. Replay plus pre-attach pending events is sorted and deduplicated before live delivery. A cursor beyond the latest sequence requests a reset and full replay. Sequences survive reconnect, mode switches, file restoration, and Agent restart; deleting a Session deletes its ChatEvents. Browser disconnect clears pending command ownership and never automatically resubmits a command whose outcome is unknown.
