import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { Button } from '../../components/ui/Button'
import { Dialog } from '../../components/ui/Dialog'
import { Input } from '../../components/ui/Input'
import { listWorkspaces } from '../../services/api/client'
import type { CreateSessionRequest, Host, Workspace } from '../../services/api/client'
import { isWorkspaceValid } from '../workspaces/workspaceMeta'

interface NewSessionDialogProps {
  open: boolean
  hosts: Host[]
  creating: boolean
  onClose: () => void
  onCreate: (input: CreateSessionRequest) => Promise<boolean>
}

interface WorkspaceResult {
  hostID: string
  workspaces: Workspace[]
  error: string
}

export function NewSessionDialog({ open, hosts, creating, onClose, onCreate }: NewSessionDialogProps) {
  const [hostID, setHostID] = useState('')
  const [name, setName] = useState('')
  const [workspaceID, setWorkspaceID] = useState('')
  const [workspaceResult, setWorkspaceResult] = useState<WorkspaceResult | null>(null)
  const onlineHosts = hosts.filter((host) => host.status === 'online')
  const selectedHost = onlineHosts.some((host) => host.id === hostID) ? hostID : (onlineHosts[0]?.id ?? '')
  const currentResult = workspaceResult?.hostID === selectedHost ? workspaceResult : null
  const workspacesLoading = Boolean(open && selectedHost && !currentResult)
  const validWorkspaces = (currentResult?.workspaces ?? []).filter(isWorkspaceValid)
  const selectedWorkspace = validWorkspaces.some((workspace) => workspace.id === workspaceID) ? workspaceID : ''

  useEffect(() => {
    if (!open || !selectedHost) return
    const controller = new AbortController()
    void listWorkspaces(selectedHost, controller.signal)
      .then((workspaces) => {
        if (controller.signal.aborted) return
        setWorkspaceResult({ hostID: selectedHost, workspaces, error: '' })
        const valid = workspaces.filter(isWorkspaceValid)
        setWorkspaceID((current) => valid.some((workspace) => workspace.id === current) ? current : (valid[0]?.id ?? ''))
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted) return
        setWorkspaceResult({
          hostID: selectedHost,
          workspaces: [],
          error: error instanceof Error ? error.message : 'Workspace 加载失败，请稍后重试。',
        })
        setWorkspaceID('')
      })
    return () => controller.abort()
  }, [open, selectedHost])

  function closeDialog(): void {
    setWorkspaceResult(null)
    setWorkspaceID('')
    onClose()
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const created = await onCreate({
      host_id: selectedHost,
      name: name.trim(),
      workspace_id: selectedWorkspace,
    })
    if (!created) return
    setName('')
    closeDialog()
  }

  return (
    <Dialog
      description="选择在线 Host 和已验证 Workspace，创建持久化 Claude Session，支持 Terminal 与结构化 Chat。"
      onClose={closeDialog}
      open={open}
      title="New Session"
    >
      <form className="dialog-form" onSubmit={(event) => void handleSubmit(event)}>
        <div className="field">
          <label htmlFor="session-host">Host</label>
          <select
            disabled={creating || onlineHosts.length === 0}
            id="session-host"
            onChange={(event) => {
              setHostID(event.target.value)
              setWorkspaceID('')
            }}
            required
            value={selectedHost}
          >
            {onlineHosts.length === 0 && <option value="">暂无在线 Host</option>}
            {onlineHosts.map((host) => <option key={host.id} value={host.id}>{host.hostname}</option>)}
          </select>
        </div>
        <Input
          autoFocus
          disabled={creating}
          id="session-name"
          label="名称"
          maxLength={120}
          onChange={(event) => setName(event.target.value)}
          placeholder="例如：api-refactor"
          required
          value={name}
        />
        <div className="field">
          <label htmlFor="session-workspace">Workspace</label>
          <select
            aria-describedby="session-workspace-hint"
            disabled={creating || workspacesLoading || validWorkspaces.length === 0}
            id="session-workspace"
            onChange={(event) => setWorkspaceID(event.target.value)}
            required
            value={selectedWorkspace}
          >
            {workspacesLoading && <option value="">正在加载 Workspaces…</option>}
            {!workspacesLoading && currentResult?.error && <option value="">Workspace 加载失败</option>}
            {!workspacesLoading && !currentResult?.error && validWorkspaces.length === 0 && <option value="">暂无已验证 Workspace</option>}
            {validWorkspaces.map((workspace) => (
              <option key={workspace.id} value={workspace.id}>{workspace.name} · {workspace.path}</option>
            ))}
          </select>
          <span className={`field-hint${currentResult?.error ? ' is-error' : ''}`} id="session-workspace-hint">
            {workspacesLoading
              ? '正在加载所选 Host 的 Workspaces。'
              : currentResult?.error
                ? currentResult.error
                : validWorkspaces.length === 0
                  ? '请先在 Workspaces 页面添加或重新验证 Workspace。'
                  : '仅显示已通过验证的 Workspace；Session 将使用其 canonical path。'}
          </span>
        </div>
        <div className="dialog-actions">
          <Button disabled={creating} onClick={closeDialog}>取消</Button>
          <Button disabled={creating || workspacesLoading || !selectedHost || !selectedWorkspace || !name.trim()} type="submit" variant="primary">
            {creating ? '正在创建…' : '创建 Session'}
          </Button>
        </div>
      </form>
    </Dialog>
  )
}
