import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import type { Host, Workspace } from '../../services/api/client'
import { NewSessionDialog } from '../sessions/NewSessionDialog'
import { NewWorkspaceDialog } from './NewWorkspaceDialog'
import { WorkspacesPage } from './WorkspacesPage'
import { isWorkspaceValid } from './workspaceMeta'

const hosts: Host[] = [
  {
    id: 'host-1',
    agent_id: 'agent-1',
    hostname: 'build-linux',
    os: 'linux',
    architecture: 'amd64',
    agent_version: '0.1.0',
    status: 'online',
    last_seen_at: '2026-12-05T00:00:00Z',
    registered_at: '2026-12-05T00:00:00Z',
  },
  {
    id: 'host-2',
    agent_id: 'agent-2',
    hostname: 'offline-linux',
    os: 'linux',
    architecture: 'arm64',
    agent_version: '0.1.0',
    status: 'offline',
    last_seen_at: '2026-12-05T00:00:00Z',
    registered_at: '2026-12-05T00:00:00Z',
  },
]

const validWorkspace: Workspace = {
  id: 'workspace-1',
  host_id: 'host-1',
  name: 'API service',
  path: '/srv/projects/api',
  created_at: '2026-12-05T00:00:00Z',
  updated_at: '2026-12-05T00:00:00Z',
  last_validated_at: '2026-12-05T00:00:00Z',
  last_validation_error: '',
  last_used_at: '2026-12-05T01:00:00Z',
}

function renderPage(workspaces: Workspace[], validatingID: string | null = null): string {
  return renderToStaticMarkup(
    <WorkspacesPage
      deletingID={null}
      hosts={hosts}
      loading={false}
      validatingID={validatingID}
      workspaces={workspaces}
      onAddWorkspace={() => undefined}
      onRequestDelete={() => undefined}
      onValidate={() => undefined}
    />,
  )
}

describe('WorkspacesPage', () => {
  it('shows host, canonical path, validation state, last use and row actions', () => {
    const invalid = {
      ...validWorkspace,
      id: 'workspace-2',
      name: 'Broken project',
      path: '/srv/projects/broken',
      last_validation_error: 'directory is outside allowed roots',
    }
    const pending = {
      ...validWorkspace,
      id: 'workspace-3',
      name: 'Pending project',
      last_validated_at: undefined,
      last_used_at: undefined,
    }
    const markup = renderPage([validWorkspace, invalid, pending])

    expect(markup).toContain('API service')
    expect(markup).toContain('build-linux')
    expect(markup).toContain('/srv/projects/api')
    expect(markup).toContain('已验证')
    expect(markup).toContain('验证失败')
    expect(markup).toContain('待验证')
    expect(markup).toContain('directory is outside allowed roots')
    expect(markup).toContain('dateTime="2026-12-05T01:00:00Z"')
    expect(markup).toContain('重新验证')
    expect(markup).toContain('Delete')
    expect(isWorkspaceValid(validWorkspace)).toBe(true)
    expect(isWorkspaceValid(invalid)).toBe(false)
    expect(isWorkspaceValid(pending)).toBe(false)
  })

  it('exposes pending operation state and an empty-state creation entry', () => {
    expect(renderPage([validWorkspace], validWorkspace.id)).toContain('验证中…')
    const empty = renderPage([])
    expect(empty).toContain('还没有 Workspace')
    expect(empty).toContain('添加 Workspace')
  })

  it('creates a workspace through an online host without directory browsing', () => {
    const markup = renderToStaticMarkup(
      <NewWorkspaceDialog
        creating={false}
        hosts={hosts}
        open
        onClose={() => undefined}
        onCreate={() => Promise.resolve(true)}
      />,
    )

    expect(markup).toContain('id="workspace-host"')
    expect(markup).toContain('id="workspace-name"')
    expect(markup).toContain('id="workspace-path"')
    expect(markup).toContain('build-linux')
    expect(markup).not.toContain('offline-linux')
    expect(markup).toContain('canonical path')
    expect(markup).not.toContain('浏览目录')
  })
})

describe('NewSessionDialog workspace selection', () => {
  it('loads workspaces for the selected host and removes arbitrary directory input', () => {
    const markup = renderToStaticMarkup(
      <NewSessionDialog
        creating={false}
        hosts={hosts}
        open
        onClose={() => undefined}
        onCreate={() => Promise.resolve(true)}
      />,
    )

    expect(markup).toContain('id="session-host"')
    expect(markup).toContain('id="session-workspace"')
    expect(markup).toContain('持久化 Claude Session')
    expect(markup).toContain('Terminal 与结构化 Chat')
    expect(markup).toContain('正在加载 Workspaces')
    expect(markup).not.toContain('id="working-directory"')
    expect(markup).not.toContain('name="working_directory"')
    expect(markup).toContain('disabled=""')
  })
})
