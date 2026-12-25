import { describe, expect, it } from 'vitest'
import type { ChatEvent } from '../../services/websocket/chatConnection'
import { chatReducer, createInitialChatState, type ToolChatItem } from './chatReducer'

const base = {
  session_id: 'session-1',
  timestamp: '2026-12-07T10:00:00Z',
}

function user(sequence: number, eventId = `user-${sequence}`, claudeMessageId?: string): ChatEvent {
  return {
    ...base,
    sequence,
    event_id: eventId,
    type: 'user_message',
    payload: { client_message_id: `client-${sequence}`, claude_message_id: claudeMessageId, text: 'hello' },
  }
}

function assistant(sequence: number, blockIndex: number, text: string): ChatEvent {
  return {
    ...base,
    sequence,
    event_id: `assistant-${sequence}`,
    type: 'assistant_message',
    payload: { message_id: 'message-1', block_index: blockIndex, text },
  }
}

function toolCall(sequence: number, blockIndex: number, toolUseId: string): ChatEvent {
  return {
    ...base,
    sequence,
    event_id: `call-${toolUseId}`,
    type: 'tool_call',
    payload: {
      message_id: 'message-1', block_index: blockIndex, tool_use_id: toolUseId,
      name: 'Read', input: { file_path: '/workspace/demo.ts' },
    },
  }
}

function toolResult(sequence: number, toolUseId: string, content: string): ChatEvent {
  return {
    ...base,
    sequence,
    event_id: `result-${toolUseId}`,
    type: 'tool_result',
    payload: { tool_use_id: toolUseId, content, is_error: false },
  }
}

function apply(state = createInitialChatState('session-1'), ...events: ChatEvent[]) {
  return events.reduce((current, event) => chatReducer(current, { type: 'event', event }), state)
}

