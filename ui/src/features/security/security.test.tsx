import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../../sdk/testing'
import { SecurityChecks } from './security'

import type { Board, Security } from '../../sdk'

let board: Board
vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const b = () => board
  return { ...real, useBoard: b, useLoadedBoard: b }
})

const result = (id: string, over: Partial<Security['results'][number]> = {}): Security['results'][number] => ({
  id,
  what: 'check ' + id,
  area: 'repos',
  ok: true,
  global: false,
  ...over,
})

const stored = (over: Partial<Security> = {}): Security => ({
  ts: Math.floor(Date.now() / 1000) - 300,
  ok: 1,
  failed: 1,
  global: 1,
  results: [result('a'), result('b', { ok: false }), result('c', { ok: false, global: true })],
  ...over,
})

afterEach(cleanup)

describe('SecurityChecks head', () => {
  it('draws failing, yours and the age as chips, the total only in the Checks section', () => {
    board = testBoard({ security: stored() })
    const { container } = render(<SecurityChecks />)
    const chips = [...container.querySelectorAll('span.bg-hover')].map(c => c.textContent)
    expect(chips).toHaveLength(3)
    expect(chips.slice(0, 2)).toEqual(['1 failing', '1 yours'])
    expect(chips[2]).toMatch(/^last /)
    expect(screen.getByRole('heading', { level: 1 }).parentElement?.textContent).not.toContain('·')
    expect(chips.join(' ')).not.toContain('3')
  })

  it('leaves out yours when none is, and the whole head before a first run', () => {
    board = testBoard({ security: stored({ global: 0 }) })
    const first = render(<SecurityChecks />)
    const chips = [...first.container.querySelectorAll('span.bg-hover')].map(c => c.textContent ?? '')
    expect(chips).toHaveLength(2)
    expect(chips[0]).toBe('1 failing')
    expect(chips[1]).toMatch(/^last /)
    first.unmount()

    board = testBoard({ security: stored({ ts: undefined, results: [] }) })
    const none = render(<SecurityChecks />)
    expect(none.container.querySelectorAll('span.bg-hover')).toHaveLength(0)
  })
})
