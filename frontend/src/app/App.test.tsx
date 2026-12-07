import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import { SettingsPage } from '../features/settings/SettingsPage'
import { App } from './App'

describe('App', () => {
  it('renders the Claude-style workspace with real navigation and creation flows', () => {
    const markup = renderToStaticMarkup(<App />)

    expect(markup).toContain('Remote Claude')
    expect(markup).toContain('继续你的工作')
    expect(markup).toContain('Hosts')
    expect(markup).toContain('Sessions')
    expect(markup).toContain('Workspaces')
    expect(markup).not.toContain('Phase 5')
    expect(markup).toContain('General')
    expect(markup).toContain('Security')
    expect(markup).toContain('New Session')
    expect(markup).not.toContain('停止 Session？')
  })

  it('uses an unsaved password field for the terminal token', () => {
    const markup = renderToStaticMarkup(
      <SettingsPage
        theme="light"
        token=""
        view="security"
        onClearToken={() => undefined}
        onThemeChange={() => undefined}
        onTokenChange={() => undefined}
      />,
    )

    expect(markup).toContain('id="terminal-token"')
    expect(markup).toContain('type="password"')
    expect(markup).toContain('autoComplete="off"')
    expect(markup).toContain('仅保留在当前页面内存，不会保存。')
  })
})
