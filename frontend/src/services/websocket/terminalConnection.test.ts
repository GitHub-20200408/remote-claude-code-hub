import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { FRAME_OUTPUT, decodeFrame, encodeFrame } from './codec'
import {
  TerminalConnection,
  reconnectDelay,
  terminalWebSocketUrl,
  type TerminalConnectionStatus,
} from './terminalConnection'

class FakeSocket {
  binaryType: BinaryType = 'blob'
  readyState = 0
  onopen: WebSocket['onopen'] = null
  onclose: WebSocket['onclose'] = null
  onerror: WebSocket['onerror'] = null
  onmessage: WebSocket['onmessage'] = null
  sent: Array<string | ArrayBufferLike | Blob | ArrayBufferView> = []

  open(): void {
    this.readyState = 1
    this.onopen?.call(this as unknown as WebSocket, {} as Event)
  }

  send(data: string | ArrayBufferLike | Blob | ArrayBufferView): void {
    this.sent.push(data)
  }

  close(): void {
    this.readyState = 3
    this.onclose?.call(this as unknown as WebSocket, {} as CloseEvent)
  }

  receiveJSON(type: string, payload: object): void {
    this.onmessage?.call(this as unknown as WebSocket, {
      data: JSON.stringify({ protocol_version: '1.0', type, payload }),
    } as MessageEvent)
  }

  receiveOutput(sequence: bigint, payload: string, sessionId = 'session-1'): void {
    this.onmessage?.call(this as unknown as WebSocket, {
      data: encodeFrame({
        type: FRAME_OUTPUT,
        sessionId,
        sequence,
        payload: new TextEncoder().encode(payload),
      }).buffer,
    } as MessageEvent)
  }

  lastJSON(): { type: string; payload: Record<string, unknown>; protocol_version?: string } {
    const data = this.sent.filter((item): item is string => typeof item === 'string').at(-1)
    return JSON.parse(data ?? '{}')
  }
}

function setup() {
  const sockets: FakeSocket[] = []
  const statuses: TerminalConnectionStatus[] = []
  const errors: Array<string | null> = []
  const output: string[] = []
  const resets = vi.fn()
  const connection = new TerminalConnection({
    sessionId: 'session-1',
    token: 'component-only-secret',
    cols: 100,
    rows: 30,
    url: 'ws://hub.test/ws/terminal',
    socketFactory: () => {
      const socket = new FakeSocket()
      sockets.push(socket)
      return socket
    },
    onStatus: (status) => statuses.push(status),
    onError: (message) => errors.push(message),
    onOutput: (payload) => output.push(new TextDecoder().decode(payload)),
    onReset: resets,
  })
  return { connection, sockets, statuses, errors, output, resets }
}

beforeEach(() => vi.useFakeTimers())
afterEach(() => vi.useRealTimers())

