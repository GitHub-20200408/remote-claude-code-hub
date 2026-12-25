// @vitest-environment happy-dom

import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Session } from '../../services/api/client'
import { switchSessionMode } from '../../services/api/client'
import { SessionWorkspace } from './SessionWorkspace'

const panels = vi.hoisted(() => ({
  terminalDispose: vi.fn(),
  chatDispose: vi.fn(),
}))

vi.mock('../../components/terminal/TerminalPanel', () => ({
  TerminalPanel: ({ registerDispose }: { registerDispose: (dispose: () => void) => void }) => {
    registerDispose(panels.terminalDispose)
    return <div data-testid="terminal-panel">Terminal panel</div>
  },
}))

vi.mock('../chat/ChatPanel', () => ({
  ChatPanel: ({ registerDispose }: { registerDispose: (dispose: () => void) => void }) => {
    registerDispose(panels.chatDispose)
    return <div data-testid="chat-panel">Chat panel</div>
  },
}))

vi.mock('../../services/api/client', () => ({
  switchSessionMode: vi.fn(),
}))

const session: Session = {
  id: 'session-1',
  request_id: 'request-1',
  host_id: 'host-1',
  name: 'Demo',
  state: 'running',
  mode: 'terminal',
  working_directory: '/workspace/demo',
  created_at: '2026-12-07T10:00:00Z',
  updated_at: '2026-12-07T10:00:00Z',
}

let container: HTMLDivElement
let root: Root
const switchMock = vi.mocked(switchSessionMode)

beforeEach(() => {
  ;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true
  container = document.createElement('div')
  document.body.appendChild(container)
  root = createRoot(container)
})

afterEach(async () => {
  await act(async () => root.unmount())
  container.remove()
  vi.resetAllMocks()
})

async function render(current = session, onSessionChange = vi.fn(), key?: string) {
  await act(async () => {
    root.render(
      <SessionWorkspace
        deleting={false}
        hostname="build-host"
        key={key}
        restarting={false}
        session={current}
        stopping={false}
        theme="light"
        token="token"
        onDelete={() => undefined}
        onReconnect={() => undefined}
        onRestart={() => undefined}
        onSessionChange={onSessionChange}
        onStop={() => undefined}
      />,
    )
  })
  return onSessionChange
}

async function clickChatTab() {
  const tab = Array.from(container.querySelectorAll<HTMLButtonElement>('button[role="tab"]'))
    .find((button) => button.textContent?.includes('Chat'))
  expect(tab).toBeDefined()
  await act(async () => {
    tab?.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    await Promise.resolve()
  })
}

describe('SessionWorkspace mode switching', () => {
  it('mounts the panel selected by Session.mode and keeps panels mutually exclusive', async () => {
    await render({ ...session, mode: 'chat' })

    expect(container.querySelector('[data-testid="chat-panel"]')).not.toBeNull()
    expect(container.querySelector('[data-testid="terminal-panel"]')).toBeNull()
    expect(switchMock).not.toHaveBeenCalled()
  })

  it('disposes the old socket before switch-mode and mounts the returned mode', async () => {
    const order: string[] = []
    panels.terminalDispose.mockImplementation(() => { order.push('dispose') })
    const switched = { ...session, mode: 'chat' as const }
    switchMock.mockImplementation(async () => {
      order.push('api')
      return switched
    })
    const onSessionChange = await render()

    await clickChatTab()

    expect(order).toEqual(['dispose', 'api'])
    expect(switchMock).toHaveBeenCalledWith('session-1', 'chat')
    expect(onSessionChange).toHaveBeenCalledWith(switched)
    expect(container.querySelector('[data-testid="terminal-panel"]')).toBeNull()
    expect(container.querySelector('[data-testid="chat-panel"]')).not.toBeNull()
  })

  it('unmounts both panels while switching', async () => {
    let resolveSwitch!: (session: Session) => void
    switchMock.mockReturnValue(new Promise<Session>((resolve) => { resolveSwitch = resolve }))
    await render()

    await clickChatTab()

    expect(container.querySelector('[data-testid="terminal-panel"]')).toBeNull()
    expect(container.querySelector('[data-testid="chat-panel"]')).toBeNull()
    expect(container.textContent).toContain('正在停止当前模式并切换到 Chat')
    await act(async () => resolveSwitch({ ...session, mode: 'chat' }))
  })

  it('ignores a late response after another session workspace replaces the requester', async () => {
    let resolveSwitch!: (session: Session) => void
    switchMock.mockReturnValue(new Promise<Session>((resolve) => { resolveSwitch = resolve }))
    const onSessionChange = await render()
    await clickChatTab()

    const other = { ...session, id: 'session-2', name: 'Other session' }
    await render(other, onSessionChange, 'session-2')
    await act(async () => resolveSwitch({ ...session, mode: 'chat' }))

    expect(onSessionChange).not.toHaveBeenCalled()
    expect(container.querySelector('[data-testid="terminal-panel"]')).not.toBeNull()
    expect(container.querySelector('[data-testid="chat-panel"]')).toBeNull()
    expect(container.textContent).toContain('Other session')
  })
})
