import { useState } from 'react'
import type { FormEvent } from 'react'
import { Button } from '../../components/ui/Button'
import { Dialog } from '../../components/ui/Dialog'
import { Input } from '../../components/ui/Input'
import type { CreateWorkspaceRequest, Host } from '../../services/api/client'

interface NewWorkspaceDialogProps {
  open: boolean
  hosts: Host[]
  creating: boolean
  onClose: () => void
  onCreate: (hostID: string, input: CreateWorkspaceRequest) => Promise<boolean>
}

export function NewWorkspaceDialog({ open, hosts, creating, onClose, onCreate }: NewWorkspaceDialogProps) {
  const [hostID, setHostID] = useState('')
  const [name, setName] = useState('')
  const [path, setPath] = useState('')
  const onlineHosts = hosts.filter((host) => host.status === 'online')
  const selectedHost = onlineHosts.some((host) => host.id === hostID) ? hostID : (onlineHosts[0]?.id ?? '')

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const created = await onCreate(selectedHost, { name: name.trim(), path: path.trim() })
    if (!created) return
    setName('')
    setPath('')
    onClose()
  }

  return (
    <Dialog
      description="将 Host 上的项目目录注册为可复用 Workspace，添加前会由 Runtime Agent 验证。"
      onClose={onClose}
      open={open}
      title="Add Workspace"
    >
      <form className="dialog-form" onSubmit={(event) => void handleSubmit(event)}>
        <div className="field">
          <label htmlFor="workspace-host">Host</label>
          <select
            disabled={creating || onlineHosts.length === 0}
            id="workspace-host"
            onChange={(event) => setHostID(event.target.value)}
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
          id="workspace-name"
          label="名称"
          maxLength={120}
          onChange={(event) => setName(event.target.value)}
          placeholder="例如：api-service"
          required
          value={name}
        />
        <Input
          disabled={creating}
          hint="输入 Host 上的绝对路径；Agent 会验证并保存解析后的 canonical path。"
          id="workspace-path"
          label="项目目录"
          onChange={(event) => setPath(event.target.value)}
          placeholder="/home/user/project"
          required
          spellCheck={false}
          value={path}
        />
        <div className="dialog-actions">
          <Button disabled={creating} onClick={onClose}>取消</Button>
          <Button disabled={creating || !selectedHost || !name.trim() || !path.trim()} type="submit" variant="primary">
            {creating ? '正在添加…' : 'Add Workspace'}
          </Button>
        </div>
      </form>
    </Dialog>
  )
}
