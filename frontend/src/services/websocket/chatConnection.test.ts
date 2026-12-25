import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  ChatConnection,
  chatWebSocketUrl,
  type ChatCommandsCatalog,
  type ChatConnectionStatus,
  type ChatEvent,
} from './chatConnection'

class FakeSocket {
  readyState = 0
  onopen: WebSocket['onopen'] = null
  onclose: WebSocket['onclose'] = null
  onerror: WebSocket['onerror'] = null
  onmessage: WebSocket['onmessage'] = null
  sent: string[] = []

  open(): void {
    this.readyState = 1
    this.onopen?.call(this as unknown as WebSocket, {} as Event)
  }

  send(data: string): void {
    this.sent.push(data)
  }

  close(): void {
    this.readyState = 3
    this.onclose?.call(this as unknown as WebSocket, {} as CloseEvent)
  }

  receiveJSON(type: string, payload: object, requestId = 'request-under-test'): void {
    this.onmessage?.call(this as unknown as WebSocket, {
      data: JSON.stringify({ protocol_version: '1.0', type, request_id: requestId, payload }),
    } as MessageEvent)
  }

  attach(reset = false): void {
    this.receiveJSON('chat.attached', {
      session_id: 'session-1', reset, latest_sequence: 10,
    })
  }

  lastJSON(): { type: string; request_id: string; payload: Record<string, unknown> } {
    return JSON.parse(this.sent.at(-1) ?? '{}')
  }

  jsonMessages(): Array<{ type: string; request_id: string; payload: Record<string, unknown> }> {
    return this.sent.map((data) => JSON.parse(data))
  }
}

function userEvent(sequence: number, eventId = `event-${sequence}`): ChatEvent {
  return {
    sequence,
    event_id: eventId,
    session_id: 'session-1',
    type: 'user_message',
    timestamp: '2026-12-07T10:00:00Z',
    payload: { client_message_id: `client-${sequence}`, text: `message ${sequence}` },
  }
}

function setup() {
  const sockets: FakeSocket[] = []
  const statuses: ChatConnectionStatus[] = []
  const errors: Array<string | null> = []
  const events: ChatEvent[] = []
  const sendAccepted: string[] = []
  const sendRejected = vi.fn()
  const stopRejected = vi.fn()
  const catalogs: ChatCommandsCatalog[] = []
  const commandAccepted: string[] = []
  const commandRejected = vi.fn()
  let stopAccepted = 0
  const resets = vi.fn()
  const connection = new ChatConnection({
    sessionId: 'session-1',
    token: 'component-only-secret',
    url: 'ws://hub.test/ws/chat',
    socketFactory: () => {
      const socket = new FakeSocket()
      sockets.push(socket)
      return socket
    },
    onStatus: (status) => statuses.push(status),
    onError: (message) => errors.push(message),
    onEvent: (event) => events.push(event),
    onReset: resets,
    onSendAccepted: (clientMessageId) => sendAccepted.push(clientMessageId),
    onSendRejected: sendRejected,
    onStopAccepted: () => { stopAccepted += 1 },
    onStopRejected: stopRejected,
    onCommandsListed: (catalog) => catalogs.push(catalog),
    onCommandAccepted: (clientCommandId) => commandAccepted.push(clientCommandId),
    onCommandRejected: commandRejected,
  })
  return {
    connection, sockets, statuses, errors, events, sendAccepted, sendRejected, resets,
    stopAccepted: () => stopAccepted, stopRejected, catalogs, commandAccepted, commandRejected,
  }
}

beforeEach(() => vi.useFakeTimers())
afterEach(() => vi.useRealTimers())

