import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import { App } from './App'

describe('App', () => {
  it('renders the Phase 0 module foundation', () => {
    const markup = renderToStaticMarkup(<App />)

    expect(markup).toContain('Remote Claude Code Hub')
    expect(markup).toContain('Control Plane')
    expect(markup).toContain('Runtime Agent')
    expect(markup).toContain('Initialized')
  })
})
