import { EmptyState } from '../../components/common/EmptyState'
import { Icon } from '../../components/common/Icon'
import { LoadingList } from '../../components/common/LoadingList'
import { Badge } from '../../components/ui/Badge'
import { Button } from '../../components/ui/Button'
import type { Host, Session } from '../../services/api/client'
import { formatDateTime } from '../../utils/format'
import { sessionStateLabels, sessionStateTone } from '../sessions/sessionMeta'

interface HomePageProps {
  hosts: Host[]
  sessions: Session[]
  loading: boolean
  onNavigateSessions: () => void
  onNewSession: () => void
  onOpenSession: (session: Session) => void
}

export function HomePage({
  hosts,
  sessions,
  loading,
  onNavigateSessions,
  onNewSession,
  onOpenSession,
}: HomePageProps) {
  const hostNames = new Map(hosts.map((host) => [host.id, host.hostname]))
  const recentSessions = [...sessions]
    .sort((left, right) => right.updated_at.localeCompare(left.updated_at))
    .slice(0, 5)
  const runningSessions = sessions.filter((session) => session.state === 'running')

  return (
    <div className="page home-page">
      <header className="home-hero">
        <div>
          <h1>继续你的工作</h1>
          <p>回到最近的 Claude Session，或在远端项目中开始新的任务。</p>
        </div>
        <Button onClick={onNewSession} variant="primary"><Icon name="plus" size={17} />New Session</Button>
      </header>

      <div className="home-layout">
        <section className="content-section" aria-labelledby="recent-sessions-heading">
          <div className="section-header">
            <h2 id="recent-sessions-heading">最近 Sessions</h2>
            {sessions.length > 0 && <Button onClick={onNavigateSessions} variant="ghost" size="small">查看全部</Button>}
          </div>
          {loading && sessions.length === 0 ? <LoadingList label="正在加载最近 Sessions" /> : recentSessions.length === 0 ? (
            <EmptyState
              action={<Button onClick={onNewSession} variant="primary">创建第一个 Session</Button>}
              description="选择 Host 和已验证 Workspace，开始一个持久化的 Claude Code 会话。"
              icon="sessions"
              title="从一项新工作开始"
            />
          ) : (
            <ul className="recent-session-list">
              {recentSessions.map((session) => (
                <li key={session.id}>
                  <button className="recent-session" onClick={() => onOpenSession(session)} type="button">
                    <span className="record-icon" aria-hidden="true"><Icon name="terminal" /></span>
                    <span className="recent-session-copy">
                      <strong>{session.name}</strong>
                      <span>{hostNames.get(session.host_id) ?? session.host_id} · {session.working_directory}</span>
                    </span>
                    <span className="recent-session-meta">
                      <Badge dot tone={sessionStateTone(session.state)}>{sessionStateLabels[session.state]}</Badge>
                      <time dateTime={session.updated_at}>{formatDateTime(session.updated_at)}</time>
                    </span>
                    <Icon name="arrow" size={17} />
                  </button>
                </li>
              ))}
            </ul>
          )}
        </section>

        <aside className="home-context" aria-label="工作区状态">
          <section>
            <div className="section-header"><h2>正在运行</h2><span>{runningSessions.length}</span></div>
            {runningSessions.length === 0 ? (
              <p className="quiet-copy">当前没有运行中的 Session。</p>
            ) : (
              <ul className="compact-list">
                {runningSessions.slice(0, 4).map((session) => (
                  <li key={session.id}>
                    <button onClick={() => onOpenSession(session)} type="button">
                      <span className="status-dot is-success" aria-hidden="true" />
                      <span>{session.name}</span>
                      <Icon name="arrow" size={15} />
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </section>
          <section>
            <div className="section-header"><h2>Host 状态</h2><span>{hosts.length}</span></div>
            {hosts.length === 0 ? <p className="quiet-copy">等待 Runtime Agent 注册。</p> : (
              <ul className="compact-list is-static">
                {hosts.map((host) => (
                  <li key={host.id}>
                    <span className={`status-dot${host.status === 'online' ? ' is-success' : ''}`} aria-hidden="true" />
                    <span>{host.hostname}</span>
                    <small>{host.status === 'online' ? 'Online' : 'Offline'}</small>
                  </li>
                ))}
              </ul>
            )}
          </section>
        </aside>
      </div>
    </div>
  )
}
