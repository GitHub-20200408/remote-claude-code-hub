import { Button } from '../../components/ui/Button'
import { Dialog } from '../../components/ui/Dialog'
import type { Session } from '../../services/api/client'

interface DeleteSessionDialogProps {
  target: Session | null
  deleting: boolean
  deleteHistory: boolean
  onDeleteHistoryChange: (value: boolean) => void
  onClose: () => void
  onConfirm: () => void
}

export function DeleteSessionDialog({
  target,
  deleting,
  deleteHistory,
  onDeleteHistoryChange,
  onClose,
  onConfirm,
}: DeleteSessionDialogProps) {
  return (
    <Dialog
      description="删除 Hub Session 时，可以同时清理该任务当前激活的 Claude UUID 对应的服务器历史。"
      onClose={onClose}
      open={target !== null}
      title="删除 Session？"
    >
      <div className="dialog-form">
        <p className="confirmation-copy">
          确认删除「{target?.name}」吗？如果远端进程仍在运行，会先停止进程并清理 tmux。工作目录和其他 Claude 会话不受影响。
        </p>
        <label className="history-delete-option">
          <input
            checked={deleteHistory}
            disabled={deleting}
            onChange={(event) => onDeleteHistoryChange(event.target.checked)}
            type="checkbox"
          />
          <span>
            <strong>同时删除 Claude 历史</strong>
            <small>删除该任务当前激活 UUID 的项目历史及匹配的全局历史记录，此操作不可恢复。</small>
          </span>
        </label>
        <div className="dialog-actions">
          <Button onClick={onClose}>取消</Button>
          <Button disabled={deleting} onClick={onConfirm} variant="danger">
            {deleting ? '正在删除…' : '删除 Session'}
          </Button>
        </div>
      </div>
    </Dialog>
  )
}
