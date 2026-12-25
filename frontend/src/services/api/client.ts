export interface Host {
  id: string
  agent_id: string
  hostname: string
  os: string
  architecture: string
  agent_version: string
  status: 'online' | 'offline'
  last_seen_at: string
  registered_at: string
}

export interface Workspace {
  id: string
  host_id: string
  name: string
  path: string
  created_at: string
  updated_at: string
  last_validated_at?: string
  last_validation_error?: string
  last_used_at?: string
}

export interface CreateWorkspaceRequest {
  name: string
  path: string
}

export type SessionState =
  | 'creating'
  | 'running'
  | 'stopping'
  | 'stopped'
  | 'exited'
  | 'failed'
  | 'unknown'

export type SessionMode = 'terminal' | 'chat'

export interface Session {
  id: string
  request_id: string
  host_id: string
  workspace_id?: string
  name: string
  state: SessionState
  mode: SessionMode
  working_directory: string
  process_id?: number
  exit_code?: number
  created_at: string
  updated_at: string
  exited_at?: string
}

export interface CreateSessionRequest {
  host_id: string
  name: string
  workspace_id: string
}

interface APIErrorBody {
  error?: string | {
    message?: string
    code?: string | number
  }
  message?: string
}

let requestSequence = 0

function requestID(): string {
  requestSequence += 1
  const unique = globalThis.crypto?.randomUUID?.() ?? `${Date.now()}-${requestSequence}`
  return `req-web-${unique}`
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(`/api/v1${path}`, init)
  if (!response.ok) {
    let detail: APIErrorBody = {}
    try {
      detail = (await response.json()) as APIErrorBody
    } catch {
      // The control plane may return a plain-text proxy error.
    }
    const nestedError = typeof detail.error === 'object' ? detail.error : undefined
    const message = detail.message
      ?? nestedError?.message
      ?? (typeof detail.error === 'string' ? detail.error : undefined)
      ?? (nestedError?.code !== undefined ? String(nestedError.code) : undefined)
      ?? `请求失败（HTTP ${response.status}）`
    throw new Error(message)
  }
  if (response.status === 204) return undefined as T
  return (await response.json()) as T
}

export function listHosts(signal?: AbortSignal): Promise<Host[]> {
  return request<Host[]>('/hosts', { signal })
}

export function deleteHost(hostId: string): Promise<void> {
  return request<void>(`/hosts/${encodeURIComponent(hostId)}?confirm=true`, {
    method: 'DELETE',
    headers: { 'Idempotency-Key': requestID() },
  })
}

export function listWorkspaces(hostId: string, signal?: AbortSignal): Promise<Workspace[]> {
  return request<Workspace[]>(`/hosts/${encodeURIComponent(hostId)}/workspaces`, { signal })
}

export function createWorkspace(hostId: string, input: CreateWorkspaceRequest): Promise<Workspace> {
  return request<Workspace>(`/hosts/${encodeURIComponent(hostId)}/workspaces`, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'Idempotency-Key': requestID(),
    },
    body: JSON.stringify(input),
  })
}

export function getWorkspace(workspaceId: string, signal?: AbortSignal): Promise<Workspace> {
  return request<Workspace>(`/workspaces/${encodeURIComponent(workspaceId)}`, { signal })
}

export function deleteWorkspace(workspaceId: string): Promise<void> {
  return request<void>(`/workspaces/${encodeURIComponent(workspaceId)}`, {
    method: 'DELETE',
    headers: { 'Idempotency-Key': requestID() },
  })
}

export function validateWorkspace(workspaceId: string): Promise<Workspace> {
  return request<Workspace>(`/workspaces/${encodeURIComponent(workspaceId)}/validate`, {
    method: 'POST',
    headers: { 'Idempotency-Key': requestID() },
  })
}

export function listSessions(signal?: AbortSignal): Promise<Session[]> {
  return request<Session[]>('/sessions', { signal })
}

export function createSession(input: CreateSessionRequest): Promise<Session> {
  return request<Session>('/sessions', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'Idempotency-Key': requestID(),
    },
    body: JSON.stringify(input),
  })
}

export function getSession(sessionId: string, signal?: AbortSignal): Promise<Session> {
  return request<Session>(`/sessions/${encodeURIComponent(sessionId)}`, { signal })
}

export function stopSession(sessionId: string): Promise<Session> {
  return request<Session>(`/sessions/${encodeURIComponent(sessionId)}/stop`, {
    method: 'POST',
    headers: { 'Idempotency-Key': requestID() },
  })
}

export function restartSession(sessionId: string): Promise<Session> {
  return request<Session>(`/sessions/${encodeURIComponent(sessionId)}/restart`, {
    method: 'POST',
    headers: { 'Idempotency-Key': requestID() },
  })
}

export function switchSessionMode(sessionId: string, mode: SessionMode): Promise<Session> {
  return request<Session>(`/sessions/${encodeURIComponent(sessionId)}/switch-mode`, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'Idempotency-Key': requestID(),
    },
    body: JSON.stringify({ mode }),
  })
}

export function deleteSession(sessionId: string, deleteHistory = false): Promise<void> {
  return request<void>(`/sessions/${encodeURIComponent(sessionId)}?delete_history=${deleteHistory}`, {
    method: 'DELETE',
    headers: { 'Idempotency-Key': requestID() },
  })
}
