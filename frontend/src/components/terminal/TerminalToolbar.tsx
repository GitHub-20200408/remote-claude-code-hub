import type { Session } from '../../services/api/client'
import {
  canOpenSession,
  canRestartSession,
  canStopSession,
  sessionStateLabels,
  sessionStateTone,
} from '../../features/sessions/sessionMeta'
import { Icon } from '../common/Icon'
import { Badge } from '../ui/Badge'
import { Button } from '../ui/Button'

interface TerminalToolbarProps {
  session: Session
  hostname: string
  fullscreen: boolean
  stopping: boolean
  restarting: boolean
  deleting: boolean
  onFullscreen: () => void
  onReconnect: () => void
  onRestart: () => void
  onStop: () => void
  onDelete: () => void
}

export function TerminalToolbar({
  session,
  hostname,
  fullscreen,
  stopping,
  restarting,
  deleting,
  onFullscreen,
  onReconnect,
  onRestart,
  onStop,
  onDelete,
}: TerminalToolbarProps) {
  const busy = stopping || restarting || deleting
  return (
    <header className="terminal-toolbar">
      <div className="terminal-session-title">
        <span className="record-icon" aria-hidden="true"><Icon name="terminal" /></span>
        <div>
          <div className="terminal-title-line">
            <h1>{session.name}</h1>
            <Badge dot tone={sessionStateTone(session.state)}>{sessionStateLabels[session.state]}</Badge>
          </div>
          <p>{hostname} <span aria-hidden="true">·</span> {session.working_directory}</p>
        </div>
      </div>
      <div className="terminal-actions">
        {canOpenSession(session.state) && (
          <Button disabled={busy} onClick={onReconnect} size="small" variant="ghost"><Icon name="refresh" size={16} />Reconnect</Button>
        )}
        {canRestartSession(session.state) && (
          <Button disabled={busy} onClick={onRestart} size="small" variant="secondary"><Icon name="refresh" size={16} />{restarting ? 'Resuming…' : 'Resume'}</Button>
        )}
        <Button
          aria-label={fullscreen ? '退出全屏' : '进入全屏'}
          disabled={busy}
          iconOnly
          onClick={onFullscreen}
          size="small"
          title={fullscreen ? '退出全屏' : '进入全屏'}
          variant="ghost"
        >
          <Icon name={fullscreen ? 'compress' : 'expand'} size={16} />
        </Button>
        {canStopSession(session.state) && (
          <Button disabled={busy || session.state === 'stopping'} onClick={onStop} size="small" variant="danger">
            <Icon name="stop" size={14} />{stopping ? '正在停止…' : 'Stop'}
          </Button>
        )}
        <Button className="delete-button" disabled={busy} onClick={onDelete} size="small" variant="ghost">
          <Icon name="trash" size={14} />{deleting ? 'Deleting…' : 'Delete'}
        </Button>
      </div>
    </header>
  )
}
