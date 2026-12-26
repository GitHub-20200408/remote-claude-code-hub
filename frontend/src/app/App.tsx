import { useCallback, useEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { EmptyState } from '../components/common/EmptyState'
import { AppLayout } from '../components/layout/AppLayout'
import type { AppView } from '../components/layout/Sidebar'
import { SessionWorkspace } from '../features/sessions/SessionWorkspace'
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
import { NewWorkspaceDialog } from '../features/workspaces/NewWorkspaceDialog'
import { WorkspacesPage } from '../features/workspaces/WorkspacesPage'
import { isWorkspaceValid } from '../features/workspaces/workspaceMeta'
import { useTheme } from '../hooks/useTheme'
import {
  createSession,
  createWorkspace as createWorkspaceRequest,
  deleteHost as deleteHostRequest,
  deleteSession as deleteSessionRequest,
  deleteWorkspace as deleteWorkspaceRequest,
  getSession,
  listHosts,
  listSessions,
  listWorkspaces,
  restartSession as restartSessionRequest,
  stopSession,
  validateWorkspace as validateWorkspaceRequest,
  type CreateSessionRequest,
  type CreateWorkspaceRequest,
  type Host,
  type Session,
  type Workspace,
} from '../services/api/client'

interface PendingTerminalAction {
  session: Session
  restart: boolean
}

interface HostDeletionState {
  host: Host
  workspaceCount: number | null
  loading: boolean
  loadError: string | null
  actionError: string | null
}

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : '操作失败，请稍后重试。'
}

