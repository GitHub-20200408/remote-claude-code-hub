import { useCallback, useEffect, useRef, useState } from 'react'
import { TerminalPanel } from '../../components/terminal/TerminalPanel'
import { TerminalToolbar } from '../../components/terminal/TerminalToolbar'
import type { Theme } from '../../hooks/useTheme'
import {
  switchSessionMode as switchSessionModeRequest,
  type Session,
  type SessionMode,
} from '../../services/api/client'
import { ChatPanel } from '../chat/ChatPanel'

interface SessionWorkspaceProps {
  session: Session
  hostname: string
  token: string
  theme: Theme
  stopping: boolean
  restarting: boolean
  deleting: boolean
  onSessionChange: (session: Session) => void
  onReconnect: () => void
  onRestart: () => void
  onStop: () => void
  onDelete: () => void
}

export function SessionWorkspace({
  session,
  hostname,
  token,
  theme,
  stopping,
  restarting,
  deleting,
  onSessionChange,
  onReconnect,
  onRestart,
  onStop,
  onDelete,
}: SessionWorkspaceProps) {
  const workspaceRef = useRef<HTMLElement>(null)
  const disposePanelRef = useRef<(() => void) | null>(null)
  const operationRef = useRef(0)
  const [activeMode, setActiveMode] = useState<SessionMode | null>(session.mode)
  const [pendingMode, setPendingMode] = useState<SessionMode | null>(null)
  const [switching, setSwitching] = useState(false)
  const [fullscreen, setFullscreen] = useState(false)
  const [workspaceError, setWorkspaceError] = useState<string | null>(null)

  const registerDispose = useCallback((dispose: (() => void) | null) => {
    disposePanelRef.current = dispose
  }, [])

  useEffect(() => {
    const handleFullscreen = () => setFullscreen(document.fullscreenElement === workspaceRef.current)
    document.addEventListener('fullscreenchange', handleFullscreen)
    return () => document.removeEventListener('fullscreenchange', handleFullscreen)
  }, [])

  useEffect(() => () => {
    operationRef.current += 1
    disposePanelRef.current?.()
    disposePanelRef.current = null
  }, [])

  async function toggleFullscreen(): Promise<void> {
    try {
      if (document.fullscreenElement) await document.exitFullscreen()
      else if (workspaceRef.current) await workspaceRef.current.requestFullscreen()
    } catch {
      setWorkspaceError('当前浏览器无法进入全屏模式。')
    }
  }

  async function changeMode(targetMode: SessionMode): Promise<void> {
    if (switching || targetMode === activeMode) return
    const operation = ++operationRef.current
    disposePanelRef.current?.()
    disposePanelRef.current = null
    setActiveMode(null)
    setPendingMode(targetMode)
    setSwitching(true)
    setWorkspaceError(null)

    try {
      const switched = await switchSessionModeRequest(session.id, targetMode)
      if (operationRef.current !== operation) return
      onSessionChange(switched)
      setActiveMode(switched.mode)
    } catch (error) {
      if (operationRef.current !== operation) return
      setWorkspaceError(error instanceof Error ? error.message : '无法切换 Session 模式。')
    } finally {
      if (operationRef.current === operation) {
        setPendingMode(null)
        setSwitching(false)
      }
    }
  }

  const displayMode = pendingMode ?? activeMode ?? session.mode

  return (
    <section className="terminal-workspace" ref={workspaceRef} aria-label={`${session.name} ${displayMode}`}>
      <TerminalToolbar
        deleting={deleting}
        fullscreen={fullscreen}
        hostname={hostname}
        mode={displayMode}
        restarting={restarting}
        session={session}
        stopping={stopping}
        switching={switching}
        onDelete={onDelete}
        onFullscreen={() => void toggleFullscreen()}
        onReconnect={() => {
          setWorkspaceError(null)
          onReconnect()
        }}
        onRestart={onRestart}
        onStop={onStop}
        onSwitchMode={(mode) => void changeMode(mode)}
      />
      {workspaceError && <div className="workspace-error" role="alert">{workspaceError}</div>}
      {activeMode === 'terminal' && (
        <TerminalPanel
          key="terminal"
          registerDispose={registerDispose}
          session={session}
          theme={theme}
          token={token}
        />
      )}
      {activeMode === 'chat' && (
        <ChatPanel key="chat" registerDispose={registerDispose} session={session} token={token} />
      )}
      {activeMode === null && (
        <div className="mode-switching-state" role="status">
          {switching ? `正在停止当前模式并切换到 ${displayMode === 'chat' ? 'Chat' : 'Terminal'}…` : '模式尚未附着，请重试切换或重新连接。'}
        </div>
      )}
    </section>
  )
}
