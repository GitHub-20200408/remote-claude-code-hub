import { FRAME_OUTPUT, MAX_PAYLOAD_SIZE, decodeFrame, encodeInputFrame } from './codec'

export type TerminalConnectionStatus =
  | 'connecting'
  | 'connected'
  | 'reconnecting'
  | 'disconnected'
  | 'error'

interface TerminalSize {
  cols: number
  rows: number
}

interface TerminalEnvelope<T> {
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

interface ErrorPayload {
  code: string
  message: string
  retryable: boolean
}

export type TerminalSocket = Pick<
  WebSocket,
  'binaryType' | 'readyState' | 'onopen' | 'onclose' | 'onerror' | 'onmessage' | 'send' | 'close'
>

export interface TerminalConnectionOptions extends TerminalSize {
  sessionId: string
  token: string
  url?: string
  socketFactory?: (url: string) => TerminalSocket
  onStatus: (status: TerminalConnectionStatus) => void
  onError: (message: string | null) => void
  onOutput: (payload: Uint8Array) => void
  onReset: () => void
}

const SOCKET_OPEN = 1

let messageSequence = 0

function messageID(prefix: string): string {
  messageSequence += 1
  const unique = globalThis.crypto?.randomUUID?.() ?? `${Date.now()}-${messageSequence}`
  return `${prefix}-${unique}`
}

export function createEnvelope<T>(type: string, payload: T): TerminalEnvelope<T> {
  return {
    protocol_version: '1.0',
    message_id: messageID('msg'),
    request_id: messageID('req'),
    type,
    timestamp: new Date().toISOString(),
    payload,
  }
}

export function terminalWebSocketUrl(location: Pick<Location, 'protocol' | 'host'>): string {
  const protocol = location.protocol === 'https:' ? 'wss:' : 'ws:'
  return `${protocol}//${location.host}/ws/terminal`
}

export function reconnectDelay(attempt: number): number {
  return Math.min(1_000 * 2 ** attempt, 30_000)
}

export class TerminalConnection {
  private socket: TerminalSocket | null = null
  private size: TerminalSize
  private lastSequence = 0n
  private retryAttempt = 0
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null
  private disposed = false
  private failed = false
  private attached = false
  private readonly socketFactory: (url: string) => TerminalSocket
  private readonly url: string

  constructor(private readonly options: TerminalConnectionOptions) {
    this.size = { cols: options.cols, rows: options.rows }
    this.socketFactory = options.socketFactory ?? ((url) => new WebSocket(url))
    this.url = options.url ?? terminalWebSocketUrl(window.location)
  }

  start(): void {
    if (this.disposed || this.socket) return
    this.options.onStatus(this.retryAttempt === 0 ? 'connecting' : 'reconnecting')
    const socket = this.socketFactory(this.url)
    this.socket = socket
    socket.binaryType = 'arraybuffer'

    socket.onopen = () => {
      if (this.socket !== socket || this.disposed) return
      this.sendEnvelope('terminal.attach', {
        session_id: this.options.sessionId,
        after_sequence: Number(this.lastSequence),
        ...this.size,
        token: this.options.token,
      })
    }

    socket.onmessage = (event) => {
      if (this.socket !== socket || this.disposed) return
      this.receive(event.data as string | ArrayBuffer | Blob)
    }

    socket.onerror = () => {
      if (this.socket !== socket || this.disposed || this.failed) return
      this.options.onError('终端连接失败，正在尝试重新连接。')
    }

    socket.onclose = () => {
      if (this.socket !== socket || this.disposed) return
      this.socket = null
      this.attached = false
      if (this.failed) {
        this.options.onStatus('error')
        return
      }
      this.scheduleReconnect()
    }
  }

  sendInput(data: string): void {
    if (!this.attached || this.socket?.readyState !== SOCKET_OPEN) return
    const payload = new TextEncoder().encode(data)
    for (let offset = 0; offset < payload.byteLength; offset += MAX_PAYLOAD_SIZE) {
      this.socket.send(encodeInputFrame(this.options.sessionId, payload.subarray(offset, offset + MAX_PAYLOAD_SIZE)))
    }
  }

  resize(cols: number, rows: number): void {
    if (cols < 1 || rows < 1) return
    this.size = { cols, rows }
    if (this.socket?.readyState === SOCKET_OPEN) {
      this.sendEnvelope('terminal.resize', { session_id: this.options.sessionId, cols, rows })
    }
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
      this.sendEnvelope('terminal.detach', { session_id: this.options.sessionId })
    }
    const socket = this.socket
    this.socket = null
    socket?.close()
    this.options.token = ''
    this.options.onStatus('disconnected')
  }

  private scheduleReconnect(): void {
    const delay = reconnectDelay(this.retryAttempt)
    this.retryAttempt += 1
    this.options.onStatus('reconnecting')
    this.options.onError(`连接已断开，将在 ${Math.ceil(delay / 1_000)} 秒后重连。`)
    this.reconnectTimer = setTimeout(() => {
      this.reconnectTimer = null
      this.start()
    }, delay)
  }

  private sendEnvelope(type: string, payload: object): void {
    this.socket?.send(JSON.stringify(createEnvelope(type, payload)))
  }

  private receive(data: string | ArrayBuffer | Blob): void {
    try {
      if (typeof data === 'string') {
        this.receiveControl(data)
      } else if (data instanceof ArrayBuffer) {
        this.receiveBinary(data)
      } else {
        void data.arrayBuffer().then((buffer) => {
          if (!this.disposed) this.receive(buffer)
        })
      }
    } catch (error) {
      this.options.onError(error instanceof Error ? error.message : '无法解析终端消息。')
    }
  }

  private receiveControl(data: string): void {
    const message = JSON.parse(data) as TerminalEnvelope<AttachedPayload & ErrorPayload>
    if (message.protocol_version !== '1.0') {
      throw new Error(`不支持的终端协议版本：${message.protocol_version}`)
    }

    if (message.type === 'terminal.attached') {
      if (message.payload.session_id !== this.options.sessionId) {
        throw new Error('终端附着响应的 Session ID 不匹配。')
      }
      if (message.payload.reset) {
        this.lastSequence = 0n
        this.options.onReset()
      }
      this.attached = true
      this.retryAttempt = 0
      this.options.onError(null)
      this.options.onStatus('connected')
      return
    }

    if (message.type === 'error') {
      this.failed = !message.payload.retryable
      this.options.onError(`${message.payload.code}：${message.payload.message}`)
      if (this.failed) this.options.onStatus('error')
      return
    }
  }

  private receiveBinary(data: ArrayBuffer): void {
    const frame = decodeFrame(data)
    if (frame.type !== FRAME_OUTPUT || frame.sessionId !== this.options.sessionId) {
      throw new Error('收到无效或不属于当前 Session 的终端输出。')
    }
    if (frame.sequence <= this.lastSequence) return
    this.lastSequence = frame.sequence
    this.options.onOutput(frame.payload)
  }
}
