import { useCallback, useEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { EmptyState } from '../components/common/EmptyState'
import { AppLayout } from '../components/layout/AppLayout'
import type { AppView } from '../components/layout/Sidebar'
import { TerminalPanel } from '../components/terminal/TerminalPanel'
import { Button } from '../components/ui/Button'
import { Dialog } from '../components/ui/Dialog'
import { Input } from '../components/ui/Input'
import { Toast, type ToastMessage } from '../components/ui/Toast'
import { HomePage } from '../features/home/HomePage'
import { HostsPage } from '../features/hosts/HostsPage'
import { DeleteSessionDialog } from '../features/sessions/DeleteSessionDialog'
import { NewSessionDialog } from '../features/sessions/NewSessionDialog'
import { SessionsPage } from '../features/sessions/SessionsPage'
import { canOpenSession, canRestartSession } from '../features/sessions/sessionMeta'
import { SettingsPage } from '../features/settings/SettingsPage'
import { useTheme } from '../hooks/useTheme'
import {
  createSession,
  deleteSession as deleteSessionRequest,
  getSession,
  listHosts,
  listSessions,
  restartSession as restartSessionRequest,
  stopSession,
  type CreateSessionRequest,
  type Host,
  type Session,
} from '../services/api/client'

interface PendingTerminalAction {
  session: Session
  restart: boolean
}

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : '操作失败，请稍后重试。'
}

