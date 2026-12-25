export type ChatConnectionStatus =
  | 'connecting'
  | 'connected'
  | 'reconnecting'
  | 'disconnected'
  | 'error'

export interface UserMessagePayload {
  client_message_id: string
  claude_message_id?: string
  text: string
}

export interface AssistantMessagePayload {
  message_id: string
  block_index: number
  text: string
}

export interface ToolCallPayload {
  message_id: string
  block_index: number
  tool_use_id: string
  name: string
  input: unknown
}

export interface ToolResultPayload {
  tool_use_id: string
  content: string
  is_error: boolean
}

export interface StatusChangePayload {
  status: string
  model?: string
}

export interface ChatErrorPayload {
  code: string
  message: string
  retryable: boolean
}

export interface CompletedPayload {
  subtype: string
  is_error: boolean
  duration_ms: number
  num_turns: number
  usage?: {
    input_tokens: number
    output_tokens: number
    cache_read_input_tokens: number
    cache_creation_input_tokens: number
  }
  total_cost_usd?: number
  model_usage?: Record<string, ModelUsage>
}

export interface ChatCommandInfo {
  name: string
  description: string
  argument_hint: string
  aliases: string[]
  builtin: boolean
}

export interface ChatModelInfo {
  value: string
  resolved_model: string
  display_name: string
  description: string
}

export interface ChatCommandsCatalog {
  commands: ChatCommandInfo[]
  models: ChatModelInfo[]
}

export type ChatCommandName = 'model' | 'usage' | 'rewind'
export type ChatCommandArguments =
  | { model: string }
  | { user_message_id: string; confirmed: true }
  | Record<string, never>

export interface ModelCommandResult {
  model: string
}

export interface ModelUsage {
  input_tokens?: number
  output_tokens?: number
  cache_creation_input_tokens?: number
  cache_read_input_tokens?: number
  web_search_requests?: number
  cost_usd?: number
  context_window?: number
}

export interface UsageCommandResult {
  total_cost_usd: number
  total_api_duration_ms: number
  total_duration_ms: number
  total_lines_added: number
  total_lines_removed: number
  model_usage: Record<string, ModelUsage>
  subscription_type?: string
  rate_limits_available: boolean
  rate_limits?: unknown
}

export interface NestedUsageCommandResult {
  session: Omit<UsageCommandResult, 'subscription_type' | 'rate_limits_available' | 'rate_limits'>
  subscription_type?: string
  rate_limits_available: boolean
  rate_limits?: unknown
}

export interface RewindCommandResult {
  user_message_id: string
  can_rewind: boolean
  files_changed: string[]
  insertions: number
  deletions: number
  skipped_links: number
}

export type ChatCommandResult = ModelCommandResult | UsageCommandResult | NestedUsageCommandResult | RewindCommandResult

export interface CommandResultPayload {
  client_command_id: string
  command: ChatCommandName
  status: string
  error?: {
    code: string
    message: string
  }
  result?: ChatCommandResult
}

interface ChatEventBase<Type, Payload> {
  sequence?: number
  event_id: string
  session_id: string
  type: Type
  timestamp: string
  payload: Payload
}

export type ChatEvent =
  | ChatEventBase<'user_message', UserMessagePayload>
  | ChatEventBase<'assistant_message', AssistantMessagePayload>
  | ChatEventBase<'tool_call', ToolCallPayload>
  | ChatEventBase<'tool_result', ToolResultPayload>
  | ChatEventBase<'status_change', StatusChangePayload>
  | ChatEventBase<'error', ChatErrorPayload>
  | ChatEventBase<'completed', CompletedPayload>
  | ChatEventBase<'command_result', CommandResultPayload>

interface ChatEnvelope<T> {
  protocol_version: '1.0'
  message_id: string
  request_id: string
  type: string
  timestamp: string
  payload: T
}

interface AttachedPayload {
  session_id: string
  reset: boolean
  latest_sequence: number
}

interface SendAcceptedPayload {
  session_id: string
  accepted: boolean
  client_message_id: string
}

interface StopAcceptedPayload {
  session_id: string
  accepted: boolean
}

interface CommandAcceptedPayload {
  session_id: string
  accepted: boolean
  client_command_id: string
}

interface ErrorPayload {
  code: string
  message: string
  retryable: boolean
}

export type ChatSocket = Pick<
  WebSocket,
  'readyState' | 'onopen' | 'onclose' | 'onerror' | 'onmessage' | 'send' | 'close'
>

