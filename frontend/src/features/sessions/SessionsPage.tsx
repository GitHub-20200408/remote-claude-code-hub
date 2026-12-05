import { EmptyState } from '../../components/common/EmptyState'
import { Icon } from '../../components/common/Icon'
import { LoadingList } from '../../components/common/LoadingList'
import { Badge } from '../../components/ui/Badge'
import { Button } from '../../components/ui/Button'
import type { Host, Session } from '../../services/api/client'
import { formatDateTime } from '../../utils/format'
import {
  canOpenSession,
  canRestartSession,
  canStopSession,
  sessionStateLabels,
  sessionStateTone,
} from './sessionMeta'

interface SessionsPageProps {
  hosts: Host[]
  sessions: Session[]
  loading: boolean
  stoppingID: string | null
  restartingID: string | null
  deletingID: string | null
  onNewSession: () => void
  onOpenSession: (session: Session) => void
  onRequestStop: (session: Session) => void
  onRequestDelete: (session: Session) => void
}

export function SessionsPage({
  hosts,
  sessions,
  loading,
  stoppingID,
  restartingID,
  deletingID,
  onNewSession,
  onOpenSession,
  onRequestStop,
  onRequestDelete,
}: SessionsPageProps) {
  const hostNames = new Map(hosts.map((host) => [host.id, host.hostname]))
  const orderedSessions = [...sessions].sort((left, right) => right.updated_at.localeCompare(left.updated_at))

  return (
    <div className="page sessions-page">
      <header className="page-header">
        <div>
          <h1>Sessions</h1>
          <p>打开运行中的工作，恢复已结束的 Claude 会话，或删除不再需要的任务。</p>
        </div>
        <Button onClick={onNewSession} variant="primary"><Icon name="plus" size={17} />New Session</Button>
      </header>

      {loading && sessions.length === 0 ? <LoadingList label="正在加载 Sessions" /> : orderedSessions.length === 0 ? (
        <EmptyState
          action={<Button onClick={onNewSession} variant="primary">创建 Session</Button>}
          description="创建后可以随时断开浏览器，远端 Claude Session 会继续运行。"
          icon="sessions"
          title="还没有 Session"
        />
      ) : (
        <div className="session-records">
          <div className="session-record-head" aria-hidden="true">
            <span>Session</span><span>状态</span><span>最近活动</span><span>操作</span>
          </div>
          <ul>
            {orderedSessions.map((session) => {
              const busy = stoppingID === session.id || restartingID === session.id || deletingID === session.id
              return (
                <li className="session-record" key={session.id}>
                  <div className="session-record-main">
                    <span className="record-icon" aria-hidden="true"><Icon name="terminal" /></span>
                    <div>
                      <button className="session-name-button" onClick={() => onOpenSession(session)} type="button">{session.name}</button>
                      <span>{hostNames.get(session.host_id) ?? session.host_id} · {session.working_directory}</span>
                    </div>
                  </div>
                  <div className="session-record-status">
                    <Badge dot tone={sessionStateTone(session.state)}>{sessionStateLabels[session.state]}</Badge>
                  </div>
                  <time className="session-record-time" dateTime={session.updated_at}>{formatDateTime(session.updated_at)}</time>
                  <div className="session-record-actions">
                    {canOpenSession(session.state) && (
                      <Button disabled={busy} onClick={() => onOpenSession(session)} size="small" variant="secondary">
                        Open <Icon name="arrow" size={15} />
                      </Button>
                    )}
                    {canRestartSession(session.state) && (
                      <Button disabled={busy} onClick={() => onOpenSession(session)} size="small" variant="secondary">
                        {restartingID === session.id ? 'Resuming…' : 'Resume'} <Icon name="refresh" size={14} />
                      </Button>
                    )}
                    {canStopSession(session.state) && (
                      <Button
                        disabled={busy || session.state === 'stopping'}
                        onClick={() => onRequestStop(session)}
                        size="small"
                        variant="ghost"
                      >
                        {stoppingID === session.id ? '停止中…' : 'Stop'}
                      </Button>
                    )}
                    <Button
                      aria-label={`删除 ${session.name}`}
                      className="delete-button"
                      disabled={busy}
                      onClick={() => onRequestDelete(session)}
                      size="small"
                      title={`删除 ${session.name}`}
                      variant="ghost"
                    >
                      <Icon name="trash" size={14} />{deletingID === session.id ? 'Deleting…' : 'Delete'}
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