export function App() {
  const { theme, setTheme } = useTheme()
  const [view, setView] = useState<AppView>('home')
  const [hosts, setHosts] = useState<Host[]>([])
  const [sessions, setSessions] = useState<Session[]>([])
  const [workspaces, setWorkspaces] = useState<Workspace[]>([])
  const [workspaceLoadKey, setWorkspaceLoadKey] = useState<string | null>(null)
  const [loading, setLoading] = useState(true)
  const [creating, setCreating] = useState(false)
  const [createOpen, setCreateOpen] = useState(false)
  const [creatingWorkspace, setCreatingWorkspace] = useState(false)
  const [workspaceCreateOpen, setWorkspaceCreateOpen] = useState(false)
  const [validatingWorkspaceID, setValidatingWorkspaceID] = useState<string | null>(null)
  const [deletingWorkspaceID, setDeletingWorkspaceID] = useState<string | null>(null)
  const [workspaceDeleteTarget, setWorkspaceDeleteTarget] = useState<Workspace | null>(null)
  const [deletingHostID, setDeletingHostID] = useState<string | null>(null)
  const [hostDelete, setHostDelete] = useState<HostDeletionState | null>(null)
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
  const hostDeleteRequest = useRef(0)

  const workspaceHostsKey = hosts.map((host) => host.id).join('|')
  const workspacesLoading = view === 'workspaces' && workspaceLoadKey !== workspaceHostsKey

  const loadWorkspaces = useCallback((hostList: Host[], loadKey: string, signal?: AbortSignal) => {
    return Promise.all(hostList.map((host) => listWorkspaces(host.id, signal)))
      .then((groups) => {
        if (signal?.aborted) return
        setWorkspaces(groups.flat())
        setWorkspaceLoadKey(loadKey)
      })
      .catch((error: unknown) => {
        if (signal?.aborted) return
        setWorkspaceLoadKey(loadKey)
        setToast({ tone: 'error', title: '无法加载 Workspaces', detail: errorMessage(error) })
      })
  }, [])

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

  useEffect(() => {
    if (view !== 'workspaces') return
    const controller = new AbortController()
    void loadWorkspaces(hosts, workspaceHostsKey, controller.signal)
    return () => controller.abort()
  }, [hosts, loadWorkspaces, view, workspaceHostsKey])

  const selectedSession = sessions.find((session) => session.id === selectedID) ?? null
  const selectedHostname = selectedSession
    ? (hosts.find((host) => host.id === selectedSession.host_id)?.hostname ?? selectedSession.host_id)
    : ''
  const hostDeleteSessions = hostDelete ? sessions.filter((session) => session.host_id === hostDelete.host.id) : []
  const hostDeleteRunningCount = hostDeleteSessions.filter((session) => session.state === 'running').length
  const title = view === 'terminal'
    ? (selectedSession?.name ?? 'Session')
    : ({ home: 'Home', sessions: 'Sessions', hosts: 'Hosts', workspaces: 'Workspaces', general: 'General', security: 'Security', about: 'About' } as const)[view]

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
      setToast({ tone: 'success', title: '任务已恢复', detail: `${restarted.name} 已恢复原 Claude 会话，并建立新的进程和 ${restarted.mode === 'chat' ? 'Chat' : 'Terminal'} 连接。` })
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
    if (!input.host_id || !input.name || !input.workspace_id) {
      setToast({ tone: 'error', title: '无法创建 Session', detail: 'Host、Session 名称和 Workspace 均为必填项。' })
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

  async function handleWorkspaceCreate(hostID: string, input: CreateWorkspaceRequest): Promise<boolean> {
    if (!hostID || !input.name || !input.path) {
      setToast({ tone: 'error', title: '无法添加 Workspace', detail: 'Host、名称和项目目录均为必填项。' })
      return false
    }

    setCreatingWorkspace(true)
    try {
      const created = await createWorkspaceRequest(hostID, input)
      setWorkspaces((current) => [...current.filter((workspace) => workspace.id !== created.id), created])
      setToast({ tone: 'success', title: 'Workspace 已添加', detail: `${created.name} 已验证，canonical path：${created.path}` })
      return true
    } catch (error) {
      setToast({ tone: 'error', title: 'Workspace 添加失败', detail: errorMessage(error) })
      return false
    } finally {
      setCreatingWorkspace(false)
    }
  }

  async function handleWorkspaceValidate(workspace: Workspace): Promise<void> {
    setValidatingWorkspaceID(workspace.id)
    try {
      const validated = await validateWorkspaceRequest(workspace.id)
      setWorkspaces((current) => current.map((item) => (item.id === validated.id ? validated : item)))
      const valid = isWorkspaceValid(validated)
      setToast({
        tone: valid ? 'success' : 'error',
        title: valid ? 'Workspace 验证通过' : 'Workspace 验证失败',
        detail: valid ? `${validated.name}：${validated.path}` : (validated.last_validation_error || 'Agent 尚未确认此目录可用。'),
      })
    } catch (error) {
      setToast({ tone: 'error', title: 'Workspace 重验失败', detail: errorMessage(error) })
    } finally {
      setValidatingWorkspaceID(null)
    }
  }

  async function confirmWorkspaceDelete(): Promise<void> {
    if (!workspaceDeleteTarget) return
    const target = workspaceDeleteTarget
    setDeletingWorkspaceID(target.id)
    try {
      await deleteWorkspaceRequest(target.id)
      setWorkspaces((current) => current.filter((workspace) => workspace.id !== target.id))
      setWorkspaceDeleteTarget(null)
      setToast({ tone: 'success', title: 'Workspace 已删除', detail: `${target.name} 的 Hub 记录已删除，远端目录未改动。` })
    } catch (error) {
      setToast({ tone: 'error', title: 'Workspace 删除失败', detail: errorMessage(error) })
    } finally {
      setDeletingWorkspaceID(null)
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

  function requestHostDelete(host: Host): void {
    if (host.status !== 'offline' || deletingHostID !== null) return
    const request = ++hostDeleteRequest.current
    setHostDelete({ host, workspaceCount: null, loading: true, loadError: null, actionError: null })
    void listWorkspaces(host.id)
      .then((hostWorkspaces) => {
        setHostDelete((current) => hostDeleteRequest.current === request && current?.host.id === host.id
          ? { ...current, workspaceCount: hostWorkspaces.length, loading: false }
          : current)
      })
      .catch((error: unknown) => {
        setHostDelete((current) => hostDeleteRequest.current === request && current?.host.id === host.id
          ? { ...current, loading: false, loadError: errorMessage(error) }
          : current)
      })
  }

  function closeHostDelete(): void {
    if (deletingHostID !== null) return
    hostDeleteRequest.current += 1
    setHostDelete(null)
  }

  async function confirmHostDelete(): Promise<void> {
    if (!hostDelete || hostDelete.loading || hostDelete.loadError || deletingHostID !== null) return
    const target = hostDelete.host
    const targetSessions = sessions.filter((session) => session.host_id === target.id)
    const workspaceCount = hostDelete.workspaceCount ?? 0
    setDeletingHostID(target.id)
    setHostDelete((current) => current ? { ...current, actionError: null } : current)
    try {
      await deleteHostRequest(target.id)
      setHosts((current) => current.filter((host) => host.id !== target.id))
      setSessions((current) => current.filter((session) => session.host_id !== target.id))
      setWorkspaces((current) => current.filter((workspace) => workspace.host_id !== target.id))
      previousHosts.current = previousHosts.current.filter((host) => host.id !== target.id)
      previousSessions.current = previousSessions.current.filter((session) => session.host_id !== target.id)
      if (selectedID !== null && targetSessions.some((session) => session.id === selectedID)) {
        setSelectedID(null)
        setActiveToken('')
        setView('hosts')
      }
      hostDeleteRequest.current += 1
      setHostDelete(null)
      setToast({
        tone: 'success',
        title: 'Host 已删除',
        detail: `${target.hostname} 的 ${targetSessions.length} 个 Sessions 和 ${workspaceCount} 个 Workspaces 已从 Hub 删除；远端目录、进程和 Claude 历史未改动。`,
      })
    } catch (error) {
      setHostDelete((current) => current?.host.id === target.id
        ? { ...current, actionError: errorMessage(error) }
        : current)
    } finally {
      setDeletingHostID(null)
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
    content = (
      <HostsPage
        deletingID={deletingHostID}
        hosts={hosts}
        loading={loading}
        sessions={sessions}
        onRequestDelete={requestHostDelete}
      />
    )
  } else if (view === 'workspaces') {
    content = (
      <WorkspacesPage
        deletingID={deletingWorkspaceID}
        hosts={hosts}
        loading={loading || workspacesLoading}
        validatingID={validatingWorkspaceID}
        workspaces={workspaces}
        onAddWorkspace={() => setWorkspaceCreateOpen(true)}
        onRequestDelete={setWorkspaceDeleteTarget}
        onValidate={(workspace) => void handleWorkspaceValidate(workspace)}
      />
    )
  } else if (view === 'terminal') {
    content = selectedSession && activeToken ? (
      <SessionWorkspace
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
        onSessionChange={(updated) => {
          setSessions((current) => current.map((item) => item.id === updated.id ? updated : item))
        }}
        onStop={() => setStopTarget(selectedSession)}
      />
    ) : (
      <EmptyState
        action={<Button onClick={() => setView('sessions')}>选择 Session</Button>}
        description="从 Sessions 列表选择要连接的持久化工作区。"
        icon="terminal"
        title="Session 尚未附着"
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
          setToast({ tone: 'success', title: 'Token 已清除', detail: '当前工作区连接不受影响，新连接需要重新输入 Token。' })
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

      <NewWorkspaceDialog
        creating={creatingWorkspace}
        hosts={hosts}
        open={workspaceCreateOpen}
        onClose={() => setWorkspaceCreateOpen(false)}
        onCreate={handleWorkspaceCreate}
      />

      <Dialog
        description="仅删除离线 Host 的 Hub 元数据，不会停止远端进程，也不会删除工作目录或 Claude 历史。"
        onClose={closeHostDelete}
        open={hostDelete !== null}
        title="删除 Host？"
      >
        <div className="dialog-form">
          <p className="confirmation-copy">确认删除「{hostDelete?.host.hostname}」（{hostDelete?.host.id}）吗？</p>
          {hostDelete?.loading && <p className="confirmation-copy">正在统计关联 Workspaces…</p>}
          {hostDelete && !hostDelete.loading && !hostDelete.loadError && (
            <p className="confirmation-copy">
              将删除 {hostDeleteSessions.length} 个 Sessions、{hostDelete.workspaceCount} 个 Workspaces，以及这些 Sessions 在 Hub 中的 ChatEvents。
            </p>
          )}
          {hostDelete && !hostDelete.loading && !hostDelete.loadError && hostDeleteRunningCount > 0 && (
            <p className="host-deletion-error" role="alert">
              其中 {hostDeleteRunningCount} 个 Session 仍标记为 running；Host 离线不代表远端进程已停止，请先自行检查。
            </p>
          )}
          {hostDelete?.loadError && <p className="host-deletion-error" role="alert">无法加载关联 Workspaces：{hostDelete.loadError}</p>}
          {hostDelete?.actionError && <p className="host-deletion-error" role="alert">删除失败：{hostDelete.actionError}</p>}
          <p className="confirmation-copy">请先停止 Runtime Agent；若 Agent 重新连接，Host 会再次自动注册。</p>
          <div className="dialog-actions">
            <Button disabled={deletingHostID !== null} onClick={closeHostDelete}>取消</Button>
            <Button
              disabled={!hostDelete || hostDelete.loading || hostDelete.loadError !== null || deletingHostID !== null}
              onClick={() => void confirmHostDelete()}
              variant="danger"
            >
              {deletingHostID ? '正在删除…' : '删除 Host'}
            </Button>
          </div>
        </div>
      </Dialog>

      <Dialog
        description="仅删除 Hub 中的 Workspace 元数据，不会删除远端目录。被任何 Session 引用的 Workspace 无法删除。"
        onClose={() => setWorkspaceDeleteTarget(null)}
        open={workspaceDeleteTarget !== null}
        title="删除 Workspace？"
      >
        <div className="dialog-form">
          <p className="confirmation-copy">确认删除「{workspaceDeleteTarget?.name}」吗？</p>
          <code className="workspace-delete-path">{workspaceDeleteTarget?.path}</code>
          <div className="dialog-actions">
            <Button onClick={() => setWorkspaceDeleteTarget(null)}>取消</Button>
            <Button disabled={deletingWorkspaceID !== null} onClick={() => void confirmWorkspaceDelete()} variant="danger">
              {deletingWorkspaceID ? '正在删除…' : '删除 Workspace'}
            </Button>
          </div>
        </div>
      </Dialog>

      <Dialog
        description={tokenTarget ? `${tokenTarget.restart ? '恢复同一 Claude 会话并连接' : '连接'}「${tokenTarget.session.name}」的远端持久化 Session。` : '连接远端持久化 Session。'}
        onClose={() => setTokenTarget(null)}
        open={tokenTarget !== null}
        title={tokenTarget?.restart ? '恢复 Session' : '连接 Session'}
      >
        <form className="dialog-form" onSubmit={connectWithToken}>
          <Input
            autoComplete="off"
            autoFocus
            hint="仅保留在当前页面内存，不会保存。"
            id="terminal-token"
            label="Browser Token"
            onChange={(event) => setToken(event.target.value)}
            placeholder="输入连接令牌"
            spellCheck={false}
            type="password"
            value={token}
          />
          <div className="dialog-actions">
            <Button onClick={() => setTokenTarget(null)}>取消</Button>
            <Button disabled={!token} type="submit" variant="primary">
              {tokenTarget?.restart ? '恢复并打开' : '连接 Session'}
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