export function App() {
  const { theme, setTheme } = useTheme()
  const [view, setView] = useState<AppView>('home')
  const [hosts, setHosts] = useState<Host[]>([])
  const [sessions, setSessions] = useState<Session[]>([])
  const [loading, setLoading] = useState(true)
  const [creating, setCreating] = useState(false)
  const [createOpen, setCreateOpen] = useState(false)
  const [stoppingID, setStoppingID] = useState<string | null>(null)
  const [stopTarget, setStopTarget] = useState<Session | null>(null)
  const [restartingID, setRestartingID] = useState<string | null>(null)
  const [deletingID, setDeletingID] = useState<string | null>(null)
  const [deleteTarget, setDeleteTarget] = useState<Session | null>(null)
  const [deleteHistory, setDeleteHistory] = useState(true)
  const [selectedID, setSelectedID] = useState<string | null>(null)
  const [terminalRevision, setTerminalRevision] = useState(0)
  const [tokenTarget, setTokenTarget] = useState<PendingTerminalAction | null>(null)
  const [token, setToken] = useState('')
  const [activeToken, setActiveToken] = useState('')
  const [toast, setToast] = useState<ToastMessage | null>(null)
  const previousHosts = useRef<Host[]>([])
  const previousSessions = useRef<Session[]>([])

  const loadResources = useCallback((signal?: AbortSignal, notify = false) => {
    return Promise.all([listHosts(signal), listSessions(signal)])
      .then(([hostList, sessionList]) => {
        if (signal?.aborted) return
        if (notify) {
          const changedHost = hostList.find((host) => previousHosts.current.some((item) => item.id === host.id && item.status !== host.status))
          const changedSession = sessionList.find((session) => previousSessions.current.some((item) => item.id === session.id && item.state !== session.state))
          if (changedHost) {
            setToast({
              tone: changedHost.status === 'online' ? 'success' : 'error',
              title: `Host ${changedHost.status === 'online' ? '已上线' : '已离线'}`,
              detail: changedHost.hostname,
            })
          } else if (changedSession) {
            setToast({ tone: 'success', title: 'Session 状态已更新', detail: `${changedSession.name}：${changedSession.state}` })
          } else {
            setToast({ tone: 'success', title: '工作区已同步', detail: 'Host 和 Session 信息已是最新状态。' })
          }
        }
        previousHosts.current = hostList
        previousSessions.current = sessionList
        setHosts(hostList)
        setSessions(sessionList)
        setLoading(false)
      })
      .catch((error: unknown) => {
        if (signal?.aborted) return
        setToast({ tone: 'error', title: '无法同步工作区', detail: errorMessage(error) })
        setLoading(false)
      })
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    void loadResources(controller.signal)
    return () => controller.abort()
  }, [loadResources])

  const selectedSession = sessions.find((session) => session.id === selectedID) ?? null
  const selectedHostname = selectedSession
    ? (hosts.find((host) => host.id === selectedSession.host_id)?.hostname ?? selectedSession.host_id)
    : ''
  const title = view === 'terminal'
    ? (selectedSession?.name ?? 'Terminal')
    : ({ home: 'Home', sessions: 'Sessions', hosts: 'Hosts', general: 'General', security: 'Security', about: 'About' } as const)[view]

  useEffect(() => {
    document.title = `${title} · Remote Claude Code Hub`
  }, [title])

  function refreshResources(): void {
    setLoading(true)
    void loadResources(undefined, true)
  }

  function openTerminal(session: Session): void {
    setSelectedID(session.id)
    setActiveToken(token)
    setTerminalRevision((current) => current + 1)
    setView('terminal')
  }

  async function restartWithToken(session: Session): Promise<void> {
    if (!token) {
      setTokenTarget({ session, restart: true })
      return
    }
    setRestartingID(session.id)
    try {
      const restarted = await restartSessionRequest(session.id)
      setSessions((current) => current.map((item) => (item.id === restarted.id ? restarted : item)))
      openTerminal(restarted)
      setToast({ tone: 'success', title: '任务已恢复', detail: `${restarted.name} 已恢复原 Claude 会话，并建立新的进程和终端输出流。` })
    } catch (error) {
      setToast({ tone: 'error', title: '无法恢复 Session', detail: errorMessage(error) })
    } finally {
      setRestartingID(null)
    }
  }

  async function reconnectTerminal(session: Session): Promise<void> {
    try {
      const current = await getSession(session.id)
      setSessions((items) => items.map((item) => (item.id === current.id ? current : item)))
      if (canRestartSession(current.state)) {
        await restartWithToken(current)
        return
      }
      if (!canOpenSession(current.state)) {
        setToast({ tone: 'error', title: '暂时无法重连 Session', detail: '请等待 Session 状态稳定后再试。' })
        return
      }
      openTerminal(current)
    } catch (error) {
      setToast({ tone: 'error', title: '无法重连 Session', detail: errorMessage(error) })
    }
  }

  function openSession(session: Session): void {
    if (canRestartSession(session.state)) {
      void restartWithToken(session)
      return
    }
    if (!canOpenSession(session.state)) {
      setToast({ tone: 'error', title: '暂时无法打开 Session', detail: '请等待 Session 状态稳定后再试。' })
      return
    }
    if (!token) {
      setTokenTarget({ session, restart: false })
      return
    }
    openTerminal(session)
  }

  function connectWithToken(event: FormEvent<HTMLFormElement>): void {
    event.preventDefault()
    if (!token || !tokenTarget) return
    const pending = tokenTarget
    setTokenTarget(null)
    if (pending.restart) void restartWithToken(pending.session)
    else openTerminal(pending.session)
  }

  async function handleCreate(input: CreateSessionRequest): Promise<boolean> {
    if (!input.host_id || !input.name || !input.working_directory) {
      setToast({ tone: 'error', title: '无法创建 Session', detail: 'Host、Session 名称和工作目录均为必填项。' })
      return false
    }

    setCreating(true)
    try {
      const created = await createSession(input)
      setSessions((current) => [...current.filter((session) => session.id !== created.id), created])
      setToast({ tone: 'success', title: 'Session 已创建', detail: `${created.name} 已准备好，可以打开 Terminal。` })
      setView('sessions')
      return true
    } catch (error) {
      setToast({ tone: 'error', title: 'Session 创建失败', detail: errorMessage(error) })
      return false
    } finally {
      setCreating(false)
    }
  }

  async function confirmStop(): Promise<void> {
    if (!stopTarget) return
    const target = stopTarget
    setStoppingID(target.id)
    try {
      const stopped = await stopSession(target.id)
      setSessions((current) => current.map((session) => (session.id === stopped.id ? stopped : session)))
      if (selectedID === target.id) {
        setSelectedID(null)
        setActiveToken('')
        setView('sessions')
      }
      setStopTarget(null)
      setToast({ tone: 'success', title: 'Session 已停止', detail: `${stopped.name} 已停止；再次打开会恢复同一 Claude 会话。` })
    } catch (error) {
      setToast({ tone: 'error', title: '无法停止 Session', detail: errorMessage(error) })
    } finally {
      setStoppingID(null)
    }
  }

  function requestDelete(session: Session): void {
    setDeleteHistory(true)
    setDeleteTarget(session)
  }

  async function confirmDelete(): Promise<void> {
    if (!deleteTarget) return
    const target = deleteTarget
    const includeHistory = deleteHistory
    setDeletingID(target.id)
    try {
      await deleteSessionRequest(target.id, includeHistory)
      setSessions((current) => current.filter((session) => session.id !== target.id))
      previousSessions.current = previousSessions.current.filter((session) => session.id !== target.id)
      if (selectedID === target.id) {
        setSelectedID(null)
        setActiveToken('')
        setView('sessions')
      }
      setDeleteTarget(null)
      setToast({
        tone: 'success',
        title: includeHistory ? 'Session 与 Claude 历史已删除' : 'Session 已删除',
        detail: includeHistory ? `${target.name} 的远端进程、双端记录和任务历史已清理。` : `${target.name} 的远端进程和双端记录已清理，Claude 历史仍保留。`,
      })
    } catch (error) {
      setToast({ tone: 'error', title: 'Session 删除失败', detail: errorMessage(error) })
    } finally {
      setDeletingID(null)
    }
  }

  let content
  if (view === 'home') {
    content = (
      <HomePage
        hosts={hosts}
        loading={loading}
        sessions={sessions}
        onNavigateSessions={() => setView('sessions')}
        onNewSession={() => setCreateOpen(true)}
        onOpenSession={openSession}
      />
    )
  } else if (view === 'sessions') {
    content = (
      <SessionsPage
        deletingID={deletingID}
        hosts={hosts}
        loading={loading}
        restartingID={restartingID}
        sessions={sessions}
        stoppingID={stoppingID}
        onNewSession={() => setCreateOpen(true)}
        onOpenSession={openSession}
        onRequestDelete={requestDelete}
        onRequestStop={setStopTarget}
      />
    )
  } else if (view === 'hosts') {
    content = <HostsPage hosts={hosts} loading={loading} sessions={sessions} />
  } else if (view === 'terminal') {
    content = selectedSession && activeToken ? (
      <TerminalPanel
        deleting={deletingID === selectedSession.id}
        hostname={selectedHostname}
        key={`${selectedSession.id}:${terminalRevision}`}
        restarting={restartingID === selectedSession.id}
        session={selectedSession}
        stopping={stoppingID === selectedSession.id}
        theme={theme}
        token={activeToken}
        onDelete={() => requestDelete(selectedSession)}
        onReconnect={() => void reconnectTerminal(selectedSession)}
        onRestart={() => openSession(selectedSession)}
        onStop={() => setStopTarget(selectedSession)}
      />
    ) : (
      <EmptyState
        action={<Button onClick={() => setView('sessions')}>选择 Session</Button>}
        description="从 Sessions 列表选择要连接的持久化终端。"
        icon="terminal"
        title="终端尚未附着"
      />
    )
  } else {
    content = (
      <SettingsPage
        theme={theme}
        token={token}
        view={view}
        onClearToken={() => {
          setToken('')
          setToast({ tone: 'success', title: 'Token 已清除', detail: '当前 Terminal 不受影响，新连接需要重新输入 Token。' })
        }}
        onThemeChange={setTheme}
        onTokenChange={setToken}
      />
    )
  }

  return (
    <>
      <AppLayout
        loading={loading}
        theme={theme}
        title={title}
        view={view}
        onNavigate={setView}
        onRefresh={refreshResources}
        onToggleTheme={() => setTheme(theme === 'light' ? 'dark' : 'light')}
      >
        {content}
      </AppLayout>

      <NewSessionDialog
        creating={creating}
        hosts={hosts}
        open={createOpen}
        onClose={() => setCreateOpen(false)}
        onCreate={handleCreate}
      />

      <Dialog
        description={tokenTarget ? `${tokenTarget.restart ? '恢复同一 Claude 会话并连接' : '连接'}「${tokenTarget.session.name}」的远端持久化终端。` : '连接远端持久化终端。'}
        onClose={() => setTokenTarget(null)}
        open={tokenTarget !== null}
        title={tokenTarget?.restart ? '恢复 Session' : '连接 Terminal'}
      >
        <form className="dialog-form" onSubmit={connectWithToken}>
          <Input
            autoComplete="off"
            autoFocus
            hint="仅保留在当前页面内存，不会保存。"
            id="terminal-token"
            label="Terminal Token"
            onChange={(event) => setToken(event.target.value)}
            placeholder="输入连接令牌"
            spellCheck={false}
            type="password"
            value={token}
          />
          <div className="dialog-actions">
            <Button onClick={() => setTokenTarget(null)}>取消</Button>
            <Button disabled={!token} type="submit" variant="primary">
              {tokenTarget?.restart ? '恢复并打开' : '连接 Terminal'}
            </Button>
          </div>
        </form>
      </Dialog>

      <Dialog
        description="停止会终止远端 Claude 进程，但保留 Session 和任务历史，再次打开会恢复同一 Claude 会话。"
        onClose={() => setStopTarget(null)}
        open={stopTarget !== null}
        title="停止 Session？"
      >
        <div className="dialog-form">
          <p className="confirmation-copy">确认停止「{stopTarget?.name}」吗？正在运行的任务可能会中断。</p>
          <div className="dialog-actions">
            <Button onClick={() => setStopTarget(null)}>取消</Button>
            <Button disabled={stoppingID !== null} onClick={() => void confirmStop()} variant="danger">
              {stoppingID ? '正在停止…' : '停止 Session'}
            </Button>
          </div>
        </div>
      </Dialog>

      <DeleteSessionDialog
        deleteHistory={deleteHistory}
        deleting={deletingID !== null}
        onClose={() => setDeleteTarget(null)}
        onConfirm={() => void confirmDelete()}
        onDeleteHistoryChange={setDeleteHistory}
        target={deleteTarget}
      />

      {toast && <Toast message={toast} onDismiss={() => setToast(null)} />}
    </>
  )
}
