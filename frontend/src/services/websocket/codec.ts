export const FRAME_HEADER_SIZE = 20
export const MAX_PAYLOAD_SIZE = 65_536
export const MAX_SESSION_ID_SIZE = 255

export const FRAME_INPUT = 0x01
export const FRAME_OUTPUT = 0x02

export type FrameType = typeof FRAME_INPUT | typeof FRAME_OUTPUT

export interface TerminalFrame {
  type: FrameType
  sessionId: string
  sequence: bigint
  payload: Uint8Array
}

const utf8Encoder = new TextEncoder()
const utf8Decoder = new TextDecoder('utf-8', { fatal: true })

function validateFrame(frame: TerminalFrame, sessionIdBytes: Uint8Array): void {
  if (sessionIdBytes.length === 0 || sessionIdBytes.length > MAX_SESSION_ID_SIZE) {
    throw new Error('Invalid terminal frame session ID')
  }
  if (frame.payload.byteLength > MAX_PAYLOAD_SIZE) {
    throw new Error('Terminal frame payload exceeds 65536 bytes')
  }
  if (frame.type === FRAME_INPUT && frame.sequence !== 0n) {
    throw new Error('Terminal input sequence must be zero')
  }
  if (frame.type === FRAME_OUTPUT && frame.sequence < 1n) {
    throw new Error('Terminal output sequence must be positive')
  }
  if (frame.sequence < 0n || frame.sequence > 0xffff_ffff_ffff_ffffn) {
    throw new Error('Terminal frame sequence is outside uint64 range')
  }
}

export function encodeFrame(frame: TerminalFrame): Uint8Array {
  const sessionId = utf8Encoder.encode(frame.sessionId)
  validateFrame(frame, sessionId)

  const payloadOffset = FRAME_HEADER_SIZE + sessionId.byteLength
  const encoded = new Uint8Array(payloadOffset + frame.payload.byteLength)
  const view = new DataView(encoded.buffer)

  encoded[0] = 0x52
  encoded[1] = 0x43
  encoded[2] = 0x01
  encoded[3] = frame.type
  encoded[5] = sessionId.byteLength
  view.setBigUint64(8, frame.sequence, false)
  view.setUint32(16, frame.payload.byteLength, false)
  encoded.set(sessionId, FRAME_HEADER_SIZE)
  encoded.set(frame.payload, payloadOffset)

  return encoded
}

export function decodeFrame(input: ArrayBuffer | ArrayBufferView): TerminalFrame {
  const encoded = ArrayBuffer.isView(input)
    ? new Uint8Array(input.buffer, input.byteOffset, input.byteLength)
    : new Uint8Array(input)

  if (encoded.byteLength < FRAME_HEADER_SIZE) {
    throw new Error('Terminal frame is truncated')
  }
  if (encoded[0] !== 0x52 || encoded[1] !== 0x43) {
    throw new Error('Invalid terminal frame magic')
  }
  if (encoded[2] !== 0x01) {
    throw new Error(`Unsupported terminal frame version ${encoded[2]}`)
  }
  if (encoded[4] !== 0 || encoded[6] !== 0 || encoded[7] !== 0) {
    throw new Error('Terminal frame flags and reserved bytes must be zero')
  }

  const type = encoded[3]
  if (type !== FRAME_INPUT && type !== FRAME_OUTPUT) {
    throw new Error(`Unsupported terminal frame type ${type}`)
  }

  const sessionIdLength = encoded[5]
  const view = new DataView(encoded.buffer, encoded.byteOffset, encoded.byteLength)
  const sequence = view.getBigUint64(8, false)
  const payloadLength = view.getUint32(16, false)
  if (sessionIdLength === 0) {
    throw new Error('Terminal frame session ID is empty')
  }
  if (payloadLength > MAX_PAYLOAD_SIZE) {
    throw new Error('Terminal frame payload exceeds 65536 bytes')
  }

  const payloadOffset = FRAME_HEADER_SIZE + sessionIdLength
  if (encoded.byteLength !== payloadOffset + payloadLength) {
    throw new Error('Terminal frame length does not match its header')
  }

  let sessionId: string
  try {
    sessionId = utf8Decoder.decode(encoded.subarray(FRAME_HEADER_SIZE, payloadOffset))
  } catch {
    throw new Error('Terminal frame session ID is not valid UTF-8')
  }

  const frame: TerminalFrame = {
    type,
    sessionId,
    sequence,
    payload: encoded.slice(payloadOffset),
  }
  validateFrame(frame, encoded.subarray(FRAME_HEADER_SIZE, payloadOffset))
  return frame
}

export function encodeInputFrame(sessionId: string, payload: string | Uint8Array): Uint8Array {
  return encodeFrame({
    type: FRAME_INPUT,
    sessionId,
    sequence: 0n,
    payload: typeof payload === 'string' ? utf8Encoder.encode(payload) : payload,
  })
}
