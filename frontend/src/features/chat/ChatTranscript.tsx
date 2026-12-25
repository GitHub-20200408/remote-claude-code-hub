import ReactMarkdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import type {
  ModelCommandResult,
  ModelUsage,
  NestedUsageCommandResult,
  RewindCommandResult,
  UsageCommandResult,
} from '../../services/websocket/chatConnection'
import type { ChatItem, CommandResultChatItem } from './chatReducer'

function formatToolInput(input: unknown): string {
  if (typeof input === 'string') return input
  return JSON.stringify(input, null, 2) ?? String(input)
}

function formatNumber(value: number | undefined): string {
  return value === undefined ? '—' : new Intl.NumberFormat('en-US').format(value)
}

function formatCost(value: number): string {
  return `$${value.toFixed(4)} USD`
}

function formatDuration(milliseconds: number): string {
  if (milliseconds < 60_000) return `${(milliseconds / 1_000).toFixed(1)}s`
  const minutes = Math.floor(milliseconds / 60_000)
  const seconds = Math.round((milliseconds % 60_000) / 1_000)
  return `${minutes}m ${seconds}s`
}

function modelResult(item: CommandResultChatItem): ModelCommandResult | null {
  const result = item.result
  return result && 'model' in result ? result : null
}

function usageResult(item: CommandResultChatItem): UsageCommandResult | NestedUsageCommandResult | null {
  const result = item.result
  return result && ('model_usage' in result || 'session' in result) ? result : null
}

function rewindResult(item: CommandResultChatItem): RewindCommandResult | null {
  const result = item.result
  return result && 'files_changed' in result ? result : null
}