describe('chat reducer', () => {
  it('ignores foreign sessions, duplicate event IDs and sequence gaps', () => {
    const initial = createInitialChatState('session-1')
    const foreign = { ...user(1), session_id: 'session-2' }
    expect(apply(initial, foreign)).toBe(initial)

    const first = apply(initial, user(1))
    const duplicate: ChatEvent = {
      ...base,
      sequence: 2,
      event_id: 'user-1',
      type: 'user_message',
      payload: { client_message_id: 'other', text: 'changed' },
    }
    expect(apply(first, duplicate)).toBe(first)

    const gapped = apply(first, assistant(3, 0, 'missing predecessor'))
    expect(gapped.sequenceGap).toBe(true)
    expect(gapped.items).toHaveLength(1)
    expect(gapped.lastSequence).toBe(1)
  })

  it('keeps complete assistant content blocks ordered by block index', () => {
    const state = apply(undefined,
      user(1),
      assistant(2, 1, 'second block'),
      assistant(3, 0, 'first block'),
      toolCall(4, 2, 'tool-1'),
    )

    expect(state.items.map((item) => item.kind)).toEqual(['user', 'assistant', 'assistant', 'tool'])
    const blocks = state.items.slice(1)
    expect(blocks.map((item) => item.kind === 'assistant' || item.kind === 'tool' ? item.blockIndex : -1)).toEqual([0, 1, 2])
    expect(state.items[1]).toMatchObject({ text: 'first block' })
  })

  it('pairs tool results by tool_use_id even when a result arrives first', () => {
    const state = apply(undefined,
      user(1),
      toolCall(2, 0, 'tool-a'),
      toolResult(3, 'tool-b', 'early result'),
      toolCall(4, 1, 'tool-b'),
      toolResult(5, 'tool-a', 'late result'),
    )
    const tools = state.items.filter((item): item is ToolChatItem => item.kind === 'tool')

    expect(tools).toHaveLength(2)
    expect(tools[0]).toMatchObject({ toolUseId: 'tool-a', result: { content: 'late result' } })
    expect(tools[1]).toMatchObject({ toolUseId: 'tool-b', result: { content: 'early result' } })
    expect(state.pendingResults).toEqual({})
  })

  it('tracks generation completion without changing the Hub session lifecycle', () => {
    const generating = apply(undefined, user(1), {
      ...base,
      sequence: 2,
      event_id: 'status-generating',
      type: 'status_change',
      payload: { status: 'generating', model: 'claude-sonnet' },
    })
    const ready = apply(generating, {
      ...base,
      sequence: 3,
      event_id: 'status-ready',
      type: 'status_change',
      payload: { status: 'ready', model: 'claude-sonnet' },
    })
    expect(ready.generating).toBe(true)
    const completed = apply(ready, {
      ...base,
      sequence: 4,
      event_id: 'completed-1',
      type: 'completed',
      payload: { subtype: 'success', is_error: false, duration_ms: 1250, num_turns: 1 },
    })

    expect(completed.generating).toBe(false)
    expect(completed.sessionId).toBe('session-1')
    expect(completed.items).toBe(generating.items)
    expect(completed.completion).toMatchObject({ subtype: 'success', duration_ms: 1250, num_turns: 1 })
  })

  it('ends generation and interrupts unresolved tools after a fatal Chat error', () => {
    const state = apply(undefined,
      user(1),
      toolCall(2, 0, 'tool-running'),
      toolCall(3, 1, 'tool-finished'),
      toolResult(4, 'tool-finished', 'done'),
      {
        ...base,
        sequence: 5,
        event_id: 'protocol-error',
        type: 'error',
        payload: { code: 'CHAT_PROTOCOL_ERROR', message: 'invalid assistant message', retryable: false },
      },
    )
    const tools = state.items.filter((item): item is ToolChatItem => item.kind === 'tool')

    expect(state.generating).toBe(false)
    expect(state.status).toBe('error')
    expect(tools[0].interrupted).toBe(true)
    expect(tools[1].interrupted).toBeUndefined()
    expect(tools[1].result?.content).toBe('done')
    expect(state.items.at(-1)).toMatchObject({ kind: 'error', code: 'CHAT_PROTOCOL_ERROR' })
  })

  it('keeps tracking generation for retryable turn errors until completion arrives', () => {
    const state = apply(undefined, user(1), {
      ...base,
      sequence: 2,
      event_id: 'turn-error',
      type: 'error',
      payload: { code: 'CHAT_TURN_FAILED', message: 'turn failed', retryable: true },
    })

    expect(state.generating).toBe(true)
    expect(state.status).not.toBe('error')
  })

  it('stores command results, real model changes and Claude checkpoint IDs', () => {
    const checkpointId = '7c4f82a6-ef8b-4a25-a77f-2f1d3931d790'
    const state = apply(undefined,
      user(1, 'user-with-checkpoint', checkpointId),
      {
        ...base,
        sequence: 2,
        event_id: 'command-result-1',
        type: 'command_result',
        payload: {
          client_command_id: 'command-1', command: 'model', status: 'success',
          result: { model: 'claude-opus-4-6' },
        },
      },
    )

    expect(state.items[0]).toMatchObject({ kind: 'user', claudeMessageId: checkpointId })
    expect(state.items[1]).toMatchObject({
      kind: 'command_result', clientCommandId: 'command-1', command: 'model', status: 'success',
      result: { model: 'claude-opus-4-6' },
    })
    expect(state.model).toBe('claude-opus-4-6')
    expect(state.lastSequence).toBe(2)
  })

  it('advances replay bookkeeping for events it does not render yet', () => {
    const first = apply(undefined, user(1))
    const unknown = {
      ...base,
      sequence: 2,
      event_id: 'future-event',
      type: 'future_event',
      payload: { value: 'ignored safely' },
    } as unknown as ChatEvent
    const state = apply(first, unknown)

    expect(state.lastSequence).toBe(2)
    expect(state.seenEventIds.has('future-event')).toBe(true)
    expect(state.sequenceGap).toBe(false)
    expect(state.items).toHaveLength(1)
  })

  it('resets replay state while retaining the session identity', () => {
    const populated = apply(undefined, user(1))
    const reset = chatReducer(populated, { type: 'reset' })
    expect(reset).toEqual(createInitialChatState('session-1'))
  })
})
