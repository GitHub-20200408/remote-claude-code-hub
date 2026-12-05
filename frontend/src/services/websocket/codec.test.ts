import { describe, expect, it } from 'vitest'
import {
  FRAME_HEADER_SIZE,
  FRAME_INPUT,
  FRAME_OUTPUT,
  MAX_PAYLOAD_SIZE,
  decodeFrame,
  encodeFrame,
  encodeInputFrame,
} from './codec'

const text = new TextEncoder()

function changed(input: Uint8Array, offset: number, value: number): Uint8Array {
  const copy = input.slice()
  copy[offset] = value
  return copy
}

describe('terminal binary frame codec', () => {
  it('encodes the v1 header, UTF-8 session ID, uint64 sequence, and payload', () => {
    const encoded = encodeFrame({
      type: FRAME_OUTPUT,
      sessionId: '会话-1',
      sequence: 0x01_02_03_04_05_06_07_08n,
      payload: text.encode('hello'),
    })
    const sessionID = text.encode('会话-1')

    expect([...encoded.subarray(0, 8)]).toEqual([0x52, 0x43, 1, 2, 0, sessionID.length, 0, 0])
    expect([...encoded.subarray(8, 16)]).toEqual([1, 2, 3, 4, 5, 6, 7, 8])
    expect(new DataView(encoded.buffer).getUint32(16, false)).toBe(5)
    expect(encoded.byteLength).toBe(FRAME_HEADER_SIZE + sessionID.length + 5)
    expect(decodeFrame(encoded)).toEqual({
      type: FRAME_OUTPUT,
      sessionId: '会话-1',
      sequence: 0x01_02_03_04_05_06_07_08n,
      payload: text.encode('hello'),
    })
  })

  it('encodes terminal input with sequence zero and UTF-8 data', () => {
    const frame = decodeFrame(encodeInputFrame('session-1', 'ls\r\n'))

    expect(frame.type).toBe(FRAME_INPUT)
    expect(frame.sequence).toBe(0n)
    expect(new TextDecoder().decode(frame.payload)).toBe('ls\r\n')
  })

  it('accepts the maximum payload and rejects oversized input', () => {
    const frame = {
      type: FRAME_INPUT,
      sessionId: 'session-1',
      sequence: 0n,
      payload: new Uint8Array(MAX_PAYLOAD_SIZE),
    } as const

    expect(decodeFrame(encodeFrame(frame)).payload.byteLength).toBe(MAX_PAYLOAD_SIZE)
    expect(() => encodeFrame({ ...frame, payload: new Uint8Array(MAX_PAYLOAD_SIZE + 1) })).toThrow(
      '65536',
    )
  })

  it.each([
    ['short header', new Uint8Array(19), 'truncated'],
    ['bad magic', changed(encodeInputFrame('s', 'x'), 0, 0), 'magic'],
    ['unknown version', changed(encodeInputFrame('s', 'x'), 2, 2), 'version'],
    ['flags', changed(encodeInputFrame('s', 'x'), 4, 1), 'flags'],
    ['reserved bytes', changed(encodeInputFrame('s', 'x'), 6, 1), 'reserved'],
    ['unknown type', changed(encodeInputFrame('s', 'x'), 3, 3), 'type'],
    ['empty session ID', changed(encodeInputFrame('s', 'x'), 5, 0), 'session ID'],
  ])('rejects %s', (_name, input, message) => {
    expect(() => decodeFrame(input)).toThrow(message)
  })

  it('rejects truncated and trailing frame data', () => {
    const encoded = encodeInputFrame('session-1', 'abc')
    expect(() => decodeFrame(encoded.slice(0, -1))).toThrow('length')
    expect(() => decodeFrame(new Uint8Array([...encoded, 0]))).toThrow('length')
  })

  it('rejects non-zero input and zero output sequences', () => {
    expect(() =>
      encodeFrame({ type: FRAME_INPUT, sessionId: 's', sequence: 1n, payload: new Uint8Array() }),
    ).toThrow('input sequence')
    expect(() =>
      encodeFrame({ type: FRAME_OUTPUT, sessionId: 's', sequence: 0n, payload: new Uint8Array() }),
    ).toThrow('output sequence')
  })
})
