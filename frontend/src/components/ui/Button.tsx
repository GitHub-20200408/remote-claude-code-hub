import type { ButtonHTMLAttributes, ReactNode } from 'react'

interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  children: ReactNode
  variant?: 'primary' | 'secondary' | 'ghost' | 'danger'
  size?: 'small' | 'medium'
  iconOnly?: boolean
}

export function Button({
  children,
  className = '',
  variant = 'secondary',
  size = 'medium',
  iconOnly = false,
  type = 'button',
  ...props
}: ButtonProps) {
  return (
    <button
      className={`button is-${variant} is-${size}${iconOnly ? ' is-icon-only' : ''}${className ? ` ${className}` : ''}`}
      type={type}
      {...props}
    >
      {children}
    </button>
  )
}
