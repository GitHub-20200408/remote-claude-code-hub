// @vitest-environment happy-dom

import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Session } from '../../services/api/client'
import type {
  ChatCommandsCatalog,
  ChatConnectionOptions,
  ChatEvent,
} from '../../services/websocket/chatConnection'
import { ChatPanel } from './ChatPanel'

const chat = vi.hoisted(() => ({
  options: null as unknown as ChatConnectionOptions,
  send: vi.fn(),
  stopGenerating: vi.fn(),
  executeCommand: vi.fn(),
  reconnect: vi.fn(),
  dispose: vi.fn(),
}))

vi.mock('../../services/websocket/chatConnection', () => ({
  ChatConnection: class {
    constructor(options: ChatConnectionOptions) {
      chat.options = options
    }

    start(): void {
      chat.options.onStatus('connected')
      chat.options.onEvent({
        sequence: 1,
        event_id: 'generating-1',
        session_id: 'session-1',
        type: 'status_change',
        timestamp: '2026-12-07T10:00:00Z',
        payload: { status: 'generating' },
      })
    }

    send(): string | null {
      return chat.send()
    }

    stopGenerating(): boolean {
      return chat.stopGenerating()
    }

    executeCommand(name: string, commandArguments: object): string | null {
      return chat.executeCommand(name, commandArguments)
    }

    reconnect(): void {
      chat.reconnect()
    }

    dispose(): void {
      chat.dispose()
    }
  },
}))

const session: Session = {
  id: 'session-1',
  request_id: 'request-1',
  host_id: 'host-1',
  name: 'Demo',
  state: 'running',
  mode: 'chat',
  working_directory: '/workspace/demo',
  created_at: '2026-12-07T10:00:00Z',
  updated_at: '2026-12-07T10:00:00Z',
}

const catalog: ChatCommandsCatalog = {
  commands: [
    { name: 'model', description: 'Change model', argument_hint: '<model>', aliases: [], builtin: true },
    { name: 'usage', description: 'Show session usage', argument_hint: '', aliases: [], builtin: true },
    { name: 'rewind', description: 'Restore files', argument_hint: '', aliases: [], builtin: true },
  ],
  models: [
    { value: 'sonnet', resolved_model: 'claude-sonnet-4-5', display_name: 'Sonnet', description: 'Balanced' },
    { value: 'opus', resolved_model: 'claude-opus-4-6', display_name: 'Opus', description: 'Capable' },
  ],
}

let container: HTMLDivElement
let root: Root

beforeEach(() => {
  ;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true
  chat.stopGenerating.mockReturnValue(true)
  chat.send.mockReturnValue('client-message-1')
  chat.executeCommand.mockReturnValue('command-1')
  container = document.createElement('div')
  document.body.appendChild(container)
  root = createRoot(container)
})

afterEach(async () => {
  await act(async () => root.unmount())
  container.remove()
  vi.clearAllMocks()
})

async function renderPanel(): Promise<void> {
  await act(async () => {
    root.render(<ChatPanel registerDispose={vi.fn()} session={session} token="token" />)
  })
}

async function emit(event: ChatEvent): Promise<void> {
  await act(async () => {
    chat.options.onEvent(event)
    await Promise.resolve()
  })
}

async function finishGenerating(sequence = 2): Promise<void> {
  await emit({
    sequence,
    event_id: `completed-${sequence}`,
    session_id: 'session-1',
    type: 'completed',
    timestamp: '2026-12-07T10:00:01Z',
    payload: { subtype: 'success', is_error: false, duration_ms: 1000, num_turns: 1 },
  })
}

async function provideCatalog(): Promise<void> {
  await act(async () => {
    chat.options.onCommandsListed?.(catalog)
    await Promise.resolve()
  })
}

async function setDraft(value: string): Promise<void> {
  const textarea = container.querySelector('textarea') as HTMLTextAreaElement
  await act(async () => {
    const valueSetter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')?.set
    valueSetter?.call(textarea, value)
    textarea.dispatchEvent(new Event('input', { bubbles: true }))
    await Promise.resolve()
  })
}

async function pressKey(key: string, isComposing = false): Promise<void> {
  const textarea = container.querySelector('textarea') as HTMLTextAreaElement
  await act(async () => {
    textarea.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, isComposing }))
    await Promise.resolve()
  })
}

async function click(button: HTMLButtonElement): Promise<void> {
  await act(async () => {
    button.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    await Promise.resolve()
  })
}

function buttonWithText(text: string): HTMLButtonElement {
  return Array.from(container.querySelectorAll('button'))
    .find((button) => button.textContent?.includes(text)) as HTMLButtonElement
}

