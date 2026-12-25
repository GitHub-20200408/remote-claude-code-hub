import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import type { Session } from '../../services/api/client'
import { DeleteSessionDialog } from './DeleteSessionDialog'
import { SessionsPage } from './SessionsPage'

const session: Session = {
  id: 'session-1',
  request_id: 'request-1',
  host_id: 'host-1',
  name: 'Stopped work',
  state: 'stopped',
  mode: 'terminal',
  working_directory: '/home/q',
  created_at: '2026-12-05T00:00:00Z',
  updated_at: '2026-12-05T00:00:00Z',
}

function renderSession(current: Session): string {
  return renderToStaticMarkup(
    <SessionsPage
      deletingID={null}
      hosts={[]}
      loading={false}
      restartingID={null}
      sessions={[current]}
      stoppingID={null}
      onNewSession={() => undefined}
      onOpenSession={() => undefined}
      onRequestDelete={() => undefined}
      onRequestStop={() => undefined}
    />,
  )
}

describe('SessionsPage lifecycle actions', () => {
  it('offers resume and delete instead of an invalid open action for stopped sessions', () => {
    const markup = renderSession(session)
    expect(markup).toContain('Resume')
    expect(markup).toContain('Delete')
    expect(markup).not.toContain('>Open <')
    expect(markup).not.toContain('>Stop<')
  })

  it('keeps open, stop, and delete available for running sessions', () => {
    const markup = renderSession({ ...session, state: 'running' })
    expect(markup).toContain('Open')
    expect(markup).toContain('Stop')
    expect(markup).toContain('Delete')
    expect(markup).not.toContain('Resume')
  })

  it('checks irreversible Claude history deletion explicitly', () => {
    const markup = renderToStaticMarkup(
      <DeleteSessionDialog
        deleteHistory
        deleting={false}
        target={session}
        onClose={() => undefined}
        onConfirm={() => undefined}
        onDeleteHistoryChange={() => undefined}
      />,
    )
    expect(markup).toContain('同时删除 Claude 历史')
    expect(markup).toContain('checked=""')
    expect(markup).toContain('不可恢复')
    expect(markup).toContain('工作目录和其他 Claude 会话不受影响')
  })
})
