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
        <header className="page-header"><div><h1>Security</h1><p>管理当前页面用于 Terminal 和 Chat WebSocket 连接的 Browser Token。</p></div></header>
        <section className="settings-section is-stacked" aria-labelledby="terminal-access-heading">
          <div>
            <h2 id="terminal-access-heading">Browser access</h2>
            <p>Browser Token 仅用于 Terminal/Chat 的首条 attach 消息，不代替 API 鉴权；不会写入 URL、本地存储或日志。</p>
          </div>
          <Input
            autoComplete="off"
            hint={`仅保留在当前页面内存，不会保存。${token ? ' 更改只会影响之后建立的 Terminal/Chat 连接。' : ''}`}
            id="terminal-token"
            label="Browser Token"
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
        <p>一个以 Claude 工作方式为核心的远程 AI Agent 工作空间。当前版本提供 Host 与 Workspace 管理、持久化 Sessions、Web Terminal、结构化 Agent Chat、斜杠命令和 Host 离线安全删除。</p>
        <dl>
          <div><dt>Version</dt><dd>V1 · Phase 7 部署基线</dd></div>
          <div><dt>Terminal</dt><dd>xterm.js · Binary Frame v1</dd></div>
          <div><dt>Chat</dt><dd>Structured Agent Chat · Slash Commands</dd></div>
          <div><dt>Runtime</dt><dd>tmux · Claude Code</dd></div>
          <div><dt>Deployment</dt><dd>Nginx · HTTPS/WSS · systemd 部署资产</dd></div>
          <div><dt>Operations</dt><dd>Token 生成/轮换 · SQLite 备份/恢复</dd></div>
          <div><dt>Access</dt><dd>共享凭证 · 多用户身份与细粒度权限待完善</dd></div>
        </dl>
      </section>
    </div>
  )
}
