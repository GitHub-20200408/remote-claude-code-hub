import { useEffect, useId, useReducer, useRef, useState } from 'react'
import type { FormEvent, KeyboardEvent } from 'react'
import { Icon } from '../../components/common/Icon'
import { Button } from '../../components/ui/Button'
import { Dialog } from '../../components/ui/Dialog'
import type { Session } from '../../services/api/client'
import {
  ChatConnection,
  type ChatCommandArguments,
  type ChatCommandInfo,
  type ChatCommandName,
  type ChatCommandsCatalog,
  type ChatConnectionStatus,
} from '../../services/websocket/chatConnection'
import { chatReducer, createInitialChatState } from './chatReducer'
import { ChatTranscript } from './ChatTranscript'

const statusLabels: Record<ChatConnectionStatus, string> = {
  connecting: '正在连接',
  connected: '已连接',
  reconnecting: '等待重连',
  disconnected: '已断开',
  error: '连接错误',
}

const emptyCatalog: ChatCommandsCatalog = { commands: [], models: [] }
const localAliases: Record<string, ChatCommandName> = {
  cost: 'usage',
  stats: 'usage',
  checkpoint: 'rewind',
  undo: 'rewind',
}

function aliasesFor(command: ChatCommandInfo): string[] {
  const supportedLocalAliases = Object.entries(localAliases)
    .filter(([, target]) => target === command.name)
    .map(([alias]) => alias)
  return [...new Set([...command.aliases, ...supportedLocalAliases])]
}