export interface ChatConnectionOptions {
  sessionId: string
  token: string
  url?: string
  socketFactory?: (url: string) => ChatSocket
  onStatus: (status: ChatConnectionStatus) => void
  onError: (message: string | null) => void
  onEvent: (event: ChatEvent) => void
  onReset: () => void
  onSendAccepted?: (clientMessageId: string) => void
  onSendRejected?: () => void
  onStopAccepted?: () => void
  onStopRejected?: () => void
  onCommandsListed?: (catalog: ChatCommandsCatalog) => void
  onCommandAccepted?: (clientCommandId: string) => void
  onCommandRejected?: (clientCommandId: string) => void
}

interface PendingRequest {
  type: 'chat.send' | 'chat.stop'
  clientMessageId?: string
}

interface PendingCommand {
  requestId: string
  name: ChatCommandName
}

const SOCKET_OPEN = 1
let messageSequence = 0

function messageID(prefix: string): string {
  messageSequence += 1
  const unique = globalThis.crypto?.randomUUID?.() ?? `${Date.now()}-${messageSequence}`
  return `${prefix}-${unique}`
}

export function createChatEnvelope<T>(type: string, payload: T): ChatEnvelope<T> {
  return {
    protocol_version: '1.0',
    message_id: messageID('msg'),
    request_id: messageID('req'),
    type,
    timestamp: new Date().toISOString(),
    payload,
  }
}

export function chatWebSocketUrl(location: Pick<Location, 'protocol' | 'host'>): string {
  const protocol = location.protocol === 'https:' ? 'wss:' : 'ws:'
  return `${protocol}//${location.host}/ws/chat`
}

export class ChatConnection {
  private socket: ChatSocket | null = null
  private lastSequence = 0
  private seenEventIds = new Set<string>()
  private pending = new Map<string, PendingRequest>()
  private pendingLists = new Set<string>()
  private pendingCommands = new Map<string, PendingCommand>()
  private commandIdsByRequest = new Map<string, string>()
  private commandResultsUnknown = false
  private retryAttempt = 0
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null
  private disposed = false
  private failed = false
  private attached = false
  private readonly socketFactory: (url: string) => ChatSocket
  private readonly url: string

  constructor(private readonly options: ChatConnectionOptions) {
    this.socketFactory = options.socketFactory ?? ((url) => new WebSocket(url))
    this.url = options.url ?? chatWebSocketUrl(window.location)
  }

  start(): void {
    if (this.disposed || this.socket) return
    this.options.onStatus(this.retryAttempt === 0 ? 'connecting' : 'reconnecting')
    const socket = this.socketFactory(this.url)
    this.socket = socket

    socket.onopen = () => {
      if (this.socket !== socket || this.disposed) return
      this.sendEnvelope('chat.attach', {
        session_id: this.options.sessionId,
        after_sequence: this.lastSequence,
        token: this.options.token,
      })
    }

    socket.onmessage = (event) => {
      if (this.socket !== socket || this.disposed) return
      try {
        if (typeof event.data !== 'string') throw new Error('Chat 连接收到了非 JSON 消息。')
        this.receiveControl(event.data)
      } catch (error) {
        this.options.onError(error instanceof Error ? error.message : '无法解析 Chat 消息。')
      }
    }

    socket.onerror = () => {
      if (this.socket !== socket || this.disposed || this.failed) return
      this.options.onError('Chat 连接失败，正在尝试重新连接。')
    }

    socket.onclose = () => {
      if (this.socket !== socket || this.disposed) return
      this.socket = null
      this.attached = false
      this.pending.clear()
      this.pendingLists.clear()
      const commandsLost = this.clearPendingCommands()
      this.commandResultsUnknown = this.commandResultsUnknown || commandsLost
      if (this.failed) {
        if (commandsLost) this.reportError('Chat 连接已断开。')
        this.options.onStatus('error')
        return
      }
      this.scheduleReconnect()
    }
  }

  send(text: string): string | null {
    if (!this.attached || this.socket?.readyState !== SOCKET_OPEN || !text) return null
    const clientMessageId = messageID('client')
    const envelope = createChatEnvelope('chat.send', {
      session_id: this.options.sessionId,
      client_message_id: clientMessageId,
      text,
    })
    this.pending.set(envelope.request_id, { type: 'chat.send', clientMessageId })
    this.socket.send(JSON.stringify(envelope))
    return clientMessageId
  }

  stopGenerating(): boolean {
    if (!this.attached || this.socket?.readyState !== SOCKET_OPEN) return false
    const envelope = createChatEnvelope('chat.stop', { session_id: this.options.sessionId })
    this.pending.set(envelope.request_id, { type: 'chat.stop' })
    this.socket.send(JSON.stringify(envelope))
    return true
  }

