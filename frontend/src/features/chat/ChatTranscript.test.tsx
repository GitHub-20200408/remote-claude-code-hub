import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import type { AssistantChatItem, CommandResultChatItem, ToolChatItem } from './chatReducer'
import { ChatTranscript } from './ChatTranscript'

const assistant: AssistantChatItem = {
  kind: 'assistant',
  id: 'assistant-1',
  messageId: 'message-1',
  blockIndex: 0,
  timestamp: '2026-12-07T10:00:00Z',
  text: '**Safe Markdown**\n\n<img src=x onerror=alert(1)>\n\n- [x] GFM task',
}

describe('chat transcript', () => {
  it('renders Markdown and GFM without rendering raw HTML', () => {
    const markup = renderToStaticMarkup(<ChatTranscript items={[assistant]} />)

    expect(markup).toContain('<strong>Safe Markdown</strong>')
    expect(markup).toContain('type="checkbox"')
    expect(markup).not.toContain('<img')
    expect(markup).not.toContain('onerror')
  })

  it('renders collapsed tool details with paired input and result', () => {
    const tool: ToolChatItem = {
      kind: 'tool',
      id: 'tool-1',
      messageId: 'message-1',
      blockIndex: 1,
      toolUseId: 'tool-use-1',
      name: 'Read',
      input: { file_path: '/workspace/demo.ts' },
      result: { tool_use_id: 'tool-use-1', content: '<script>alert(1)</script>', is_error: false },
      timestamp: '2026-12-07T10:00:01Z',
    }
    const markup = renderToStaticMarkup(<ChatTranscript items={[tool]} />)

    expect(markup).toContain('<details')
    expect(markup).toContain('<summary>')
    expect(markup).not.toContain('<details open')
    expect(markup).toContain('/workspace/demo.ts')
    expect(markup).toContain('&lt;script&gt;')
    expect(markup).not.toContain('<script>')
  })

  it('labels unresolved tools as interrupted instead of running after a fatal error', () => {
    const tool: ToolChatItem = {
      kind: 'tool',
      id: 'tool-1',
      messageId: 'message-1',
      blockIndex: 1,
      toolUseId: 'tool-use-1',
      name: 'Edit',
      input: { file_path: '/workspace/demo.ts' },
      interrupted: true,
      timestamp: '2026-12-07T10:00:01Z',
    }
    const markup = renderToStaticMarkup(<ChatTranscript items={[tool]} />)

    expect(markup).toContain('Interrupted')
    expect(markup).not.toContain('Running')
  })

  it('renders typed model, session usage and rewind results without inventing limits', () => {
    const commandItems: CommandResultChatItem[] = [
      {
        kind: 'command_result', id: 'command-model', clientCommandId: 'client-model',
        command: 'model', status: 'success', result: { model: 'claude-opus-4-6' },
        timestamp: '2026-12-08T10:00:00Z',
      },
      {
        kind: 'command_result', id: 'command-usage', clientCommandId: 'client-usage',
        command: 'usage', status: 'success',
        result: {
          total_cost_usd: 1.2345, total_api_duration_ms: 12_000, total_duration_ms: 65_000,
          total_lines_added: 120, total_lines_removed: 8, rate_limits_available: false,
          model_usage: {
            'claude-opus-4-6': {
              input_tokens: 1_200, output_tokens: 300, cache_creation_input_tokens: 40,
              cache_read_input_tokens: 800, cost_usd: 0.125,
            },
          },
        },
        timestamp: '2026-12-08T10:00:01Z',
      },
      {
        kind: 'command_result', id: 'command-rewind', clientCommandId: 'client-rewind',
        command: 'rewind', status: 'success',
        result: {
          user_message_id: '7c4f82a6-ef8b-4a25-a77f-2f1d3931d790', can_rewind: true,
          files_changed: ['src/demo.ts'], insertions: 3, deletions: 2,
          skipped_links: 2,
        },
        timestamp: '2026-12-08T10:00:02Z',
      },
    ]
    const markup = renderToStaticMarkup(<ChatTranscript items={commandItems} />)

    expect(markup).toContain('claude-opus-4-6')
    expect(markup).toContain('$1.2345 USD')
    expect(markup).toContain('1m 5s')
    expect(markup).toContain('1,200')
    expect(markup).toContain('$0.1250 USD')
    expect(markup).toContain('当前账号没有可用的订阅额度数据')
    expect(markup).toContain('src/demo.ts')
    expect(markup).toContain('Skipped links')
    expect(markup).toContain('<dd>2</dd>')
  })

  it('also normalizes the Runtime compatibility wrapper around session usage', () => {
    const item: CommandResultChatItem = {
      kind: 'command_result', id: 'command-usage-nested', clientCommandId: 'client-usage-nested',
      command: 'usage', status: 'success',
      result: {
        session: {
          total_cost_usd: 2.5, total_api_duration_ms: 2_000, total_duration_ms: 3_000,
          total_lines_added: 4, total_lines_removed: 1, model_usage: {},
        },
        subscription_type: 'pro', rate_limits_available: true, rate_limits: { remaining: 42 },
      },
      timestamp: '2026-12-08T10:00:03Z',
    }
    const markup = renderToStaticMarkup(<ChatTranscript items={[item]} />)

    expect(markup).toContain('$2.5000 USD')
    expect(markup).toContain('pro')
    expect(markup).toContain('remaining')
    expect(markup).toContain('42')
  })

  it('renders a stable escaped command error message', () => {
    const item: CommandResultChatItem = {
      kind: 'command_result', id: 'command-error', clientCommandId: 'client-error',
      command: 'usage', status: 'error',
      error: { code: 'CHAT_COMMAND_FAILED', message: '<b>Usage unavailable</b>' },
      timestamp: '2026-12-08T10:00:03Z',
    }
    const markup = renderToStaticMarkup(<ChatTranscript items={[item]} />)

    expect(markup).toContain('CHAT_COMMAND_FAILED')
    expect(markup).toContain('&lt;b&gt;Usage unavailable&lt;/b&gt;')
    expect(markup).not.toContain('<b>Usage unavailable</b>')
  })
})
