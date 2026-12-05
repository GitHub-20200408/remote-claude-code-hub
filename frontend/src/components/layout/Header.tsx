import type { Theme } from '../../hooks/useTheme'
import { Icon } from '../common/Icon'
import { Button } from '../ui/Button'

interface HeaderProps {
  title: string
  theme: Theme
  loading: boolean
  onMenu: () => void
  onRefresh: () => void
  onToggleTheme: () => void
}

export function Header({ title, theme, loading, onMenu, onRefresh, onToggleTheme }: HeaderProps) {
  return (
    <header className="app-header">
      <div className="header-title">
        <Button className="mobile-menu" aria-label="打开导航" iconOnly onClick={onMenu} variant="ghost">
          <Icon name="menu" />
        </Button>
        <span>{title}</span>
      </div>
      <div className="header-actions">
        <Button
          aria-label="刷新工作区"
          className={loading ? 'is-loading' : ''}
          disabled={loading}
          iconOnly
          onClick={onRefresh}
          title="刷新工作区"
          variant="ghost"
        >
          <Icon name="refresh" />
        </Button>
        <Button
          aria-label={theme === 'light' ? '切换到深色主题' : '切换到浅色主题'}
          iconOnly
          onClick={onToggleTheme}
          title={theme === 'light' ? '切换到深色主题' : '切换到浅色主题'}
          variant="ghost"
        >
          <Icon name={theme === 'light' ? 'moon' : 'sun'} />
        </Button>
      </div>
    </header>
  )
}
