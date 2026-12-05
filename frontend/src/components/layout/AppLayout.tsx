import { useEffect, useState } from 'react'
import type { ReactNode } from 'react'
import type { Theme } from '../../hooks/useTheme'
import { Header } from './Header'
import { MainContent } from './MainContent'
import { Sidebar, type AppView } from './Sidebar'

interface AppLayoutProps {
  children: ReactNode
  theme: Theme
  title: string
  view: AppView
  loading: boolean
  onNavigate: (view: AppView) => void
  onRefresh: () => void
  onToggleTheme: () => void
}

export function AppLayout({
  children,
  theme,
  title,
  view,
  loading,
  onNavigate,
  onRefresh,
  onToggleTheme,
}: AppLayoutProps) {
  const [collapsed, setCollapsed] = useState(false)
  const [mobileOpen, setMobileOpen] = useState(false)

  useEffect(() => {
    if (!mobileOpen) return
    const closeOnEscape = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setMobileOpen(false)
    }
    document.addEventListener('keydown', closeOnEscape)
    return () => document.removeEventListener('keydown', closeOnEscape)
  }, [mobileOpen])

  return (
    <div className={`app-layout${collapsed ? ' has-collapsed-sidebar' : ''}`}>
      <a className="skip-link" href="#main-content">跳到主要内容</a>
      <Sidebar
        collapsed={collapsed}
        mobileOpen={mobileOpen}
        view={view}
        onCollapse={() => setCollapsed((current) => !current)}
        onClose={() => setMobileOpen(false)}
        onNavigate={onNavigate}
      />
      {mobileOpen && (
        <button className="sidebar-backdrop" aria-label="关闭导航" onClick={() => setMobileOpen(false)} type="button" />
      )}
      <div className="app-stage">
        <Header
          loading={loading}
          theme={theme}
          title={title}
          onMenu={() => setMobileOpen(true)}
          onRefresh={onRefresh}
          onToggleTheme={onToggleTheme}
        />
        <MainContent terminal={view === 'terminal'}>{children}</MainContent>
      </div>
    </div>
  )
}
