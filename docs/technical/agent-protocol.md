# Agent Protocol

## Scope

Phase 1 supports Agent authentication, registration, heartbeat, error responses, disconnect handling, and reconnect. JSON Schema files under `protocol/` are authoritative; this document describes transport behavior rather than replacing those definitions.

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

Current Runtime Agents advertise `session`, `terminal`, and `workspace` capabilities. Workspace commands use the same envelope and request correlation: `workspace.validate` returns an Agent-resolved canonical path, while `workspace.list` returns configured allow-list roots only.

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
