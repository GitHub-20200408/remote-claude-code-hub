import { useEffect, useRef, useState } from 'react'
import { FitAddon } from '@xterm/addon-fit'
import { Terminal } from '@xterm/xterm'
import type { ITheme } from '@xterm/xterm'
import '@xterm/xterm/css/xterm.css'
import type { Theme } from '../../hooks/useTheme'
import type { Session } from '../../services/api/client'
import {
  TerminalConnection,
  type TerminalConnectionStatus,
} from '../../services/websocket/terminalConnection'
import { TerminalToolbar } from './TerminalToolbar'

const statusLabels: Record<TerminalConnectionStatus, string> = {
  connecting: '正在连接',
  connected: '已连接',
  reconnecting: '等待重连',
  disconnected: '已断开',
  error: '连接错误',
}

const terminalThemes: Record<Theme, ITheme> = {
  light: {
    background: '#FFFFFF',
    foreground: '#0B0B0B',
    cursor: '#D97757',
    cursorAccent: '#FFFFFF',
    selectionBackground: '#EDECE8',
    black: '#0B0B0B',
    brightBlack: '#52514E',
    red: '#BF4D43',
    brightRed: '#A63D35',
    green: '#2D8A4E',
    brightGreen: '#216B3B',
    yellow: '#8A5A00',
    brightYellow: '#6F4A00',
    blue: '#2B5F8A',
    brightBlue: '#1F6FE5',
    magenta: '#825F87',
    brightMagenta: '#6F4675',
    cyan: '#32736F',
    brightCyan: '#255F5C',
    white: '#52514E',
    brightWhite: '#0B0B0B',
  },
  dark: {
    background: '#181715',
    foreground: '#EEEAE2',
    cursor: '#D18A68',
    cursorAccent: '#181715',
    selectionBackground: '#51443B',
    black: '#181715',
    brightBlack: '#817B73',
    red: '#E28B79',
    green: '#94B896',
    yellow: '#D2AE72',
    blue: '#8EAFC4',
    magenta: '#BEA0BE',
    cyan: '#86B9B2',
    white: '#EEEAE2',
  },
}

interface TerminalPanelProps {
  session: Session
  hostname: string
  token: string
  theme: Theme
  stopping: boolean
  restarting: boolean
  deleting: boolean
  onReconnect: () => void
  onRestart: () => void
  onStop: () => void
  onDelete: () => void
}

export function TerminalPanel({
  session,
  hostname,
  token,
  theme,
  stopping,
  restarting,
  deleting,
  onReconnect,
  onRestart,
  onStop,
  onDelete,
}: TerminalPanelProps) {
  const containerRef = useRef<HTMLDivElement>(null)
  const workspaceRef = useRef<HTMLElement>(null)
  const terminalRef = useRef<Terminal | null>(null)
  const connectionRef = useRef<TerminalConnection | null>(null)
  const themeRef = useRef(theme)
  const [status, setStatus] = useState<TerminalConnectionStatus>('connecting')
  const [error, setError] = useState<string | null>(null)
  const [dimensions, setDimensions] = useState({ cols: 80, rows: 24 })
  const [fullscreen, setFullscreen] = useState(false)

  useEffect(() => {
    const container = containerRef.current
    if (!container) return

    let active = true
    const terminal = new Terminal({
      cols: 80,
      rows: 24,
      cursorBlink: !window.matchMedia('(prefers-reduced-motion: reduce)').matches,
      disableStdin: true,
      fontFamily: '"JetBrains Mono", "SFMono-Regular", Consolas, "Liberation Mono", monospace',
      fontSize: 13,
      lineHeight: 1.45,
      scrollback: 5_000,
      theme: terminalThemes[themeRef.current],
    })
    terminalRef.current = terminal
    const fitAddon = new FitAddon()
    terminal.loadAddon(fitAddon)
    terminal.open(container)
    fitAddon.fit()
    setDimensions({ cols: terminal.cols, rows: terminal.rows })

    const connection = new TerminalConnection({
      sessionId: session.id,
      token,
      cols: terminal.cols,
      rows: terminal.rows,
      onStatus: (nextStatus) => {
        if (!active) return
        terminal.options.disableStdin = nextStatus !== 'connected'
        setStatus(nextStatus)
      },
      onError: (message) => {
        if (active) setError(message)
      },
      onOutput: (payload) => {
        if (active) terminal.write(payload)
      },
      onReset: () => {
        if (active) terminal.clear()
      },
    })
    connectionRef.current = connection
    const dataSubscription = terminal.onData((data) => connection.sendInput(data))
    const resizeSubscription = terminal.onResize(({ cols, rows }) => {
      setDimensions({ cols, rows })
      connection.resize(cols, rows)
    })
    const fit = () => fitAddon.fit()
    const observer = new ResizeObserver(fit)
    observer.observe(container)
    window.addEventListener('resize', fit)
    connection.start()

    return () => {
      active = false
      observer.disconnect()
      window.removeEventListener('resize', fit)
      dataSubscription.dispose()
      resizeSubscription.dispose()
      connection.dispose()
      terminal.dispose()
      connectionRef.current = null
      terminalRef.current = null
    }
  }, [session.id, token])

  useEffect(() => {
    themeRef.current = theme
    if (terminalRef.current) terminalRef.current.options.theme = terminalThemes[theme]
  }, [theme])

  useEffect(() => {
    const handleFullscreen = () => setFullscreen(document.fullscreenElement === workspaceRef.current)
    document.addEventListener('fullscreenchange', handleFullscreen)
    return () => document.removeEventListener('fullscreenchange', handleFullscreen)
  }, [])

  async function toggleFullscreen() {
    try {
      if (document.fullscreenElement) await document.exitFullscreen()
      else if (workspaceRef.current) await workspaceRef.current.requestFullscreen()
    } catch {
      setError('当前浏览器无法进入全屏模式。')
    }
  }

  return (
    <section className="terminal-workspace" ref={workspaceRef} aria-label={`${session.name} Terminal`}>
      <TerminalToolbar
        deleting={deleting}
        fullscreen={fullscreen}
        hostname={hostname}
        restarting={restarting}
        onDelete={onDelete}
        onFullscreen={() => void toggleFullscreen()}
        onReconnect={() => {
          setError(null)
          onReconnect()
        }}
        onRestart={onRestart}
        onStop={onStop}
        session={session}
        stopping={stopping}
      />
      <div className="terminal-body">
        {error && <div className="terminal-error" role="alert">{error}</div>}
        <div
          className="xterm-container"
          ref={containerRef}
          role="application"
          aria-label={`${session.name} 终端`}
        />
      </div>
      <footer className="terminal-footer">
        <div className={`connection-state is-${status}`} aria-live="polite">
          <span className="status-dot" aria-hidden="true" />
          <span>{statusLabels[status]}</span>
        </div>
        <span>{dimensions.cols} × {dimensions.rows}</span>
      </footer>
    </section>
  )
}
