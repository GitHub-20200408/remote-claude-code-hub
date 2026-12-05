import { Icon, type IconName } from '../common/Icon'
import { Button } from '../ui/Button'

export type AppView = 'home' | 'sessions' | 'hosts' | 'terminal' | 'general' | 'security' | 'about'

interface SidebarProps {
  collapsed: boolean
  mobileOpen: boolean
  view: AppView
  onCollapse: () => void
  onClose: () => void
  onNavigate: (view: AppView) => void
}

const mainItems: Array<{ id: AppView; label: string; icon: IconName }> = [
  { id: 'home', label: 'Home', icon: 'home' },
  { id: 'sessions', label: 'Sessions', icon: 'sessions' },
  { id: 'hosts', label: 'Hosts', icon: 'hosts' },
]

const settingsItems: Array<{ id: AppView; label: string; icon: IconName }> = [
  { id: 'general', label: 'General', icon: 'settings' },
  { id: 'security', label: 'Security', icon: 'security' },
  { id: 'about', label: 'About', icon: 'about' },
]

export function Sidebar({ collapsed, mobileOpen, view, onCollapse, onClose, onNavigate }: SidebarProps) {
  const navigate = (next: AppView) => {
    onNavigate(next)
    onClose()
  }

  const renderItem = (item: { id: AppView; label: string; icon: IconName }) => {
    const current = view === item.id || (view === 'terminal' && item.id === 'sessions')
    return (
      <li key={item.id}>
        <button
          aria-current={current ? 'page' : undefined}
          className={`nav-item${current ? ' is-active' : ''}`}
          onClick={() => navigate(item.id)}
          title={collapsed ? item.label : undefined}
          type="button"
        >
          <Icon name={item.icon} size={19} />
          <span className="nav-label">{item.label}</span>
        </button>
      </li>
    )
  }

  return (
    <aside className={`sidebar${collapsed ? ' is-collapsed' : ''}${mobileOpen ? ' is-mobile-open' : ''}`} aria-label="主导航">
      <div className="brand-row">
        <button className="brand" onClick={() => navigate('home')} title="Remote Claude Code Hub" type="button">
          <span className="brand-mark" aria-hidden="true">R</span>
          <span className="brand-copy">
            <strong>Remote Claude</strong>
            <span>Code Hub</span>
          </span>
        </button>
        <Button className="mobile-close" aria-label="关闭导航" iconOnly onClick={onClose} variant="ghost">
          <Icon name="close" />
        </Button>
      </div>

      <nav className="navigation">
        <div className="nav-group">
          <span className="nav-section-label">Main</span>
          <ul>{mainItems.map(renderItem)}</ul>
          <div className="nav-item is-disabled" aria-disabled="true" title="Workspaces 将在 Phase 5 提供">
            <Icon name="workspaces" size={19} />
            <span className="nav-label">Workspaces</span>
            <span className="nav-badge">Phase 5</span>
          </div>
        </div>
        <div className="nav-group">
          <span className="nav-section-label">Settings</span>
          <ul>{settingsItems.map(renderItem)}</ul>
        </div>
      </nav>

      <div className="sidebar-footer">
        <span className="workspace-edition">AI Agent workspace</span>
        <Button
          aria-label={collapsed ? '展开侧边栏' : '收起侧边栏'}
          className="collapse-button"
          iconOnly
          onClick={onCollapse}
          title={collapsed ? '展开侧边栏' : '收起侧边栏'}
          variant="ghost"
        >
          <Icon name="panel" />
        </Button>
      </div>
    </aside>
  )
}