  listCommands(): boolean {
    if (!this.attached || this.socket?.readyState !== SOCKET_OPEN || this.pendingLists.size > 0) return false
    const envelope = createChatEnvelope('chat.commands.list', { session_id: this.options.sessionId })
    this.pendingLists.add(envelope.request_id)
    this.socket.send(JSON.stringify(envelope))
    return true
  }

  executeCommand(name: ChatCommandName, arguments_: ChatCommandArguments): string | null {
    if (!this.attached || this.socket?.readyState !== SOCKET_OPEN) return null
    const clientCommandId = messageID('command')
    const envelope = createChatEnvelope('chat.command', {
      session_id: this.options.sessionId,
      client_command_id: clientCommandId,
      name,
      arguments: arguments_,
    })
    this.pendingCommands.set(clientCommandId, { requestId: envelope.request_id, name })
    this.commandIdsByRequest.set(envelope.request_id, clientCommandId)
    this.socket.send(JSON.stringify(envelope))
    return clientCommandId
  }

  reconnect(): void {
    if (this.disposed) return
    if (this.reconnectTimer !== null) {
      clearTimeout(this.reconnectTimer)
      this.reconnectTimer = null
    }
    this.failed = false
    this.attached = false
    this.retryAttempt = 0
    this.pending.clear()
    this.pendingLists.clear()
    this.commandResultsUnknown = this.clearPendingCommands() || this.commandResultsUnknown
    const socket = this.socket
    this.socket = null
    if (socket) {
      socket.onopen = null
      socket.onclose = null
      socket.onerror = null
      socket.onmessage = null
      socket.close()
    }
    this.options.onError(null)
    this.start()
  }

  dispose(): void {
    if (this.disposed) return
    this.disposed = true
    if (this.reconnectTimer !== null) clearTimeout(this.reconnectTimer)
    if (this.socket?.readyState === SOCKET_OPEN) {
      this.sendEnvelope('chat.detach', { session_id: this.options.sessionId })
    }
    const socket = this.socket
    this.socket = null
    this.attached = false
    this.pending.clear()
    this.pendingLists.clear()
    this.clearPendingCommands()
    socket?.close()
    this.options.token = ''
    this.options.onStatus('disconnected')
  }

  private scheduleReconnect(): void {
    const delay = Math.min(1_000 * 2 ** this.retryAttempt, 30_000)
    this.retryAttempt += 1
    this.options.onStatus('reconnecting')
    this.reportError(`连接已断开，将在 ${Math.ceil(delay / 1_000)} 秒后重连。`)
    this.reconnectTimer = setTimeout(() => {
      this.reconnectTimer = null
      this.start()
    }, delay)
  }

  private clearPendingCommands(): boolean {
    const hadPending = this.pendingCommands.size > 0
    this.pendingCommands.clear()
    this.commandIdsByRequest.clear()
    return hadPending
  }

  private reportError(message: string | null): void {
    if (message && this.commandResultsUnknown) {
      this.commandResultsUnknown = false
      this.options.onError(`${message} 命令结果未知，请检查历史记录后手动重试。`)
      return
    }
    this.options.onError(message)
  }

  private sendEnvelope(type: string, payload: object): void {
    this.socket?.send(JSON.stringify(createChatEnvelope(type, payload)))
  }

