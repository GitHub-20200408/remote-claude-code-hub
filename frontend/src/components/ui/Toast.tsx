import { Icon } from '../common/Icon'
import { Button } from './Button'

export interface ToastMessage {
  tone: 'success' | 'error'
  title: string
  detail: string
}

export function Toast({ message, onDismiss }: { message: ToastMessage; onDismiss: () => void }) {
  return (
    <div className={`toast is-${message.tone}`} role={message.tone === 'error' ? 'alert' : 'status'}>
      <span className="toast-icon" aria-hidden="true">
        <Icon name={message.tone === 'success' ? 'check' : 'about'} />
      </span>
      <div>
        <strong>{message.title}</strong>
        <p>{message.detail}</p>
      </div>
      <Button aria-label="关闭通知" iconOnly onClick={onDismiss} variant="ghost" size="small">
        <Icon name="close" />
      </Button>
    </div>
  )
}
