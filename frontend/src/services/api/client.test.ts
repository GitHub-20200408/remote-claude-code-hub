import { afterEach, describe, expect, it, vi } from 'vitest'
import { deleteSession, getSession, restartSession, type Session } from './client'

const session: Session = {
  id: 'session-1',
  request_id: 'request-1',
  host_id: 'host-1',
  name: 'Demo',
  state: 'creating',
  working_directory: '/home/q',
  created_at: '2026-12-05T00:00:00Z',
  updated_at: '2026-12-05T00:00:00Z',
}

afterEach(() => vi.unstubAllGlobals())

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
})
