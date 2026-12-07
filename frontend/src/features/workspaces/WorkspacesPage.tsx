import { EmptyState } from '../../components/common/EmptyState'
import { Icon } from '../../components/common/Icon'
import { LoadingList } from '../../components/common/LoadingList'
import { Badge } from '../../components/ui/Badge'
import { Button } from '../../components/ui/Button'
import type { Host, Workspace } from '../../services/api/client'
import { formatDateTime } from '../../utils/format'
import { isWorkspaceValid } from './workspaceMeta'

interface WorkspacesPageProps {
  hosts: Host[]
  workspaces: Workspace[]
  loading: boolean
  validatingID: string | null
  deletingID: string | null
  onAddWorkspace: () => void
  onValidate: (workspace: Workspace) => void
  onRequestDelete: (workspace: Workspace) => void
}

export function WorkspacesPage({
  hosts,
  workspaces,
  loading,
  validatingID,
  deletingID,
  onAddWorkspace,
  onValidate,
  onRequestDelete,
}: WorkspacesPageProps) {
  const hostNames = new Map(hosts.map((host) => [host.id, host.hostname]))
  const orderedWorkspaces = [...workspaces].sort((left, right) => {
    const hostOrder = (hostNames.get(left.host_id) ?? left.host_id).localeCompare(hostNames.get(right.host_id) ?? right.host_id)
    return hostOrder || left.name.localeCompare(right.name)
  })
  const validCount = workspaces.filter(isWorkspaceValid).length

  return (
    <div className="page workspaces-page">
      <header className="page-header">
        <div>
          <h1>Workspaces</h1>
          <p>管理 Host 上经过验证的项目目录，新 Session 只能从这些 Workspace 启动。</p>
        </div>
        <div className="page-header-actions">
          <span className="quiet-summary">{validCount} 个可用</span>
          <Button onClick={onAddWorkspace} variant="primary"><Icon name="plus" size={17} />Add Workspace</Button>
        </div>
      </header>

      {loading && workspaces.length === 0 ? <LoadingList label="正在加载 Workspaces" /> : orderedWorkspaces.length === 0 ? (
        <EmptyState
          action={<Button onClick={onAddWorkspace} variant="primary">添加 Workspace</Button>}
          description="选择在线 Host 并输入项目绝对路径，Agent 验证目录后即可用于创建 Session。"
          icon="workspaces"
          title="还没有 Workspace"
        />
      ) : (
        <div className="workspace-records">
          <div className="workspace-record-head" aria-hidden="true">
            <span>Workspace / Canonical path</span><span>Host</span><span>验证状态</span><span>最近使用</span><span>操作</span>
          </div>
          <ul>
            {orderedWorkspaces.map((workspace) => {
              const valid = isWorkspaceValid(workspace)
              const validating = validatingID === workspace.id
              const deleting = deletingID === workspace.id
              const busy = validating || deleting
              return (
                <li className="workspace-record" key={workspace.id}>
                  <div className="workspace-record-main">
                    <span className="record-icon" aria-hidden="true"><Icon name="workspaces" /></span>
                    <div>
                      <h2>{workspace.name}</h2>
                      <code title={workspace.path}>{workspace.path}</code>
                    </div>
                  </div>
                  <span className="workspace-host-name">{hostNames.get(workspace.host_id) ?? workspace.host_id}</span>
                  <div className="workspace-validation">
                    <Badge dot tone={valid ? 'success' : workspace.last_validation_error ? 'danger' : 'warning'}>
                      {valid ? '已验证' : workspace.last_validation_error ? '验证失败' : '待验证'}
                    </Badge>
                    {workspace.last_validation_error && (
                      <span className="workspace-validation-error" title={workspace.last_validation_error}>
                        {workspace.last_validation_error}
                      </span>
                    )}
                  </div>
                  <time className="workspace-record-time" dateTime={workspace.last_used_at}>{formatDateTime(workspace.last_used_at)}</time>
                  <div className="workspace-record-actions">
                    <Button
                      className={validating ? 'is-loading' : ''}
                      disabled={busy}
                      onClick={() => onValidate(workspace)}
                      size="small"
                      variant="secondary"
                    >
                      <Icon name="refresh" size={14} />{validating ? '验证中…' : '重新验证'}
                    </Button>
                    <Button
                      aria-label={`删除 ${workspace.name}`}
                      className="delete-button"
                      disabled={busy}
                      onClick={() => onRequestDelete(workspace)}
                      size="small"
                      title={`删除 ${workspace.name}`}
                      variant="ghost"
                    >
                      <Icon name="trash" size={14} />{deleting ? 'Deleting…' : 'Delete'}
                    </Button>
                  </div>
                </li>
              )
            })}
          </ul>
        </div>
      )}
    </div>
  )
}