describe('ChatPanel generation controls', () => {
  it('sends only chat.stop and resumes the composer on completed', async () => {
    const registerDispose = vi.fn()
    await act(async () => {
      root.render(<ChatPanel registerDispose={registerDispose} session={session} token="token" />)
    })

    const sendButton = container.querySelector('button[aria-label="Send message"]') as HTMLButtonElement
    expect(sendButton).not.toBeNull()
    expect(sendButton.classList.contains('is-icon-only')).toBe(true)
    expect(sendButton.title).toBe('Send message')
    expect(sendButton.disabled).toBe(true)

    const stopButton = buttonWithText('Stop generating')
    expect(stopButton).toBeDefined()
    expect(container.querySelector('textarea')?.disabled).toBe(false)

    await click(stopButton)
    expect(chat.stopGenerating).toHaveBeenCalledOnce()
    expect(session.state).toBe('running')

    await act(async () => {
      chat.options.onStopAccepted?.()
      await Promise.resolve()
    })
    await finishGenerating()

    expect(container.textContent).not.toContain('Stop generating')
    expect(container.textContent).toContain('Completed · 1.0s · 1 turns')
    expect(chat.dispose).not.toHaveBeenCalled()
    expect(registerDispose).toHaveBeenCalledWith(expect.any(Function))
  })
  it('clears generation controls and interrupts unresolved tools on fatal protocol errors', async () => {
    await renderPanel()
    await emit({
      sequence: 2,
      event_id: 'tool-call-1',
      session_id: 'session-1',
      type: 'tool_call',
      timestamp: '2026-12-07T10:00:01Z',
      payload: {
        message_id: 'message-1', block_index: 0, tool_use_id: 'tool-1',
        name: 'Edit', input: { file_path: '/workspace/demo.ts' },
      },
    })
    expect(container.textContent).toContain('Running')
    expect(container.textContent).toContain('Stop generating')

    await emit({
      sequence: 3,
      event_id: 'protocol-error-1',
      session_id: 'session-1',
      type: 'error',
      timestamp: '2026-12-07T10:00:02Z',
      payload: { code: 'CHAT_PROTOCOL_ERROR', message: 'invalid assistant message', retryable: false },
    })

    expect(container.textContent).toContain('Interrupted')
    expect(container.textContent).toContain('CHAT_PROTOCOL_ERROR')
    expect(container.textContent).not.toContain('Claude is generating')
    expect(container.textContent).not.toContain('Stop generating')
  })
})