function ModelUsageTable({ modelUsage }: { modelUsage: Record<string, ModelUsage> }) {
  const entries = Object.entries(modelUsage)
  if (entries.length === 0) return <p className="chat-command-note">官方结果没有提供分模型用量。</p>
  return (
    <div className="chat-usage-table-wrap">
      <table className="chat-usage-table">
        <caption>各模型 Token 与成本</caption>
        <thead>
          <tr>
            <th scope="col">模型</th>
            <th scope="col">输入</th>
            <th scope="col">输出</th>
            <th scope="col">缓存写入</th>
            <th scope="col">缓存读取</th>
            <th scope="col">成本</th>
          </tr>
        </thead>
        <tbody>
          {entries.map(([model, usage]) => (
            <tr key={model}>
              <th scope="row">{model}</th>
              <td>{formatNumber(usage.input_tokens)}</td>
              <td>{formatNumber(usage.output_tokens)}</td>
              <td>{formatNumber(usage.cache_creation_input_tokens)}</td>
              <td>{formatNumber(usage.cache_read_input_tokens)}</td>
              <td>{usage.cost_usd === undefined ? '—' : formatCost(usage.cost_usd)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

function CommandResultBody({ item }: { item: CommandResultChatItem }) {
  if (item.error || item.status !== 'success') {
    return <p className="chat-command-error-message">{item.error?.message ?? '命令执行失败，未返回详细错误。'}</p>
  }

  if (item.command === 'model') {
    const result = modelResult(item)
    return result ? (
      <dl className="chat-command-model">
        <dt>当前模型</dt>
        <dd><code>{result.model}</code></dd>
      </dl>
    ) : <p className="chat-command-note">模型命令已完成，未返回模型信息。</p>
  }

  if (item.command === 'usage') {
    const result = usageResult(item)
    if (!result) return <p className="chat-command-note">用量命令已完成，未返回结构化用量。</p>
    const session = 'session' in result ? result.session : result
    return (
      <>
        <dl className="chat-command-metrics">
          <div><dt>Session 成本</dt><dd>{formatCost(session.total_cost_usd)}</dd></div>
          <div><dt>总时长</dt><dd>{formatDuration(session.total_duration_ms)}</dd></div>
          <div><dt>API 时长</dt><dd>{formatDuration(session.total_api_duration_ms)}</dd></div>
          <div><dt>新增代码行</dt><dd>+{formatNumber(session.total_lines_added)}</dd></div>
          <div><dt>删除代码行</dt><dd>−{formatNumber(session.total_lines_removed)}</dd></div>
          {result.subscription_type && <div><dt>订阅类型</dt><dd>{result.subscription_type}</dd></div>}
        </dl>
        <ModelUsageTable modelUsage={session.model_usage} />
        {!result.rate_limits_available && (
          <p className="chat-command-note">当前账号没有可用的订阅额度数据；上方仅为本 Session 的实际用量与成本。</p>
        )}
        {result.rate_limits_available && result.rate_limits !== undefined && (
          <details className="chat-rate-limits">
            <summary>订阅额度</summary>
            <pre>{JSON.stringify(result.rate_limits, null, 2)}</pre>
          </details>
        )}
      </>
    )
  }

  const result = rewindResult(item)
  if (!result) return <p className="chat-command-note">恢复命令已完成，未返回结构化文件结果。</p>
  return (
    <>
      <dl className="chat-command-metrics">
        <div className="is-wide"><dt>恢复目标</dt><dd><code>{result.user_message_id}</code></dd></div>
        <div><dt>可恢复</dt><dd>{result.can_rewind ? '是' : '否'}</dd></div>
        <div><dt>新增行</dt><dd>+{formatNumber(result.insertions)}</dd></div>
        <div><dt>删除行</dt><dd>−{formatNumber(result.deletions)}</dd></div>
        <div><dt>Skipped links</dt><dd>{formatNumber(result.skipped_links)}</dd></div>
      </dl>
      <section className="chat-command-files">
        <h4>已恢复文件</h4>
        {result.files_changed.length > 0 ? (
          <ul>{result.files_changed.map((file) => <li key={file}><code>{file}</code></li>)}</ul>
        ) : <p>没有文件变更。</p>}
      </section>
    </>
  )
}

export function ChatTranscript({ items }: { items: ChatItem[] }) {
  return (
    <ol className="chat-message-list" aria-label="Chat 消息">
      {items.map((item) => {
        if (item.kind === 'user') {
          return (
            <li className="chat-message is-user" key={item.id}>
              <article>
                <span className="chat-message-author">You</span>
                <p>{item.text}</p>
              </article>
            </li>
          )
        }

        if (item.kind === 'assistant') {
          return (
            <li className="chat-message is-assistant" key={item.id}>
              <article>
                <span className="chat-message-author">Claude</span>
                <div className="chat-markdown">
                  <ReactMarkdown remarkPlugins={[remarkGfm]} skipHtml>{item.text}</ReactMarkdown>
                </div>
              </article>
            </li>
          )
        }

        if (item.kind === 'tool') {
          return (
            <li className="chat-message is-tool" key={item.id}>
              <details className={`chat-tool${item.result?.is_error || (!item.result && item.interrupted) ? ' is-error' : ''}`}>
                <summary>
                  <span>{item.name}</span>
                  <small>{item.result ? (item.result.is_error ? 'Error' : 'Result') : item.interrupted ? 'Interrupted' : 'Running'}</small>
                </summary>
                <div className="chat-tool-section">
                  <strong>Input</strong>
                  <pre><code>{formatToolInput(item.input)}</code></pre>
                </div>
                {item.result && (
                  <div className="chat-tool-section">
                    <strong>{item.result.is_error ? 'Error result' : 'Result'}</strong>
                    <pre><code>{item.result.content}</code></pre>
                  </div>
                )}
              </details>
            </li>
          )
        }

        if (item.kind === 'command_result') {
          const failed = item.status !== 'success' || Boolean(item.error)
          return (
            <li className={`chat-message is-command${failed ? ' is-failed' : ''}`} key={item.id}>
              <article className="chat-command-card">
                <header>
                  <span className="chat-message-author">/{item.command}</span>
                  <span className="chat-command-status">{failed ? 'Failed' : 'Completed'}</span>
                </header>
                {item.error && <span className="chat-command-error-code">{item.error.code}</span>}
                <CommandResultBody item={item} />
              </article>
            </li>
          )
        }

        return (
          <li className="chat-message is-error" key={item.id}>
            <article>
              <span className="chat-message-author">{item.code}</span>
              <p>{item.message}</p>
            </article>
          </li>
        )
      })}
    </ol>
  )
}