describe('chat connection', () => {
  it('uses the independent same-origin chat endpoint and attaches with a replay cursor', () => {
    expect(chatWebSocketUrl({ protocol: 'http:', host: 'hub.test' })).toBe('ws://hub.test/ws/chat')
    expect(chatWebSocketUrl({ protocol: 'https:', host: 'hub.test' })).toBe('wss://hub.test/ws/chat')

    const { connection, sockets } = setup()
    connection.start()
    sockets[0].open()

    expect(sockets[0].lastJSON()).toMatchObject({
      type: 'chat.attach',
      payload: {
        session_id: 'session-1',
        after_sequence: 0,
        token: 'component-only-secret',
      },
    })
  })

  it('deduplicates events and correlates send/stop acknowledgements independently', () => {
    const { connection, sockets, events, sendAccepted, stopAccepted } = setup()
    connection.start()
    const socket = sockets[0]
    socket.open()
    socket.attach()
    socket.receiveJSON('chat.event', userEvent(1))
    socket.receiveJSON('chat.event', userEvent(1))
    socket.receiveJSON('chat.event', userEvent(2, 'duplicate-event'))
    socket.receiveJSON('chat.event', userEvent(3, 'duplicate-event'))
    expect(events.map((event) => event.event_id)).toEqual(['event-1', 'duplicate-event'])

    const clientMessageId = connection.send('hello')
    const sendRequest = socket.lastJSON()
    expect(clientMessageId).toBeTruthy()
    expect(sendRequest).toMatchObject({
      type: 'chat.send',
      payload: { session_id: 'session-1', client_message_id: clientMessageId, text: 'hello' },
    })
    expect(connection.stopGenerating()).toBe(true)
    const stopRequest = socket.lastJSON()

    socket.receiveJSON('chat.stop.accepted', {
      session_id: 'session-1', accepted: true,
    }, stopRequest.request_id)
    socket.receiveJSON('chat.send.accepted', {
      session_id: 'session-1', accepted: true, client_message_id: clientMessageId,
    }, sendRequest.request_id)

    expect(stopAccepted()).toBe(1)
    expect(sendAccepted).toEqual([clientMessageId])
    connection.dispose()
    expect(socket.lastJSON()).toMatchObject({ type: 'chat.detach', payload: { session_id: 'session-1' } })
  })

  it('preserves the replay cursor across reconnect and clears deduplication on reset', () => {
    const { connection, sockets, events, resets } = setup()
    connection.start()
    sockets[0].open()
    sockets[0].attach()
    sockets[0].receiveJSON('chat.event', userEvent(1))
    sockets[0].close()

    vi.advanceTimersByTime(1_000)
    expect(sockets).toHaveLength(2)
    sockets[1].open()
    expect(sockets[1].lastJSON().payload.after_sequence).toBe(1)
    sockets[1].attach(true)
    expect(resets).toHaveBeenCalledOnce()
    sockets[1].receiveJSON('chat.event', userEvent(1))
    expect(events).toHaveLength(2)
  })

  it('reconnects on a sequence gap without replaying pending sends', () => {
    const { connection, sockets, events, errors } = setup()
    connection.start()
    sockets[0].open()
    sockets[0].attach()
    sockets[0].receiveJSON('chat.event', userEvent(1))
    expect(connection.send('must not be replayed')).toBeTruthy()

    sockets[0].receiveJSON('chat.event', userEvent(3))

    expect(sockets).toHaveLength(2)
    expect(sockets[0].readyState).toBe(3)
    expect(events.map((event) => event.sequence)).toEqual([1])
    expect(errors.at(-1)).toContain('期望 2，收到 3')
    expect(connection.send('offline')).toBeNull()
    sockets[1].open()
    expect(sockets[1].lastJSON().payload.after_sequence).toBe(1)
    expect(sockets[1].jsonMessages().filter((message) => message.type === 'chat.send')).toEqual([])
    sockets[1].attach()
    sockets[1].receiveJSON('chat.event', userEvent(2))
    sockets[1].receiveJSON('chat.event', userEvent(3))
    expect(events.map((event) => event.sequence)).toEqual([1, 2, 3])
  })

  it('settles pending controls when the hub rejects their requests', () => {
    const { connection, sockets, sendRejected, stopRejected, errors, statuses } = setup()
    connection.start()
    const socket = sockets[0]
    socket.open()
    socket.attach()

    expect(connection.send('hello')).toBeTruthy()
    const sendRequest = socket.lastJSON()
    expect(connection.stopGenerating()).toBe(true)
    const stopRequest = socket.lastJSON()
    socket.receiveJSON('error', {
      code: 'CHAT_BUSY', message: 'generation is running', retryable: true,
    }, sendRequest.request_id)
    socket.receiveJSON('error', {
      code: 'CHAT_NOT_GENERATING', message: 'generation is not running', retryable: false,
    }, stopRequest.request_id)

    expect(sendRejected).toHaveBeenCalledOnce()
    expect(stopRejected).toHaveBeenCalledOnce()
    expect(errors.map((error) => error?.split('：')[0])).toContain('CHAT_BUSY')
    expect(statuses.at(-1)).toBe('connected')
    expect(connection.send('next turn')).toBeTruthy()
  })

  it('negotiates command capabilities and treats legacy list errors as empty capabilities', () => {
    const { connection, sockets, catalogs, errors, statuses } = setup()
    connection.start()
    const socket = sockets[0]
    socket.open()
    socket.attach()

    const listRequest = socket.lastJSON()
    expect(listRequest).toMatchObject({ type: 'chat.commands.list', payload: { session_id: 'session-1' } })
    expect(connection.listCommands()).toBe(false)
    socket.receiveJSON('chat.commands.list.result', {
      session_id: 'session-1',
      commands: [{ name: 'model', description: 'Change model', argument_hint: '<model>', aliases: [], builtin: true }],
      models: [{ value: 'sonnet', resolved_model: 'claude-sonnet-4-5', display_name: 'Sonnet', description: 'Balanced' }],
    }, listRequest.request_id)
    expect(catalogs[0].commands[0].name).toBe('model')
    expect(catalogs[0].models[0].resolved_model).toBe('claude-sonnet-4-5')

    expect(connection.listCommands()).toBe(true)
    const secondRequest = socket.lastJSON()
    const errorCount = errors.length
    socket.receiveJSON('error', {
      code: 'COMMAND_UNSUPPORTED', message: 'unknown message type', retryable: false,
    }, secondRequest.request_id)
    expect(catalogs.at(-1)).toEqual({ commands: [], models: [] })
    expect(errors).toHaveLength(errorCount)
    expect(statuses.at(-1)).toBe('connected')

    expect(connection.listCommands()).toBe(true)
    socket.receiveJSON('error', {
      code: 'INVALID_MESSAGE', message: 'legacy agent', retryable: false,
    }, socket.lastJSON().request_id)
    expect(catalogs.at(-1)).toEqual({ commands: [], models: [] })
    expect(statuses.at(-1)).toBe('connected')
  })

  it('keeps commands pending after acceptance and settles them only on the final event', () => {
    const { connection, sockets, events, errors, commandAccepted, commandRejected } = setup()
    connection.start()
    const socket = sockets[0]
    socket.open()
    socket.attach()

    const clientCommandId = connection.executeCommand('model', { model: 'sonnet' })
    const commandRequest = socket.lastJSON()
    expect(clientCommandId).toBeTruthy()
    expect(commandRequest).toMatchObject({
      type: 'chat.command',
      payload: {
        session_id: 'session-1', client_command_id: clientCommandId,
        name: 'model', arguments: { model: 'sonnet' },
      },
    })
    socket.receiveJSON('chat.command.accepted', {
      session_id: 'session-1', accepted: true, client_command_id: clientCommandId,
    }, commandRequest.request_id)
    expect(commandAccepted).toEqual([clientCommandId])
    expect(commandRejected).not.toHaveBeenCalled()

    socket.receiveJSON('chat.event', {
      sequence: 1,
      event_id: 'command-result-1',
      session_id: 'session-1',
      type: 'command_result',
      timestamp: '2026-12-08T10:04:02Z',
      payload: {
        client_command_id: clientCommandId, command: 'model', status: 'success',
        result: { model: 'claude-sonnet-4-5' },
      },
    })
    expect(events).toHaveLength(1)
    socket.close()
    expect(errors.at(-1)).not.toContain('命令结果未知')
  })

  it('clears pending commands on rejection and disconnect without replaying them', () => {
    const { connection, sockets, errors, statuses, commandRejected } = setup()
    connection.start()
    const socket = sockets[0]
    socket.open()
    socket.attach()

    const rejectedId = connection.executeCommand('usage', {})
    const rejectedRequest = socket.lastJSON()
    socket.receiveJSON('error', {
      code: 'CHAT_COMMAND_FAILED', message: 'usage failed', retryable: false,
    }, rejectedRequest.request_id)
    expect(commandRejected).toHaveBeenCalledWith(rejectedId)
    expect(statuses.at(-1)).toBe('connected')

    const pendingId = connection.executeCommand('rewind', {
      user_message_id: '7c4f82a6-ef8b-4a25-a77f-2f1d3931d790', confirmed: true,
    })
    expect(pendingId).toBeTruthy()
    socket.close()
    expect(errors.at(-1)).toContain('命令结果未知')

    vi.advanceTimersByTime(1_000)
    expect(sockets).toHaveLength(2)
    sockets[1].open()
    sockets[1].attach()
    expect(sockets[1].jsonMessages().filter((message) => message.type === 'chat.command')).toEqual([])
  })

  it('does not retry non-retryable protocol failures', () => {
    const { connection, sockets, statuses } = setup()
    connection.start()
    sockets[0].open()
    sockets[0].receiveJSON('error', {
      code: 'UNAUTHORIZED', message: 'unauthorized', retryable: false,
    })
    sockets[0].close()
    vi.runAllTimers()

    expect(statuses.at(-1)).toBe('error')
    expect(sockets).toHaveLength(1)
  })
})
