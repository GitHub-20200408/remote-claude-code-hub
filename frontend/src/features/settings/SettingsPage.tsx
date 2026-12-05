import { Icon } from '../../components/common/Icon'
import { Button } from '../../components/ui/Button'
import { Input } from '../../components/ui/Input'
import type { Theme } from '../../hooks/useTheme'
import type { AppView } from '../../components/layout/Sidebar'

interface SettingsPageProps {
  view: Extract<AppView, 'general' | 'security' | 'about'>
  theme: Theme
  token: string
  onThemeChange: (theme: Theme) => void
  onTokenChange: (token: string) => void
  onClearToken: () => void
}

export function SettingsPage({ view, theme, token, onThemeChange, onTokenChange, onClearToken }: SettingsPageProps) {
  if (view === 'general') {
    return (
      <div className="page settings-page">
        <header className="page-header"><div><h1>General</h1><p>调整工作区的外观和阅读体验。</p></div></header>
        <section className="settings-section" aria-labelledby="appearance-heading">
          <div>
            <h2 id="appearance-heading">外观主题</h2>
            <p>默认使用浅色主题，选择会保存在当前浏览器中。</p>
          </div>
          <div className="theme-options" role="group" aria-label="外观主题">
            <button aria-pressed={theme === 'light'} className={theme === 'light' ? 'is-selected' : ''} onClick={() => onThemeChange('light')} type="button">
              <Icon name="sun" /><span><strong>Light</strong><small>温暖、明亮的 Claude 风格</small></span>
            </button>
            <button aria-pressed={theme === 'dark'} className={theme === 'dark' ? 'is-selected' : ''} onClick={() => onThemeChange('dark')} type="button">
              <Icon name="moon" /><span><strong>Dark</strong><small>低眩光，并优化 Terminal ANSI 色彩</small></span>
            </button>
          </div>
        </section>
      </div>
    )
  }

  if (view === 'security') {
    return (
      <div className="page settings-page">
        <header className="page-header"><div><h1>Security</h1><p>管理当前页面用于连接 Terminal 的凭证。</p></div></header>
        <section className="settings-section is-stacked" aria-labelledby="terminal-access-heading">
          <div>
            <h2 id="terminal-access-heading">Terminal access</h2>
            <p>Token 仅用于首条 attach 消息，不会写入 URL、本地存储或日志。</p>
          </div>
          <Input
            autoComplete="off"
            hint={`仅保留在当前页面内存，不会保存。${token ? ' 更改只会影响之后打开的 Terminal。' : ''}`}
            id="terminal-token"
            label="Terminal Token"
            onChange={(event) => onTokenChange(event.target.value)}
            placeholder="输入连接令牌"
            spellCheck={false}
            type="password"
            value={token}
          />
          <div className="settings-inline-status">
            <span className={`status-dot${token ? ' is-success' : ''}`} aria-hidden="true" />
            <span>{token ? '当前页面已持有 Token' : '尚未设置 Token'}</span>
            {token && <Button onClick={onClearToken} size="small" variant="ghost">清除 Token</Button>}
          </div>
        </section>
      </div>
    )
  }

  return (
    <div className="page settings-page">
      <header className="page-header"><div><h1>About</h1><p>Remote Claude Code Hub 的产品与连接信息。</p></div></header>
      <section className="about-content">
        <span className="about-mark" aria-hidden="true">R</span>
        <h2>Remote Claude Code Hub</h2>
        <p>一个以 Claude 工作方式为核心的远程 AI Agent 工作空间。当前版本提供 Host 管理、持久化 Sessions 与 Web Terminal。</p>
        <dl>
          <div><dt>Version</dt><dd>V1 · Phase 4</dd></div>
          <div><dt>Terminal</dt><dd>xterm.js · Binary Frame v1</dd></div>
          <div><dt>Runtime</dt><dd>tmux · Claude Code</dd></div>
        </dl>
      </section>
    </div>
  )
}