function findCommand(token: string, catalog: ChatCommandsCatalog): ChatCommandInfo | undefined {
  const normalized = token.replace(/^\//, '').toLowerCase()
  return catalog.commands.find((command) => (
    command.name.toLowerCase() === normalized
    || aliasesFor(command).some((alias) => alias.toLowerCase() === normalized)
  ))
}

interface ChatPanelProps {
  session: Session
  token: string
  registerDispose: (dispose: (() => void) | null) => void
}

export function ChatPanel({ session, token, registerDispose }: ChatPanelProps) {
  const [state, dispatch] = useReducer(chatReducer, session.id, createInitialChatState)
  const connectionRef = useRef<ChatConnection | null>(null)
  const transcriptRef = useRef<HTMLDivElement>(null)
  const pendingCommandsRef = useRef<Set<string>>(new Set())
  const commandMenuID = useId()
  const modelSelectID = useId()
  const rewindTargetID = useId()
  const [status, setStatus] = useState<ChatConnectionStatus>('connecting')
  const [error, setError] = useState<string | null>(null)
  const [draft, setDraft] = useState('')
  const [sendPending, setSendPending] = useState(false)
  const [stopPending, setStopPending] = useState(false)
  const [catalog, setCatalog] = useState<ChatCommandsCatalog>(emptyCatalog)
  const [commandMenuDismissed, setCommandMenuDismissed] = useState(false)
  const [activeCommandIndex, setActiveCommandIndex] = useState(0)
  const [pendingCommands, setPendingCommands] = useState<ReadonlySet<string>>(new Set())
  const [modelDialogOpen, setModelDialogOpen] = useState(false)
  const [selectedModel, setSelectedModel] = useState('')
  const [rewindDialogOpen, setRewindDialogOpen] = useState(false)
  const [rewindTarget, setRewindTarget] = useState<string | null>(null)

  useEffect(() => {
    let active = true
    const pendingCommandIds = pendingCommandsRef.current
    dispatch({ type: 'reset' })
    const clearCommand = (clientCommandId: string) => {
      pendingCommandIds.delete(clientCommandId)
      setPendingCommands(new Set(pendingCommandIds))
    }
    const connection = new ChatConnection({
      sessionId: session.id,
      token,
      onStatus: (nextStatus) => {
        if (!active) return
        setStatus(nextStatus)
        if (nextStatus !== 'connected') {
          setSendPending(false)
          setStopPending(false)
          setCatalog(emptyCatalog)
          setCommandMenuDismissed(false)
          if (pendingCommandIds.size > 0) {
            pendingCommandIds.clear()
            setPendingCommands(new Set())
            setError('连接已断开，命令结果未知；请检查历史结果后手动重试。')
          }
        }
      },
      onError: (message) => {
        if (active) setError(message)
      },
      onEvent: (event) => {
        if (!active) return
        if (event.type === 'command_result') clearCommand(event.payload.client_command_id)
        dispatch({ type: 'event', event })
      },
      onReset: () => {
        if (active) dispatch({ type: 'reset' })
      },
      onSendAccepted: () => {
        if (active) setSendPending(false)
      },
      onSendRejected: () => {
        if (active) setSendPending(false)
      },
      onStopAccepted: () => {
        if (active) setStopPending(false)
      },
      onStopRejected: () => {
        if (active) setStopPending(false)
      },
      onCommandsListed: (nextCatalog) => {
        if (active) setCatalog(nextCatalog)
      },
      onCommandRejected: clearCommand,
    })
    connectionRef.current = connection
    registerDispose(() => connection.dispose())
    connection.start()

    return () => {
      active = false
      pendingCommandIds.clear()
      connection.dispose()
      registerDispose(null)
      connectionRef.current = null
    }
  }, [registerDispose, session.id, token])

  useEffect(() => {
    if (state.sequenceGap) connectionRef.current?.reconnect()
  }, [state.sequenceGap])

  useEffect(() => {
    const transcript = transcriptRef.current
    if (transcript) transcript.scrollTop = transcript.scrollHeight
  }, [state.completion, state.items])

  const commandPending = pendingCommands.size > 0
  const commandToken = draft.startsWith('/') && !/\s/.test(draft) ? draft.slice(1).toLowerCase() : null
  const matchingCommands = commandToken === null ? [] : catalog.commands.filter((command) => (
    command.name.toLowerCase().includes(commandToken)
    || aliasesFor(command).some((alias) => alias.toLowerCase().includes(commandToken))
  ))
  const selectedCommandIndex = Math.min(activeCommandIndex, Math.max(0, matchingCommands.length - 1))
  const activeCommand = matchingCommands[selectedCommandIndex]
  const commandMenuOpen = commandToken !== null && !commandMenuDismissed && matchingCommands.length > 0
  const rewindTargets = state.items.flatMap((item) => (
    item.kind === 'user' && item.claudeMessageId
      ? [{ id: item.claudeMessageId, text: item.text, timestamp: item.timestamp }]
      : []
  ))

  function selectCommand(command: ChatCommandInfo): void {
    setDraft(`/${command.name}${command.argument_hint ? ' ' : ''}`)
    setCommandMenuDismissed(true)
    setActiveCommandIndex(0)
  }

  function runCommand(name: ChatCommandName, commandArguments: ChatCommandArguments): boolean {
    if (status !== 'connected' || pendingCommandsRef.current.size > 0) return false
    const clientCommandId = connectionRef.current?.executeCommand(name, commandArguments)
    if (!clientCommandId) {
      setError('连接未就绪，命令尚未执行；重新连接后可手动重试。')
      return false
    }
    pendingCommandsRef.current.add(clientCommandId)
    setPendingCommands(new Set(pendingCommandsRef.current))
    setError(null)
    setDraft('')
    setCommandMenuDismissed(false)
    return true
  }

  function openModelDialog(): void {
    const current = catalog.models.find((model) => (
      model.value === state.model || model.resolved_model === state.model
    ))
    setSelectedModel(current?.value ?? catalog.models[0]?.value ?? '')
    setModelDialogOpen(true)
    setDraft('')
    setError(null)
  }

  function openRewindDialog(argument: string): void {
    const requestedTarget = rewindTargets.find((target) => target.id === argument)
    setRewindTarget(requestedTarget?.id ?? null)
    setRewindDialogOpen(true)
    setDraft('')
    setError(null)
  }

  function submitSlashCommand(text: string): void {
    const separator = text.search(/\s/)
    const token = separator < 0 ? text : text.slice(0, separator)
    const argument = separator < 0 ? '' : text.slice(separator).trim()
    const command = findCommand(token, catalog)
    if (!command) {
      setError(`不支持的斜杠命令：${token}。请从命令菜单选择当前 Runtime 支持的命令。`)
      return
    }

    if (command.name === 'model') {
      if (argument) runCommand('model', { model: argument })
      else openModelDialog()
      return
    }
    if (command.name === 'usage') {
      if (argument) {
        setError(`/${token.replace(/^\//, '')} 不接受参数。`)
        return
      }
      runCommand('usage', {})
      return
    }
    if (command.name === 'rewind') {
      openRewindDialog(argument)
      return
    }
    setError(`暂不支持执行 /${command.name}。`)
  }

  function submitDraft(): void {
    const text = draft.trim()
    if (!text || status !== 'connected' || sendPending || state.generating || commandPending) return
    if (text.startsWith('/')) {
      submitSlashCommand(text)
      return
    }
    const clientMessageId = connectionRef.current?.send(text)
    if (!clientMessageId) {
      setError('连接未就绪，消息尚未发送；重新连接后可手动重试。')
      return
    }
    setError(null)
    setDraft('')
    setSendPending(true)
  }

  function handleSubmit(event: FormEvent<HTMLFormElement>): void {
    event.preventDefault()
    submitDraft()
  }

  function handleKeyDown(event: KeyboardEvent<HTMLTextAreaElement>): void {
    if (event.nativeEvent.isComposing) return
    if (commandMenuOpen && activeCommand) {
      if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
        event.preventDefault()
        const direction = event.key === 'ArrowDown' ? 1 : -1
        setActiveCommandIndex((selectedCommandIndex + direction + matchingCommands.length) % matchingCommands.length)
        return
      }
      if (event.key === 'Tab' || (event.key === 'Enter' && !event.shiftKey)) {
        event.preventDefault()
        selectCommand(activeCommand)
        return
      }
      if (event.key === 'Escape') {
        event.preventDefault()
        setCommandMenuDismissed(true)
        return
      }
    }
    if (event.key === 'Enter' && !event.shiftKey) {
      event.preventDefault()
      submitDraft()
    }
  }

  function stopGenerating(): void {
    if (connectionRef.current?.stopGenerating()) setStopPending(true)
  }

  const completion = state.completion
  const completionSummary = completion
    ? `${completion.is_error ? 'Turn failed' : 'Completed'} · ${(completion.duration_ms / 1_000).toFixed(1)}s · ${completion.num_turns} turns`
    : null
  const selectedModelInfo = catalog.models.find((model) => model.value === selectedModel)

  return (
    <section className="chat-panel" aria-label={`${session.name} Chat`}>
      <div className="chat-transcript" ref={transcriptRef}>
        {error && <div className="chat-error" role="alert">{error}</div>}
        {state.items.length === 0 ? (
          <div className="chat-empty">
            <span className="chat-empty-icon" aria-hidden="true"><Icon name="chat" size={24} /></span>
            <h2>Structured Agent Chat</h2>
            <p>发送消息开始对话。工具调用与结果会按内容块顺序显示，并自动配对。</p>
          </div>
        ) : <ChatTranscript items={state.items} />}
        {state.generating && <div className="chat-generating" aria-live="polite">Claude is generating…</div>}
      </div>

      <div className="chat-composer">
        {commandPending && <div className="chat-command-pending" role="status">正在执行命令，等待最终结果…</div>}
        {state.generating && (
          <div className="chat-stop-row">
            <Button disabled={stopPending || status !== 'connected'} onClick={stopGenerating} size="small" variant="secondary">
              <Icon name="stop" size={13} />{stopPending ? 'Stopping…' : 'Stop generating'}
            </Button>
          </div>
        )}
        <div className="chat-composer-main">
          {commandMenuOpen && (
            <div className="chat-command-menu" id={commandMenuID} role="listbox" aria-label="斜杠命令">
              {matchingCommands.map((command, index) => (
                <button
                  aria-selected={index === selectedCommandIndex}
                  className={index === selectedCommandIndex ? 'is-active' : ''}
                  id={`${commandMenuID}-${command.name}`}
                  key={command.name}
                  onClick={() => selectCommand(command)}
                  onMouseDown={(event) => event.preventDefault()}
                  onMouseEnter={() => setActiveCommandIndex(index)}
                  role="option"
                  type="button"
                >
                  <span className="chat-command-name">/{command.name}<small>{command.argument_hint}</small></span>
                  <span className="chat-command-description">{command.description}</span>
                </button>
              ))}
            </div>
          )}
          <form onSubmit={handleSubmit}>
            <textarea
              aria-activedescendant={commandMenuOpen && activeCommand ? `${commandMenuID}-${activeCommand.name}` : undefined}
              aria-autocomplete={commandMenuOpen ? 'list' : undefined}
              aria-controls={commandMenuOpen ? commandMenuID : undefined}
              aria-expanded={commandMenuOpen ? true : undefined}
              aria-haspopup="listbox"
              aria-label="Message Claude"
              disabled={status !== 'connected'}
              onChange={(event) => {
                setDraft(event.target.value)
                setCommandMenuDismissed(false)
                setActiveCommandIndex(0)
              }}
              onKeyDown={handleKeyDown}
              placeholder={status === 'connected' ? 'Message Claude…' : '等待 Chat 连接…'}
              role={commandMenuOpen ? 'combobox' : undefined}
              rows={3}
              value={draft}
            />
            <div className="composer-bottom-row">
              <span>Enter 发送 · Shift+Enter 换行</span>
              <Button
                aria-label={sendPending ? 'Sending…' : 'Send message'}
                className="composer-send"
                disabled={!draft.trim() || status !== 'connected' || sendPending || state.generating || commandPending}
                iconOnly
                size="small"
                title={sendPending ? 'Sending…' : 'Send message'}
                type="submit"
                variant="primary"
              >
                <Icon name="send" size={15} />
              </Button>
            </div>
          </form>
        </div>
      </div>

      <footer className="terminal-footer chat-footer">
        <div className={`connection-state is-${status}`} aria-live="polite">
          <span className="status-dot" aria-hidden="true" />
          <span>{statusLabels[status]}</span>
        </div>
        <div className="chat-footer-details">
          <span>{state.model ? `Model · ${state.model}` : 'Markdown · GFM'}</span>
          {completionSummary && <span>{completionSummary}</span>}
        </div>
      </footer>

      <Dialog
        description="选择当前 Runtime 官方提供的模型。切换成功后，以命令结果中的真实模型为准。"
        onClose={() => setModelDialogOpen(false)}
        open={modelDialogOpen}
        title="选择模型"
      >
        <div className="dialog-form">
          {catalog.models.length > 0 ? (
            <div className="field">
              <label htmlFor={modelSelectID}>模型</label>
              <select id={modelSelectID} onChange={(event) => setSelectedModel(event.target.value)} value={selectedModel}>
                {catalog.models.map((model) => <option key={model.value} value={model.value}>{model.display_name}</option>)}
              </select>
              {selectedModelInfo && (
                <p className="field-hint">
                  {selectedModelInfo.description} <code>{selectedModelInfo.resolved_model}</code>
                </p>
              )}
            </div>
          ) : (
            <p className="confirmation-copy">当前 Runtime 未提供模型选项。仍可通过 <code>/model &lt;model&gt;</code> 输入受支持的模型别名。</p>
          )}
          <div className="dialog-actions">
            <Button onClick={() => setModelDialogOpen(false)}>取消</Button>
            <Button
              disabled={!selectedModel || commandPending || status !== 'connected'}
              onClick={() => {
                if (runCommand('model', { model: selectedModel })) setModelDialogOpen(false)
              }}
              variant="primary"
            >
              {commandPending ? '正在切换…' : '切换模型'}
            </Button>
          </div>
        </div>
      </Dialog>

      <Dialog
        description="只恢复文件，不回滚对话。Bash 命令和多数 Subagent 产生的改动不会撤销。"
        onClose={() => setRewindDialogOpen(false)}
        open={rewindDialogOpen}
        title="恢复到用户消息检查点？"
      >
        <div className="dialog-form">
          <p className="confirmation-copy">选择恢复目标。Hub 只会列出具有真实 Claude 消息 ID 的用户消息。</p>
          {rewindTargets.length > 0 ? (
            <div aria-labelledby={rewindTargetID} className="rewind-target-list" role="radiogroup">
              <span className="sr-only" id={rewindTargetID}>文件恢复目标</span>
              {rewindTargets.map((target) => (
                <label className="rewind-target" key={target.id}>
                  <input
                    checked={rewindTarget === target.id}
                    name={rewindTargetID}
                    onChange={() => setRewindTarget(target.id)}
                    type="radio"
                    value={target.id}
                  />
                  <span>
                    <strong>{target.text || '空消息'}</strong>
                    <small>{target.id} · <time dateTime={target.timestamp}>{target.timestamp}</time></small>
                  </span>
                </label>
              ))}
            </div>
          ) : (
            <p className="dialog-empty">没有可用的恢复目标。历史消息缺少真实 Claude 消息 ID 时不能用于文件恢复。</p>
          )}
          <div className="dialog-actions">
            <Button onClick={() => setRewindDialogOpen(false)}>取消</Button>
            <Button
              disabled={!rewindTarget || commandPending || status !== 'connected' || state.generating}
              onClick={() => {
                if (rewindTarget && runCommand('rewind', { user_message_id: rewindTarget, confirmed: true })) {
                  setRewindDialogOpen(false)
                }
              }}
              variant="danger"
            >
              {commandPending ? '正在恢复…' : '确认恢复文件'}
            </Button>
          </div>
        </div>
      </Dialog>
    </section>
  )
}
