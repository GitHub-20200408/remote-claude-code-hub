import type { ReactNode } from 'react'

export function MainContent({ children, terminal = false }: { children: ReactNode; terminal?: boolean }) {
  return (
    <main className={`main-content${terminal ? ' is-terminal' : ''}`} id="main-content" tabIndex={-1}>
      {children}
    </main>
  )
}