describe('ChatPanel slash commands', () => {
  it('selects commands without executing, opens the official model dialog and waits for the final result', async () => {
    await renderPanel()
    await finishGenerating()
    await provideCatalog()

    await setDraft('/mo')
    expect(container.querySelector('[role="listbox"]')).not.toBeNull()
    await pressKey('Enter', true)
    expect(chat.executeCommand).not.toHaveBeenCalled()
    expect((container.querySelector('textarea') as HTMLTextAreaElement).value).toBe('/mo')

    await pressKey('Enter')
    expect(chat.executeCommand).not.toHaveBeenCalled()
    expect((container.querySelector('textarea') as HTMLTextAreaElement).value).toBe('/model ')
    await pressKey('Enter')

    expect(container.querySelector('dialog')).not.toBeNull()
    expect(container.textContent).toContain('选择模型')
    const select = container.querySelector('dialog select') as HTMLSelectElement
    await act(async () => {
      const valueSetter = Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value')?.set
      valueSetter?.call(select, 'opus')
      select.dispatchEvent(new Event('change', { bubbles: true }))
      await Promise.resolve()
    })
    await click(buttonWithText('切换模型'))

    expect(chat.executeCommand).toHaveBeenCalledWith('model', { model: 'opus' })
    expect(chat.send).not.toHaveBeenCalled()
    expect(container.textContent).toContain('正在执行命令，等待最终结果')
    await setDraft('next message')
    expect((container.querySelector('button[aria-label="Send message"]') as HTMLButtonElement).disabled).toBe(true)

    await emit({
      sequence: 3,
      event_id: 'model-result-1',
      session_id: 'session-1',
      type: 'command_result',
      timestamp: '2026-12-08T10:04:02Z',
      payload: {
        client_command_id: 'command-1', command: 'model', status: 'success',
        result: { model: 'claude-opus-4-6' },
      },
    })

    expect(container.textContent).not.toContain('正在执行命令，等待最终结果')
    expect(container.textContent).toContain('Model · claude-opus-4-6')
    expect(container.textContent).toContain('Completed · 1.0s · 1 turns')
    expect((container.querySelector('button[aria-label="Send message"]') as HTMLButtonElement).disabled).toBe(false)
  })

  it('supports usage aliases, Escape, duplicate prevention and local unsupported-command errors', async () => {
    await renderPanel()
    await finishGenerating()
    await provideCatalog()

    await setDraft('/')
    await pressKey('ArrowDown')
    await pressKey('Tab')
    expect((container.querySelector('textarea') as HTMLTextAreaElement).value).toBe('/usage')
    expect(chat.executeCommand).not.toHaveBeenCalled()

    await setDraft('/cost')
    expect(container.querySelector('[role="option"]')?.textContent).toContain('/usage')
    await pressKey('Escape')
    expect(container.querySelector('[role="listbox"]')).toBeNull()
    await pressKey('Enter')
    expect(chat.executeCommand).toHaveBeenCalledWith('usage', {})

    await setDraft('/stats')
    await click(container.querySelector('button[aria-label="Send message"]') as HTMLButtonElement)
    expect(chat.executeCommand).toHaveBeenCalledOnce()

    await emit({
      sequence: 3,
      event_id: 'usage-result-1',
      session_id: 'session-1',
      type: 'command_result',
      timestamp: '2026-12-08T10:05:02Z',
      payload: {
        client_command_id: 'command-1', command: 'usage', status: 'success',
        result: {
          total_cost_usd: 0, total_api_duration_ms: 0, total_duration_ms: 0,
          total_lines_added: 0, total_lines_removed: 0, model_usage: {}, rate_limits_available: false,
        },
      },
    })
    await click(container.querySelector('button[aria-label="Send message"]') as HTMLButtonElement)
    expect(chat.executeCommand).toHaveBeenCalledTimes(2)
    expect(chat.executeCommand).toHaveBeenLastCalledWith('usage', {})

    await emit({
      sequence: 4,
      event_id: 'usage-result-2',
      session_id: 'session-1',
      type: 'command_result',
      timestamp: '2026-12-08T10:05:03Z',
      payload: {
        client_command_id: 'command-1', command: 'usage', status: 'success',
        result: {
          total_cost_usd: 0, total_api_duration_ms: 0, total_duration_ms: 0,
          total_lines_added: 0, total_lines_removed: 0, model_usage: {}, rate_limits_available: false,
        },
      },
    })
    await setDraft('/not-supported')
    await pressKey('Enter')

    expect(chat.executeCommand).toHaveBeenCalledTimes(2)
    expect(chat.send).not.toHaveBeenCalled()
    expect(container.querySelector('[role="alert"]')?.textContent).toContain('不支持的斜杠命令')
  })

  it('clears pending commands and reports unknown results on disconnect', async () => {
    await renderPanel()
    await finishGenerating()
    await provideCatalog()
    await setDraft('/usage')
    await click(container.querySelector('button[aria-label="Send message"]') as HTMLButtonElement)
    expect(container.textContent).toContain('正在执行命令，等待最终结果')

    await act(async () => {
      chat.options.onStatus('reconnecting')
      await Promise.resolve()
    })

    expect(container.textContent).not.toContain('正在执行命令，等待最终结果')
    expect(container.querySelector('[role="alert"]')?.textContent).toContain('命令结果未知')
    expect(chat.executeCommand).toHaveBeenCalledOnce()
    expect(chat.send).not.toHaveBeenCalled()
  })

  it('uses rewind aliases and sends only a confirmed Claude checkpoint UUID', async () => {
    const checkpointId = '7c4f82a6-ef8b-4a25-a77f-2f1d3931d790'
    await renderPanel()
    await emit({
      sequence: 2,
      event_id: 'user-checkpoint',
      session_id: 'session-1',
      type: 'user_message',
      timestamp: '2026-12-08T10:01:00Z',
      payload: { client_message_id: 'client-1', claude_message_id: checkpointId, text: 'Change the demo file' },
    })
    await finishGenerating(3)
    await provideCatalog()

    await setDraft('/undo')
    await pressKey('Enter')
    expect(chat.executeCommand).not.toHaveBeenCalled()
    expect((container.querySelector('textarea') as HTMLTextAreaElement).value).toBe('/rewind')
    await pressKey('Enter')

    expect(container.textContent).toContain('只恢复文件，不回滚对话')
    expect(container.textContent).toContain('Bash 命令和多数 Subagent')
    const radio = container.querySelector('dialog input[type="radio"]') as HTMLInputElement
    await act(async () => {
      radio.dispatchEvent(new MouseEvent('click', { bubbles: true }))
      await Promise.resolve()
    })
    await click(buttonWithText('确认恢复文件'))

    expect(chat.executeCommand).toHaveBeenCalledWith('rewind', {
      user_message_id: checkpointId, confirmed: true,
    })
    expect(chat.send).not.toHaveBeenCalled()
  })

  it('explains when no rewind targets are available', async () => {
    await renderPanel()
    await finishGenerating()
    await provideCatalog()
    await setDraft('/rewind')
    await click(container.querySelector('button[aria-label="Send message"]') as HTMLButtonElement)

    expect(container.textContent).toContain('没有可用的恢复目标')
    expect((buttonWithText('确认恢复文件')).disabled).toBe(true)
    expect(chat.executeCommand).not.toHaveBeenCalled()
  })
})
