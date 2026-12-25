import { useState } from 'react'
import { EmptyState } from '../../components/common/EmptyState'
import { Icon } from '../../components/common/Icon'
import { LoadingList } from '../../components/common/LoadingList'
import { Badge } from '../../components/ui/Badge'
import { Button } from '../../components/ui/Button'
import { Dialog } from '../../components/ui/Dialog'
import type { Host, Session } from '../../services/api/client'
import { formatDateTime } from '../../utils/format'

interface HostsPageProps {
  hosts: Host[]
  sessions: Session[]
  loading: boolean
  deletingID: string | null
  onRequestDelete: (host: Host) => void
}

export function HostsPage({ hosts, sessions, loading, deletingID, onRequestDelete }: HostsPageProps) {
  const [addOpen, setAddOpen] = useState(false)
  return (
    <div className="page hosts-page">
      <header className="page-header">
        <div>
          <h1>Hosts</h1>
          <p>查看运行 Claude Code 的远端环境及其连接状态。</p>
        </div>
        <div className="page-header-actions">
          <span className="quiet-summary">{hosts.filter((host) => host.status === 'online').length} 个在线</span>
          <Button onClick={() => setAddOpen(true)} variant="primary"><Icon name="plus" size={17} />Add Host</Button>
        </div>
      </header>

      {loading && hosts.length === 0 ? <LoadingList label="正在加载 Hosts" /> : hosts.length === 0 ? (
        <EmptyState
          description="在目标 Linux 主机启动 Runtime Agent 后，Host 会自动出现在这里。"
          icon="hosts"
          title="还没有 Host"
        />
      ) : (
        <ul className="host-records">
          {hosts.map((host) => {
            const activeCount = sessions.filter((session) => session.host_id === host.id && session.state === 'running').length
            const online = host.status === 'online'
            const deleting = deletingID === host.id
            const busy = deletingID !== null
            return (
              <li className="host-record" key={host.id}>
                <div className="record-leading">
                  <span className="record-icon" aria-hidden="true"><Icon name="hosts" /></span>
                  <div>
                    <div className="record-title-row">
                      <h2>{host.hostname}</h2>
                      <Badge dot tone={host.status === 'online' ? 'success' : 'neutral'}>
                        {host.status === 'online' ? 'Online' : 'Offline'}
                      </Badge>
                    </div>
                    <span className="record-identifier">{host.id}</span>
                  </div>
                </div>
                <dl className="host-metadata">
                  <div><dt>系统</dt><dd>{host.os} · {host.architecture}</dd></div>
                  <div><dt>Agent</dt><dd>{host.agent_version}</dd></div>
                  <div><dt>最近心跳</dt><dd>{formatDateTime(host.last_seen_at)}</dd></div>
                  <div><dt>活跃 Sessions</dt><dd>{activeCount}</dd></div>
                </dl>
                <div className="host-record-actions">
                  {online && <span className="host-delete-hint">先停止 Runtime Agent，待离线后删除</span>}
                  <Button
                    aria-label={`删除 ${host.hostname}`}
                    className={deleting ? 'delete-button is-loading' : 'delete-button'}
                    disabled={online || busy}
                    onClick={() => onRequestDelete(host)}
                    size="small"
                    title={online ? '在线 Host 不可删除，请先停止 Runtime Agent' : `删除 ${host.hostname}`}
                    variant="ghost"
                  >
                    <Icon name="trash" size={14} />{deleting ? 'Deleting…' : 'Delete'}
                  </Button>
                </div>
              </li>
            )
          })}
        </ul>
      )}
      <Dialog
        description="Host 由 Runtime Agent 自动注册，不需要手动创建数据库记录。"
        onClose={() => setAddOpen(false)}
        open={addOpen}
        title="Add Host"
      >
        <div className="dialog-form">
          <p className="confirmation-copy">1. 在目标 Linux 主机安装 Runtime Agent。</p>
          <p className="confirmation-copy">2. 配置 Control Plane 地址、Agent Token 和允许的工作目录。</p>
          <p className="confirmation-copy">3. 启动 Agent，连接成功后 Host 会自动出现在此列表。</p>
          <div className="dialog-actions">
            <Button onClick={() => setAddOpen(false)} variant="primary">知道了</Button>
          </div>
        </div>
      </Dialog>
    </div>
  )
}
