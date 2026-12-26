// @vitest-environment happy-dom

import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { renderToStaticMarkup } from 'react-dom/server'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { HostsPage } from '../features/hosts/HostsPage'
import { SettingsPage } from '../features/settings/SettingsPage'
import type { Host, Session, Workspace } from '../services/api/client'
import { App } from './App'

const offlineHost: Host = {
  id: 'host-1',
  agent_id: 'host-1',
  hostname: 'alpha',
  os: 'linux',
  architecture: 'amd64',
  agent_version: '0.1.0',
  status: 'offline',
  last_seen_at: '2026-12-25T00:00:00Z',
  registered_at: '2026-12-25T00:00:00Z',
}

const onlineHost: Host = { ...offlineHost, id: 'host-2', agent_id: 'host-2', hostname: 'beta', status: 'online' }

const sessions: Session[] = [
  {
    id: 'session-1', request_id: 'request-1', host_id: 'host-1', workspace_id: 'workspace-1',
    name: 'session-alpha', state: 'running', mode: 'terminal', working_directory: '/tmp/alpha',
    created_at: '2026-12-25T00:00:00Z', updated_at: '2026-12-25T00:00:00Z',
  },
  {
    id: 'session-2', request_id: 'request-2', host_id: 'host-2', workspace_id: 'workspace-2',
    name: 'session-beta', state: 'stopped', mode: 'terminal', working_directory: '/tmp/beta',
    created_at: '2026-12-25T00:00:00Z', updated_at: '2026-12-25T00:00:00Z',
  },
]

const workspace: Workspace = {
  id: 'workspace-1', host_id: 'host-1', name: 'Alpha workspace', path: '/tmp/alpha',
  created_at: '2026-12-25T00:00:00Z', updated_at: '2026-12-25T00:00:00Z',
}

describe('App', () => {
  it('renders the Claude-style workspace with real navigation and creation flows', () => {
    const markup = renderToStaticMarkup(<App />)

    expect(markup).toContain('Remote Claude')
    expect(markup).toContain('继续你的工作')
    expect(markup).toContain('Hosts')
    expect(markup).toContain('Sessions')
    expect(markup).toContain('Workspaces')
    expect(markup).toContain('General')
    expect(markup).toContain('Security')
    expect(markup).toContain('New Session')
    expect(markup).not.toContain('停止 Session？')
  })

  it('uses an unsaved password field for the shared Browser Token', () => {
    const markup = renderToStaticMarkup(
      <SettingsPage
        theme="light"
        token="secret"
        view="security"
        onClearToken={() => undefined}
        onThemeChange={() => undefined}
        onTokenChange={() => undefined}
      />,
    )

    expect(markup).toContain('id="terminal-token"')
    expect(markup).toContain('type="password"')
    expect(markup).toContain('autoComplete="off"')
    expect(markup).toContain('Browser Token')
    expect(markup).toContain('Terminal 和 Chat WebSocket')
    expect(markup).toContain('之后建立的 Terminal/Chat 连接')
    expect(markup).toContain('仅保留在当前页面内存，不会保存。')
  })

  it('presents the current product phase, capabilities and access boundary in About', () => {
    const markup = renderToStaticMarkup(
      <SettingsPage
        theme="light"
        token=""
        view="about"
        onClearToken={() => undefined}
        onThemeChange={() => undefined}
        onTokenChange={() => undefined}
      />,
    )

    expect(markup).toContain('V1 · Phase 7 部署基线')
    expect(markup).toContain('Host 与 Workspace 管理')
    expect(markup).toContain('Structured Agent Chat · Slash Commands')
    expect(markup).toContain('Nginx · HTTPS/WSS · systemd 部署资产')
    expect(markup).toContain('SQLite 备份/恢复')
    expect(markup).toContain('多用户身份与细粒度权限待完善')
    expect(markup).toContain('Binary Frame v1')
  })
})

describe('HostsPage deletion entry', () => {
  it('disables online deletion and enables offline deletion with an explanation', () => {
    const markup = renderToStaticMarkup(
      <HostsPage
        deletingID={null}
        hosts={[offlineHost, onlineHost]}
        loading={false}
        sessions={sessions}
        onRequestDelete={() => undefined}
      />,
    )
    const container = document.createElement('div')
    container.innerHTML = markup
    const offlineButton = container.querySelector<HTMLButtonElement>('button[aria-label="删除 alpha"]')
    const onlineButton = container.querySelector<HTMLButtonElement>('button[aria-label="删除 beta"]')

    expect(offlineButton?.disabled).toBe(false)
    expect(onlineButton?.disabled).toBe(true)
    expect(onlineButton?.title).toContain('请先停止 Runtime Agent')
    expect(container.textContent).toContain('待离线后删除')
  })
})

