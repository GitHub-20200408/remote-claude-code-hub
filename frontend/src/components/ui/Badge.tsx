import type { ReactNode } from 'react'

interface BadgeProps {
  children: ReactNode
  tone?: 'neutral' | 'success' | 'warning' | 'danger'
  dot?: boolean
}

export function Badge({ children, tone = 'neutral', dot = false }: BadgeProps) {
  return (
    <span className={`badge is-${tone}`}>
      {dot && <span className="status-dot" aria-hidden="true" />}
      {children}
    </span>
  )
}
