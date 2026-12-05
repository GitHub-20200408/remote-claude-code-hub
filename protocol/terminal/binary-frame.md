# Terminal Binary Frame v1

Terminal input and output use one WebSocket binary message per frame. Control messages remain JSON text messages.

## Layout

All integer fields are unsigned and big-endian.

| Offset | Size | Field | Rule |
| ---: | ---: | --- | --- |
| 0 | 2 | Magic | ASCII `RC` (`0x52 0x43`) |
| 2 | 1 | Version | `0x01` |
| 3 | 1 | Type | `0x01` input, `0x02` output |
| 4 | 1 | Flags | Must be zero in v1 |
| 5 | 1 | Session ID length | 1–255 bytes |
| 6 | 2 | Reserved | Must be zero in v1 |
| 8 | 8 | Sequence | Output starts at 1; input must use 0 |
| 16 | 4 | Payload length | 0–65,536 bytes |
| 20 | variable | Session ID | UTF-8 bytes; implementations use printable IDs |
| 20 + ID length | variable | Payload | Raw terminal bytes |

The frame length must equal `20 + session_id_length + payload_length`. Truncated, trailing, overflowing, unknown-version, nonzero-reserved, nonzero-flag, invalid-type, empty-ID, oversized, input-with-nonzero-sequence, and output-with-zero-sequence frames are invalid.

## Limits and backpressure

- Maximum payload: 65,536 bytes.
- Maximum Session ID: 255 bytes.
- Maximum encoded frame: 65,811 bytes.
- Senders use bounded writes with deadlines. Receivers do not create unbounded output queues.
- A slow or failed connection is closed rather than allowing unlimited memory growth.

## Sequence and replay

- Output sequence is monotonic within one Agent terminal stream and starts at 1.
- Input sequence is always 0.
- `terminal.attach.after_sequence` requests outputs newer than the supplied value.
- The Agent maintains at most 2 MiB of recent output per Session in memory.
- `terminal.attached.reset=true` requires the Browser to clear xterm.js and reset its last applied output sequence to 0 before applying replay/live output.
- Reset is required when the requested sequence is ahead of the stream, older than the retained cache, or belongs to a previous Agent process.
- Replayed and live frames are deduplicated by sequence. After an Agent restart, the tmux redraw provides the current terminal image; output produced while the Agent was down is not guaranteed beyond that redraw.

## Compatibility

Readers reject unsupported versions and nonzero reserved/flag bits instead of guessing their meaning. A future version may define flags or a different header. V1 never reuses a Session ID with a restarted output sequence while retaining the old stream identity; reset handles this transition.

## Security and routing

Binary frames do not carry credentials. Browser authentication occurs in the first `terminal.attach` JSON message. Control Plane validates that the frame Session matches the authenticated attachment and that the Session belongs to the connected Agent Host. Agents accept input only for locally attached Sessions. Tokens must never appear in URLs, frames, logs, or fixtures.