describe('Host deletion flow', () => {
  let container: HTMLDivElement
  let root: Root
  let fetchMock: ReturnType<typeof vi.fn>
  let workspaceRequest: () => Promise<Workspace[]>
  let deleteRequest: () => Promise<Response>

  beforeEach(() => {
    ;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true
    Object.defineProperty(HTMLDialogElement.prototype, 'showModal', {
      configurable: true,
      value: function showModal(this: HTMLDialogElement) { this.open = true },
    })
    Object.defineProperty(HTMLDialogElement.prototype, 'close', {
      configurable: true,
      value: function close(this: HTMLDialogElement) { this.open = false },
    })
    container = document.createElement('div')
    document.body.appendChild(container)
    root = createRoot(container)
    workspaceRequest = async () => [workspace]
    deleteRequest = async () => new Response(null, { status: 204 })
    fetchMock = vi.fn((input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
      const url = String(input)
      if (init?.method === 'DELETE') return deleteRequest()
      if (url === '/api/v1/hosts') return Promise.resolve(jsonResponse([offlineHost, onlineHost]))
      if (url === '/api/v1/sessions') return Promise.resolve(jsonResponse(sessions))
      if (url === '/api/v1/hosts/host-1/workspaces') return workspaceRequest().then((items) => jsonResponse(items))
      return Promise.reject(new Error(`Unexpected request: ${url}`))
    })
    vi.stubGlobal('fetch', fetchMock)
  })

  afterEach(async () => {
    await act(async () => root.unmount())
    container.remove()
    vi.unstubAllGlobals()
  })

  async function flush(): Promise<void> {
    await act(async () => {
      await Promise.resolve()
      await Promise.resolve()
    })
  }

  async function renderApp(): Promise<void> {
    await act(async () => root.render(<App />))
    await flush()
  }

  async function click(button: HTMLButtonElement | null | undefined): Promise<void> {
    if (!button) throw new Error('Button not found')
    await act(async () => {
      button.dispatchEvent(new MouseEvent('click', { bubbles: true }))
      await Promise.resolve()
    })
    await flush()
  }

  async function navigate(label: string): Promise<void> {
    const button = Array.from(container.querySelectorAll<HTMLButtonElement>('button.nav-item'))
      .find((item) => item.querySelector('.nav-label')?.textContent === label)
    await click(button)
  }

  async function openHostDelete(): Promise<void> {
    await click(container.querySelector<HTMLButtonElement>('button[aria-label="删除 alpha"]'))
  }

  function confirmButton(): HTMLButtonElement | undefined {
    return Array.from(container.querySelectorAll<HTMLButtonElement>('dialog button'))
      .find((button) => button.textContent?.includes('删除 Host'))
  }

  function deleteCallCount(): number {
    return fetchMock.mock.calls.filter(([, init]) => (init as RequestInit | undefined)?.method === 'DELETE').length
  }

  it('gates confirmation on workspace loading, ignores late responses, and cleans associated state', async () => {
    let resolveWorkspaces!: (items: Workspace[]) => void
    workspaceRequest = () => new Promise<Workspace[]>((resolve) => { resolveWorkspaces = resolve })
    await renderApp()
    await navigate('Hosts')
    await openHostDelete()

    expect(confirmButton()?.disabled).toBe(true)
    expect(container.textContent).toContain('正在统计关联 Workspaces')
    const cancel = Array.from(container.querySelectorAll<HTMLButtonElement>('dialog button'))
      .find((button) => button.textContent === '取消')
    await click(cancel)
    expect(container.querySelector('dialog')).toBeNull()
    await act(async () => resolveWorkspaces([workspace]))
    expect(container.querySelector('dialog')).toBeNull()
    expect(deleteCallCount()).toBe(0)

    workspaceRequest = async () => [workspace]
    await openHostDelete()
    expect(confirmButton()?.disabled).toBe(false)
    expect(container.textContent).toContain('1 个 Sessions、1 个 Workspaces')
    expect(container.textContent).toContain('1 个 Session 仍标记为 running')
    expect(container.textContent).toContain('不会删除工作目录或 Claude 历史')

    let resolveDelete!: (response: Response) => void
    deleteRequest = () => new Promise<Response>((resolve) => { resolveDelete = resolve })
    const pendingButton = confirmButton()
    await click(pendingButton)
    await click(pendingButton)
    expect(deleteCallCount()).toBe(1)
    expect(pendingButton?.textContent).toContain('正在删除')
    await act(async () => {
      resolveDelete(new Response(null, { status: 204 }))
      await Promise.resolve()
    })
    await flush()

    expect(container.querySelector('dialog')).toBeNull()
    expect(container.querySelector('button[aria-label="删除 alpha"]')).toBeNull()
    expect(container.querySelector('button[aria-label="删除 beta"]')).not.toBeNull()
    await navigate('Sessions')
    expect(container.textContent).not.toContain('session-alpha')
    expect(container.textContent).toContain('session-beta')
  })

  it('keeps confirmation disabled when workspace counts cannot be loaded', async () => {
    workspaceRequest = () => Promise.reject(new Error('workspace count unavailable'))
    await renderApp()
    await navigate('Hosts')
    await openHostDelete()

    expect(confirmButton()?.disabled).toBe(true)
    expect(container.textContent).toContain('workspace count unavailable')
    expect(container.querySelector('button[aria-label="删除 alpha"]')).not.toBeNull()
    expect(deleteCallCount()).toBe(0)
  })

  it('keeps the dialog and host intact after a deletion failure', async () => {
    deleteRequest = async () => jsonResponse({ error: 'HOST_ONLINE' }, 409)
    await renderApp()
    await navigate('Hosts')
    await openHostDelete()
    await click(confirmButton())

    expect(container.querySelector('dialog')).not.toBeNull()
    expect(container.textContent).toContain('删除失败：HOST_ONLINE')
    expect(container.querySelector('button[aria-label="删除 alpha"]')).not.toBeNull()
    expect(confirmButton()?.disabled).toBe(false)
    expect(deleteCallCount()).toBe(1)
  })
})

function jsonResponse(value: unknown, status = 200): Response {
  return new Response(JSON.stringify(value), { status, headers: { 'Content-Type': 'application/json' } })
}
