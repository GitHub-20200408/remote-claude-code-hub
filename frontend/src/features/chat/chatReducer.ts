import type {
  ChatCommandName,
  ChatCommandResult,
  ChatEvent,
  CompletedPayload,
  ToolResultPayload,
} from '../../services/websocket/chatConnection'

export interface UserChatItem {
  kind: 'user'
  id: string
  clientMessageId: string
  claudeMessageId?: string
  text: string
  timestamp: string
}

export interface AssistantChatItem {
  kind: 'assistant'
  id: string
  messageId: string
  blockIndex: number
  text: string
  timestamp: string
}

export interface ToolChatItem {
  kind: 'tool'
  id: string
  messageId: string
  blockIndex: number
  toolUseId: string
  name: string
  input: unknown
  result?: ToolResultPayload
  interrupted?: boolean
  timestamp: string
}

export interface ErrorChatItem {
  kind: 'error'
  id: string
  code: string
  message: string
  retryable: boolean
  timestamp: string
}

export interface CommandResultChatItem {
  kind: 'command_result'
  id: string
  clientCommandId: string
  command: ChatCommandName
  status: string
  result?: ChatCommandResult
  error?: {
    code: string
    message: string
  }
  timestamp: string
}

export type ChatItem = UserChatItem | AssistantChatItem | ToolChatItem | ErrorChatItem | CommandResultChatItem

export interface ChatState {
  sessionId: string
  items: ChatItem[]
  seenEventIds: ReadonlySet<string>
  pendingResults: Readonly<Record<string, ToolResultPayload>>
  lastSequence: number
  sequenceGap: boolean
  generating: boolean
  status: string
  model: string | null
  completion: CompletedPayload | null
}

export type ChatAction =
  | { type: 'reset' }
  | { type: 'event'; event: ChatEvent }

export function createInitialChatState(sessionId: string): ChatState {
  return {
    sessionId,
    items: [],
    seenEventIds: new Set(),
    pendingResults: {},
    lastSequence: 0,
    sequenceGap: false,
    generating: false,
    status: 'idle',
    model: null,
    completion: null,
  }
}

function upsertBlock(items: ChatItem[], next: AssistantChatItem | ToolChatItem): ChatItem[] {
  const existingIndex = items.findIndex((item) => item.id === next.id)
  if (existingIndex >= 0) {
    const updated = [...items]
    updated[existingIndex] = next
    return updated
  }

  const insertBefore = items.findIndex((item) => (
    (item.kind === 'assistant' || item.kind === 'tool')
    && item.messageId === next.messageId
    && item.blockIndex > next.blockIndex
  ))
  if (insertBefore < 0) return [...items, next]
  return [...items.slice(0, insertBefore), next, ...items.slice(insertBefore)]
}

export function chatReducer(state: ChatState, action: ChatAction): ChatState {
  if (action.type === 'reset') return createInitialChatState(state.sessionId)

  const event = action.event
  if (event.session_id !== state.sessionId || state.seenEventIds.has(event.event_id)) return state
  if (event.sequence !== undefined) {
    if (event.sequence <= state.lastSequence) return state
    if (event.sequence !== state.lastSequence + 1) {
      return { ...state, sequenceGap: true }
    }
  }

  const lastSequence = event.sequence ?? state.lastSequence
  const seenEventIds = new Set(state.seenEventIds)
  seenEventIds.add(event.event_id)
  const next = { ...state, lastSequence, seenEventIds, sequenceGap: false }

  switch (event.type) {
    case 'user_message':
      return {
        ...next,
        generating: true,
        completion: null,
        items: [...state.items, {
          kind: 'user',
          id: `user:${event.event_id}`,
          clientMessageId: event.payload.client_message_id,
          claudeMessageId: event.payload.claude_message_id,
          text: event.payload.text,
          timestamp: event.timestamp,
        }],
      }
    case 'assistant_message':
      return {
        ...next,
        items: upsertBlock(state.items, {
          kind: 'assistant',
          id: `assistant:${event.payload.message_id}:${event.payload.block_index}`,
          messageId: event.payload.message_id,
          blockIndex: event.payload.block_index,
          text: event.payload.text,
          timestamp: event.timestamp,
        }),
      }
    case 'tool_call': {
      const toolUseId = event.payload.tool_use_id
      const pendingResults = { ...state.pendingResults }
      const result = pendingResults[toolUseId]
      delete pendingResults[toolUseId]
      return {
        ...next,
        pendingResults,
        items: upsertBlock(state.items, {
          kind: 'tool',
          id: `tool:${toolUseId}`,
          messageId: event.payload.message_id,
          blockIndex: event.payload.block_index,
          toolUseId,
          name: event.payload.name,
          input: event.payload.input,
          result,
          timestamp: event.timestamp,
        }),
      }
    }
    case 'tool_result': {
      const toolUseId = event.payload.tool_use_id
      const toolIndex = state.items.findIndex((item) => item.kind === 'tool' && item.toolUseId === toolUseId)
      if (toolIndex < 0) {
        return {
          ...next,
          pendingResults: { ...state.pendingResults, [toolUseId]: event.payload },
        }
      }
      const items = [...state.items]
      const tool = items[toolIndex]
      if (tool.kind !== 'tool') return next
      items[toolIndex] = { ...tool, result: event.payload }
      return { ...next, items }
    }
    case 'status_change':
      return {
        ...next,
        status: event.payload.status,
        model: event.payload.model ?? state.model,
        generating: event.payload.status === 'generating'
          ? true
          : event.payload.status === 'idle'
            ? false
            : state.generating,
      }
    case 'error': {
      const fatal = !event.payload.retryable
      const items = fatal
        ? state.items.map((item) => item.kind === 'tool' && !item.result ? { ...item, interrupted: true } : item)
        : state.items
      return {
        ...next,
        generating: fatal ? false : state.generating,
        status: fatal ? 'error' : state.status,
        items: [...items, {
          kind: 'error',
          id: `error:${event.event_id}`,
          code: event.payload.code,
          message: event.payload.message,
          retryable: event.payload.retryable,
          timestamp: event.timestamp,
        }],
      }
    }
    case 'completed':
      return { ...next, generating: false, completion: event.payload }
    case 'command_result': {
      const result = event.payload.result
      const model = event.payload.command === 'model'
        && event.payload.status === 'success'
        && result && 'model' in result && typeof result.model === 'string'
        ? result.model
        : state.model
      return {
        ...next,
        model,
        items: [...state.items, {
          kind: 'command_result',
          id: `command:${event.event_id}`,
          clientCommandId: event.payload.client_command_id,
          command: event.payload.command,
          status: event.payload.status,
          result: event.payload.result,
          error: event.payload.error,
          timestamp: event.timestamp,
        }],
      }
    }
    default:
      return next
  }
}
