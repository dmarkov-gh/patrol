import type { ReactNode } from 'react'

import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { BoardFixture, recordHref } from '../../sdk'
import { testBoard } from '../../sdk/testing'
import { DbBlocks } from './db'

import type { QueriesView } from '../../sdk'

const runMock = vi.hoisted(() => vi.fn(async () => true))
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), run: runMock }))

const query = { at: 1_700_000_000, target: 'orders', who: 'planner', session: 'DEMO-101', task: 'DEMO-101' }
const now = Math.floor(Date.now() / 1000)
const view: QueriesView = {
  targets: [{ name: 'orders', way: 'pod', running: 1 }],
  open: [
    { id: 7, target: 'orders', who: 'chat', session: 'chat-1', until: now + 4 * 60 + 30 },
    { id: 6, target: 'pictures', who: 'user', until: now - 1 },
    { id: 5, target: 'letters', who: 'user', until: now + 45 },
  ],
  running: [{ ...query, id: 22, status: 'running', wait: 0, run: 0, rows: 0 }],
  last: [{ ...query, id: 21, call: 76, status: 'ok', wait: 12, run: 1400, rows: 50 }],
}

const Block = ({ right, children }: { title: string; right?: ReactNode; children: ReactNode }) => (
  <section>
    {right}
    {children}
  </section>
)

const draw = () =>
  render(
    <BoardFixture value={testBoard()}>
      <DbBlocks view={view} Block={Block} />
    </BoardFixture>,
  )

afterEach(() => {
  cleanup()
  runMock.mockClear()
})

describe('DbBlocks', () => {
  it('stops a running query on the second press', async () => {
    draw()
    const stop = screen.getByRole('button', { name: /stop/i })
    fireEvent.click(stop, { detail: 1 })
    expect(runMock).not.toHaveBeenCalled()
    fireEvent.click(stop, { detail: 1 })
    await waitFor(() => expect(runMock).toHaveBeenCalled())
    expect(runMock.mock.calls[0]).toEqual(expect.arrayContaining(['db-cancel', { id: 22 }]))
  })

  it('closes open access on one press and drops an expired one', async () => {
    draw()
    const [close, last, ...rest] = screen.getAllByRole('button', { name: /close/i })
    expect(rest).toEqual([])
    expect(last.closest('[data-act-row]')?.textContent).toContain('closes in <1m')
    const row = close.closest('[data-act-row]')
    expect(row?.textContent).toContain('closes in 4m')
    expect(row?.querySelector('a')?.getAttribute('href')).toBe(recordHref('session', 'chat-1'))
    fireEvent.click(close, { detail: 1 })
    await waitFor(() => expect(runMock).toHaveBeenCalled())
    expect(runMock.mock.calls[0]).toEqual(expect.arrayContaining(['db-close', { id: 7 }]))
  })

  it('links a query to its record, session, task and call', () => {
    const { container } = draw()
    const links = [...container.querySelectorAll('a')].map(a => a.getAttribute('href'))
    expect(links).toEqual(
      expect.arrayContaining([
        recordHref('db_query', 22),
        recordHref('db_query', 21),
        recordHref('session', 'DEMO-101'),
        recordHref('call', 76),
      ]),
    )
    expect(screen.getAllByRole('link', { name: 'DEMO-101' }).length).toBe(4)
  })
})
