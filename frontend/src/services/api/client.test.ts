import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  createSession,
  createWorkspace,
  deleteHost,
  deleteSession,
  deleteWorkspace,
  getSession,
  getWorkspace,
  listHosts,
  listWorkspaces,
  restartSession,
  switchSessionMode,
  validateWorkspace,
  type Session,
  type Workspace,
} from './client'

const session: Session = {
  id: 'session-1',
  request_id: 'request-1',
  host_id: 'host-1',
  workspace_id: 'workspace-1',
  name: 'Demo',
  state: 'creating',
  mode: 'terminal',
  working_directory: '/home/q',
  created_at: '2026-12-05T00:00:00Z',
  updated_at: '2026-12-05T00:00:00Z',
}

const workspace: Workspace = {
  id: 'workspace-1',
  host_id: 'host-1',
  name: 'Demo project',
  path: '/home/q/project',
  created_at: '2026-12-05T00:00:00Z',
  updated_at: '2026-12-05T00:00:00Z',
  last_validated_at: '2026-12-05T00:00:00Z',
  last_validation_error: '',
}

afterEach(() => vi.unstubAllGlobals())

describe('API errors', () => {
  it('uses a nested error message instead of stringifying the error object', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({
      error: { message: 'File Not Found', type: 'not_found_error', code: 404 },
    }), { status: 404, headers: { 'Content-Type': 'application/json' } })))

    await expect(listHosts()).rejects.toThrow('File Not Found')
  })
})

describe('host API', () => {
  it('confirms deletion with an encoded host ID and idempotency key', async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(null, { status: 204 }))
    vi.stubGlobal('fetch', fetchMock)

    await expect(deleteHost('host/1')).resolves.toBeUndefined()
    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe('/api/v1/hosts/host%2F1?confirm=true')
    expect(init.method).toBe('DELETE')
    expect(init.headers['Idempotency-Key']).toMatch(/^req-web-/)
  })
})

describe('session lifecycle API', () => {
  it('loads the latest session state before reconnecting', async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify({ ...session, state: 'exited' }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    }))
    vi.stubGlobal('fetch', fetchMock)

    await expect(getSession('session-1')).resolves.toEqual({ ...session, state: 'exited' })
    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe('/api/v1/sessions/session-1')
    expect(init.method).toBeUndefined()
  })

  it('restarts with an idempotency key', async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify(session), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    }))
    vi.stubGlobal('fetch', fetchMock)

    await expect(restartSession('session-1')).resolves.toEqual(session)
    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe('/api/v1/sessions/session-1/restart')
    expect(init.method).toBe('POST')
    expect(init.headers['Idempotency-Key']).toMatch(/^req-web-/)
  })

  it('accepts an empty 204 response for idempotent deletion', async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(null, { status: 204 }))
    vi.stubGlobal('fetch', fetchMock)

    await expect(deleteSession('session-1', true)).resolves.toBeUndefined()
    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe('/api/v1/sessions/session-1?delete_history=true')
    expect(init.method).toBe('DELETE')
    expect(init.headers['Idempotency-Key']).toBeTruthy()
  })

  it('can retain Claude history while deleting the Hub session', async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(null, { status: 204 }))
    vi.stubGlobal('fetch', fetchMock)

    await expect(deleteSession('session-1', false)).resolves.toBeUndefined()
    const [url] = fetchMock.mock.calls[0]
    expect(url).toBe('/api/v1/sessions/session-1?delete_history=false')
  })

  it('switches mode with an idempotent JSON request and uses the returned session', async () => {
    const switched = { ...session, state: 'running' as const, mode: 'chat' as const }
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify(switched), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    }))
    vi.stubGlobal('fetch', fetchMock)

    await expect(switchSessionMode('session/1', 'chat')).resolves.toEqual(switched)
    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe('/api/v1/sessions/session%2F1/switch-mode')
    expect(init.method).toBe('POST')
    expect(init.headers['Content-Type']).toBe('application/json')
    expect(init.headers['Idempotency-Key']).toMatch(/^req-web-/)
    expect(JSON.parse(init.body)).toEqual({ mode: 'chat' })
  })

  it('creates sessions from a workspace instead of a caller-provided directory', async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify(session), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    }))
    vi.stubGlobal('fetch', fetchMock)

    await expect(createSession({ host_id: 'host-1', name: 'Demo', workspace_id: 'workspace-1' })).resolves.toEqual(session)
    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe('/api/v1/sessions')
    expect(init.method).toBe('POST')
    expect(JSON.parse(init.body)).toEqual({ host_id: 'host-1', name: 'Demo', workspace_id: 'workspace-1' })
    expect(JSON.parse(init.body)).not.toHaveProperty('working_directory')
  })
})

describe('workspace API', () => {
  it('lists workspaces scoped to an encoded host ID', async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify([workspace]), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    }))
    vi.stubGlobal('fetch', fetchMock)

    await expect(listWorkspaces('host/1')).resolves.toEqual([workspace])
    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe('/api/v1/hosts/host%2F1/workspaces')
    expect(init.method).toBeUndefined()
  })

  it('creates a workspace with only name and requested path', async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify(workspace), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    }))
    vi.stubGlobal('fetch', fetchMock)

    await expect(createWorkspace('host-1', { name: 'Demo project', path: '/home/q/project' })).resolves.toEqual(workspace)
    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe('/api/v1/hosts/host-1/workspaces')
    expect(init.method).toBe('POST')
    expect(init.headers['Content-Type']).toBe('application/json')
    expect(init.headers['Idempotency-Key']).toMatch(/^req-web-/)
    expect(JSON.parse(init.body)).toEqual({ name: 'Demo project', path: '/home/q/project' })
  })

  it('gets and revalidates a workspace by encoded ID', async () => {
    const fetchMock = vi.fn().mockImplementation(() => Promise.resolve(new Response(JSON.stringify(workspace), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    })))
    vi.stubGlobal('fetch', fetchMock)

    await expect(getWorkspace('workspace/1')).resolves.toEqual(workspace)
    await expect(validateWorkspace('workspace/1')).resolves.toEqual(workspace)
    expect(fetchMock.mock.calls[0][0]).toBe('/api/v1/workspaces/workspace%2F1')
    expect(fetchMock.mock.calls[1][0]).toBe('/api/v1/workspaces/workspace%2F1/validate')
    expect(fetchMock.mock.calls[1][1].method).toBe('POST')
    expect(fetchMock.mock.calls[1][1].headers['Idempotency-Key']).toMatch(/^req-web-/)
  })

  it('deletes only workspace metadata with an idempotency key', async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(null, { status: 204 }))
    vi.stubGlobal('fetch', fetchMock)

    await expect(deleteWorkspace('workspace-1')).resolves.toBeUndefined()
    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe('/api/v1/workspaces/workspace-1')
    expect(init.method).toBe('DELETE')
    expect(init.headers['Idempotency-Key']).toBeTruthy()
  })
})
