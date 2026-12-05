import { useState } from 'react'
import type { FormEvent } from 'react'
import { Button } from '../../components/ui/Button'
import { Dialog } from '../../components/ui/Dialog'
import { Input } from '../../components/ui/Input'
import type { CreateSessionRequest, Host } from '../../services/api/client'

interface NewSessionDialogProps {
  open: boolean
  hosts: Host[]
  creating: boolean
  onClose: () => void
  onCreate: (input: CreateSessionRequest) => Promise<boolean>
}

export function NewSessionDialog({ open, hosts, creating, onClose, onCreate }: NewSessionDialogProps) {
  const [hostID, setHostID] = useState('')
  const [name, setName] = useState('')
  const [workingDirectory, setWorkingDirectory] = useState('')
  const onlineHosts = hosts.filter((host) => host.status === 'online')
  const selectedHost = onlineHosts.some((host) => host.id === hostID) ? hostID : (onlineHosts[0]?.id ?? '')

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const created = await onCreate({
      host_id: selectedHost,
      name: name.trim(),
      working_directory: workingDirectory.trim(),
    })
    if (!created) return
    setName('')
    setWorkingDirectory('')
    onClose()
  }

  return (
    <Dialog
      description="选择在线 Host 和项目目录，即可进入持久化终端。"
      onClose={onClose}
      open={open}
      title="New Session"
    >
      <form className="dialog-form" onSubmit={(event) => void handleSubmit(event)}>
        <div className="field">
          <label htmlFor="session-host">Host</label>
          <select
            disabled={onlineHosts.length === 0}
            id="session-host"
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
          id="session-name"
          label="名称"
          maxLength={120}
          onChange={(event) => setName(event.target.value)}
          placeholder="例如：api-refactor"
          required
          value={name}
        />
        <Input
          hint="Claude Code 将在此远端目录中运行。"
          id="working-directory"
          label="工作目录"
          onChange={(event) => setWorkingDirectory(event.target.value)}
          placeholder="/home/user/project"
          required
          spellCheck={false}
          value={workingDirectory}
        />
        <div className="dialog-actions">
          <Button onClick={onClose}>取消</Button>
          <Button disabled={creating || !selectedHost} type="submit" variant="primary">
            {creating ? '正在创建…' : '创建 Session'}
          </Button>
        </div>
      </form>
    </Dialog>
  )
}