  private receiveControl(data: string): void {
    const message = JSON.parse(data) as ChatEnvelope<
      AttachedPayload & SendAcceptedPayload & StopAcceptedPayload & CommandAcceptedPayload
      & ErrorPayload & ChatCommandsCatalog & ChatEvent
    >
    if (message.protocol_version !== '1.0') {
      throw new Error(`不支持的 Chat 协议版本：${message.protocol_version}`)
    }

    if (message.type === 'chat.attached') {
      if (message.payload.session_id !== this.options.sessionId) {
        throw new Error('Chat 附着响应的 Session ID 不匹配。')
      }
      if (message.payload.reset) {
        this.lastSequence = 0
        this.seenEventIds.clear()
        this.options.onReset()
      }
      this.attached = true
      this.retryAttempt = 0
      if (this.commandResultsUnknown) this.reportError('Chat 已重新连接。')
      else this.options.onError(null)
      this.options.onStatus('connected')
      this.listCommands()
      return
    }

    if (message.type === 'chat.event') {
      this.receiveEvent(message.payload as unknown as ChatEvent)
      return
    }

    if (message.type === 'chat.send.accepted') {
      const pending = this.pending.get(message.request_id)
      if (!pending || pending.type !== 'chat.send') return
      const payload = message.payload as SendAcceptedPayload
      if (payload.session_id !== this.options.sessionId || payload.client_message_id !== pending.clientMessageId) {
        throw new Error('Chat send 确认与当前请求不匹配。')
      }
      this.pending.delete(message.request_id)
      if (!payload.accepted) throw new Error('Chat 消息未被接受。')
      this.options.onSendAccepted?.(payload.client_message_id)
      return
    }

    if (message.type === 'chat.stop.accepted') {
      const pending = this.pending.get(message.request_id)
      if (!pending || pending.type !== 'chat.stop') return
      const payload = message.payload as StopAcceptedPayload
      if (payload.session_id !== this.options.sessionId) {
        throw new Error('Chat stop 确认的 Session ID 不匹配。')
      }
      this.pending.delete(message.request_id)
      if (!payload.accepted) throw new Error('Stop generating 请求未被接受。')
      this.options.onStopAccepted?.()
      return
    }

    if (message.type === 'chat.commands.list.result') {
      if (!this.pendingLists.delete(message.request_id)) return
      const payload = message.payload as ChatCommandsCatalog & { session_id: string }
      if (payload.session_id !== this.options.sessionId) {
        throw new Error('Chat 命令目录的 Session ID 不匹配。')
      }
      this.options.onCommandsListed?.({ commands: payload.commands, models: payload.models })
      return
    }

    if (message.type === 'chat.command.accepted') {
      const clientCommandId = this.commandIdsByRequest.get(message.request_id)
      if (!clientCommandId) return
      const payload = message.payload as CommandAcceptedPayload
      if (payload.session_id !== this.options.sessionId || payload.client_command_id !== clientCommandId) {
        throw new Error('Chat command 确认与当前请求不匹配。')
      }
      if (!payload.accepted) {
        this.commandIdsByRequest.delete(message.request_id)
        this.pendingCommands.delete(clientCommandId)
        this.options.onCommandRejected?.(clientCommandId)
        throw new Error('Chat 命令未被接受。')
      }
      this.options.onCommandAccepted?.(clientCommandId)
      return
    }

    if (message.type === 'error') {
      if (this.pendingLists.delete(message.request_id)) {
        const unsupported = message.payload.code === 'INVALID_MESSAGE' || message.payload.code === 'COMMAND_UNSUPPORTED'
        if (!unsupported) this.options.onError(`${message.payload.code}：${message.payload.message}`)
        this.options.onCommandsListed?.({ commands: [], models: [] })
        return
      }

      const clientCommandId = this.commandIdsByRequest.get(message.request_id)
      if (clientCommandId) {
        this.commandIdsByRequest.delete(message.request_id)
        this.pendingCommands.delete(clientCommandId)
        this.options.onError(`${message.payload.code}：${message.payload.message}`)
        this.options.onCommandRejected?.(clientCommandId)
        return
      }

      const pending = this.pending.get(message.request_id)
      this.options.onError(`${message.payload.code}：${message.payload.message}`)
      if (pending) {
        this.pending.delete(message.request_id)
        if (pending.type === 'chat.send') this.options.onSendRejected?.()
        else this.options.onStopRejected?.()
        return
      }
      this.failed = !message.payload.retryable
      if (this.failed) this.options.onStatus('error')
    }
  }

  private receiveEvent(event: ChatEvent): void {
    if (event.session_id !== this.options.sessionId || !event.event_id) {
      throw new Error('收到无效或不属于当前 Session 的 Chat 事件。')
    }
    if (this.seenEventIds.has(event.event_id)) return

    if (event.sequence !== undefined) {
      if (!Number.isSafeInteger(event.sequence) || event.sequence < 1) {
        throw new Error('Chat 事件序号无效。')
      }
      if (event.sequence <= this.lastSequence) return
      if (event.sequence !== this.lastSequence + 1) {
        const expected = this.lastSequence + 1
        this.reconnect()
        this.reportError(`Chat 事件序号存在缺口（期望 ${expected}，收到 ${event.sequence}），正在重新连接。`)
        return
      }
      this.lastSequence = event.sequence
    }

    this.seenEventIds.add(event.event_id)
    if (event.type === 'command_result') {
      const clientCommandId = event.payload.client_command_id
      const pending = this.pendingCommands.get(clientCommandId)
      if (pending) {
        this.commandIdsByRequest.delete(pending.requestId)
        this.pendingCommands.delete(clientCommandId)
      }
    }
    this.options.onEvent(event)
  }
}