describe('terminal connection', () => {
  it('uses a same-origin ws/wss URL', () => {
    expect(terminalWebSocketUrl({ protocol: 'http:', host: 'hub.test' })).toBe(
      'ws://hub.test/ws/terminal',
    )
    expect(terminalWebSocketUrl({ protocol: 'https:', host: 'hub.test' })).toBe(
      'wss://hub.test/ws/terminal',
    )
  })

  it('attaches first with a complete envelope and credentials only in the payload', () => {
    const { connection, sockets } = setup()
    connection.start()
    sockets[0].open()

    const first = JSON.parse(sockets[0].sent[0] as string)
    expect(first).toMatchObject({
      protocol_version: '1.0',
      type: 'terminal.attach',
      payload: {
        session_id: 'session-1',
        after_sequence: 0,
        cols: 100,
        rows: 30,
        token: 'component-only-secret',
      },
    })
    expect(first.message_id).toBeTruthy()
    expect(first.request_id).toBeTruthy()
    expect(Number.isNaN(Date.parse(first.timestamp))).toBe(false)
    expect(sockets[0].sent).toHaveLength(1)
  })

  it('deduplicates output, handles input/resize, and detaches on disposal', () => {
    const { connection, sockets, output } = setup()
    connection.start()
    const socket = sockets[0]
    socket.open()
    socket.receiveJSON('terminal.attached', {
      session_id: 'session-1',
      reset: false,
      latest_sequence: 2,
    })
    socket.receiveOutput(2n, 'two')
    socket.receiveOutput(1n, 'one')
    socket.receiveOutput(2n, 'duplicate')
    socket.receiveOutput(3n, 'three')

    connection.sendInput('pwd\r')
    connection.resize(120, 40)
    const input = decodeFrame(socket.sent.find((item) => typeof item !== 'string') as ArrayBufferView)
    expect(new TextDecoder().decode(input.payload)).toBe('pwd\r')
    expect(input.sequence).toBe(0n)
    expect(socket.lastJSON()).toMatchObject({
      type: 'terminal.resize',
      payload: { session_id: 'session-1', cols: 120, rows: 40 },
    })
    expect(output).toEqual(['two', 'three'])

    connection.dispose()
    expect(socket.lastJSON()).toMatchObject({
      type: 'terminal.detach',
      payload: { session_id: 'session-1' },
    })
    expect(socket.readyState).toBe(3)
  })

  it('resets both deduplication and after_sequence when an Agent restart requires a redraw', () => {
    const { connection, sockets, output, resets, statuses } = setup()
    connection.start()
    sockets[0].open()
    sockets[0].receiveJSON('terminal.attached', {
      session_id: 'session-1', reset: false, latest_sequence: 7,
    })
    sockets[0].receiveOutput(7n, 'before')
    sockets[0].close()
    expect(statuses.at(-1)).toBe('reconnecting')

    vi.advanceTimersByTime(1_000)
    expect(sockets).toHaveLength(2)
    sockets[1].open()
    expect(sockets[1].lastJSON().payload.after_sequence).toBe(7)
    sockets[1].receiveJSON('terminal.attached', {
      session_id: 'session-1', reset: true, latest_sequence: 0,
    })
    expect(resets).toHaveBeenCalledOnce()

    sockets[1].close()
    vi.advanceTimersByTime(1_000)
    expect(sockets).toHaveLength(3)
    sockets[2].open()
    expect(sockets[2].lastJSON().payload.after_sequence).toBe(0)
    sockets[2].receiveJSON('terminal.attached', {
      session_id: 'session-1', reset: false, latest_sequence: 1,
    })
    sockets[2].receiveOutput(1n, 'redraw')

    expect(output).toEqual(['before', 'redraw'])
    expect(statuses.at(-1)).toBe('connected')
  })

  it('reconnects immediately on demand while preserving the output sequence', () => {
    const { connection, sockets, statuses, errors } = setup()
    connection.start()
    sockets[0].open()
    sockets[0].receiveJSON('terminal.attached', {
      session_id: 'session-1', reset: false, latest_sequence: 1,
    })
    sockets[0].receiveOutput(1n, 'before')

    connection.reconnect()

    expect(sockets).toHaveLength(2)
    expect(sockets[0].readyState).toBe(3)
    sockets[1].open()
    expect(sockets[1].lastJSON()).toMatchObject({
      type: 'terminal.attach',
      payload: { session_id: 'session-1', after_sequence: 1 },
    })
    expect(statuses.at(-1)).toBe('connecting')
    expect(errors.at(-1)).toBeNull()
  })

  it('backs off exponentially up to thirty seconds', () => {
    expect([0, 1, 2, 3, 4, 5, 8].map(reconnectDelay)).toEqual([
      1_000, 2_000, 4_000, 8_000, 16_000, 30_000, 30_000,
    ])
  })

  it('surfaces protocol errors and does not retry non-retryable failures', () => {
    const { connection, sockets, errors, statuses } = setup()
    connection.start()
    sockets[0].open()
    sockets[0].receiveJSON('error', {
      code: 'UNAUTHORIZED', message: 'unauthorized', retryable: false,
    })
    sockets[0].close()
    vi.runAllTimers()

    expect(errors.at(-1)).toBe('UNAUTHORIZED：unauthorized')
    expect(statuses.at(-1)).toBe('error')
    expect(sockets).toHaveLength(1)
  })
})
