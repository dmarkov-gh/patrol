import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'

import { testBoard } from '../../fixtures/test-board'
import { LocalPage, type LocalUi, type PageRow } from './local-page'

import type { FeatureRow } from '../../api/web'
import type { Board } from '../../lib/types'

afterEach(cleanup)

const f: FeatureRow = { name: 'sample', live: true, ready: true }
const boardWith = (rows?: PageRow[]): Board => Object.assign(testBoard(), rows ? { local_sample: rows } : {})

describe('LocalPage', () => {
  it('draws rows', () => {
    const rows: PageRow[] = [
      { tone: 'work', text: 'syncing', detail: '3 files', link: 'https://example.test/x' },
      { tone: 'fail', text: 'broken' },
    ]
    const { container } = render(<LocalPage f={f} b={boardWith(rows)} />)
    expect(screen.getByRole('heading', { name: /Status/ })).toBeTruthy()
    expect(screen.getByText('3 files')).toBeTruthy()
    expect(screen.getByText('syncing').closest('a')?.getAttribute('href')).toBe('https://example.test/x')
    expect(screen.getByText('broken').closest('a')).toBeNull()
    expect(container.querySelectorAll('.dot.t-work, .dot.t-fail')).toHaveLength(2)
  })

  it('draws nothing without rows and ui', () => {
    expect(render(<LocalPage f={f} b={boardWith()} />).container.innerHTML).toBe('')
    cleanup()
    expect(render(<LocalPage f={f} b={boardWith([])} />).container.innerHTML).toBe('')
  })

  it('shows page_why above the rows when the own page was left out', () => {
    const why = 'local/features/sample/ui/index.tsx (3:1): Unexpected token'
    const rows: PageRow[] = [{ tone: 'work', text: 'syncing' }]
    render(<LocalPage f={{ ...f, page_why: why }} b={boardWith(rows)} />)
    expect(screen.getByText(why)).toBeTruthy()
    expect(screen.getByText('syncing')).toBeTruthy()
    cleanup()
    render(<LocalPage f={{ ...f, page_why: why }} b={boardWith([])} />)
    expect(screen.getByText(why)).toBeTruthy()
    expect(screen.getByRole('heading', { name: /Status/ })).toBeTruthy()
  })

  it('own ui wins', () => {
    const rows: PageRow[] = [{ tone: 'work', text: 'syncing' }]
    const Own: LocalUi['default'] = ({ f, rows }) => (
      <div>
        own {f.name} {rows.length}
      </div>
    )
    render(<LocalPage f={f} b={boardWith(rows)} uis={{ sample: { default: Own } }} />)
    expect(screen.getByText('own sample 1')).toBeTruthy()
    expect(screen.queryByText('Status')).toBeNull()
    expect(screen.queryByText('syncing')).toBeNull()
  })
})
