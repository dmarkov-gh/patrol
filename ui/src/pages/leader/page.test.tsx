import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { PairContext } from '../../app/wide-link'
import { testArea, testBoard } from '../../fixtures/test-board'
import { STEWARD } from './leader'
import { TaskLists } from '../../features/tasks'
import { AskRow } from './hero'
import { LeaderPage } from './page'

import type { BanterPage } from '../../api/web'
import type { Board, Said } from '../../lib/types'

const now = Math.floor(Date.now() / 1000)
const hold = vi.hoisted((): { talk: number; sent?: Said[] } => ({ talk: 0 }))
const bantMock = vi.hoisted(() =>
  vi.fn((_agent: string, _before: string, _signal?: AbortSignal) => new Promise<BanterPage>(() => {})),
)

vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true) }
})
vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  getAreaBanter: bantMock,
}))

vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const b = () =>
    testBoard({
      areas: [
        testArea('steward', {
          messages: [
            { id: 1, area: 'steward', at: now - 20, author: 'user', body: 'first' },
            { id: 2, area: 'steward', at: now - 10, author: 'user', body: 'second' },
          ],
          ...(hold.talk && { talk: hold.talk }),
          ...(hold.sent && { sent: hold.sent }),
        }),
      ],
    })
  return { ...real, useBoard: b, useLoadedBoard: b, useBoardKey: <T,>(select: (x: Board) => T) => select(b()) }
})

const show = (paired: boolean, wideRoute = '') =>
  render(
    <PairContext.Provider value={{ paired, wideRoute }}>
      <LeaderPage role={STEWARD} board={{ prefix: 'st', groups: [] }} hero={<div />} />
    </PairContext.Provider>,
  )

describe('LeaderPage panel', () => {
  it('paired, shows Banter as a nav row with its count and no composer', () => {
    show(true)
    const row = screen.getByRole('link', { name: /Banter/ })
    expect(row.getAttribute('href')).toBe('#/issues/banter')
    expect(row.textContent).toContain('2')
    expect(row.getAttribute('aria-current')).toBeNull()
    expect(screen.queryByLabelText('Write to STEWARD')).toBeNull()
  })

  it('paired, counts the whole banter the card reports, not the turns it holds', () => {
    hold.talk = 47
    show(true)
    hold.talk = 0
    expect(screen.getByRole('link', { name: /Banter/ }).textContent).toContain('47')
  })

  it('paired, highlights the row while the wide tab shows the banter page', () => {
    show(true, 'issues/banter')
    expect(screen.getByRole('link', { name: /Banter/ }).getAttribute('aria-current')).toBe('page')
  })

  it('paired, an ask row takes the panel to its item', () => {
    render(
      <PairContext.Provider value={{ paired: true, wideRoute: 'issues/issue/5' }}>
        <AskRow role={STEWARD} refText="#5" text="Answer it" to={['issues', 'issue', '5']} />
      </PairContext.Provider>,
    )
    fireEvent.click(screen.getByRole('button'))
    expect(location.hash).toBe('#/issues/issue/5')
    location.hash = ''
  })

  it('has no Board row; the hero holds its link', () => {
    show(false)
    expect(screen.queryByRole('link', { name: /Board/ })).toBeNull()
  })

  it('unpaired, keeps the inline Banter with its composer', () => {
    show(false)
    expect(screen.getByLabelText('Write to STEWARD')).toBeTruthy()
    expect(screen.queryByRole('link', { name: /Banter/ })).toBeNull()
  })

  it('unpaired, labels each message and scrolls to the one #message-ID names and flashes it', async () => {
    location.hash = '#/issues#message-2'
    const scroll = vi.spyOn(Element.prototype, 'scrollIntoView')
    show(false)
    await waitFor(() => expect(scroll).toHaveBeenCalled())
    const target = document.getElementById('message-2')
    expect(scroll.mock.contexts[0]).toBe(target)
    expect(target?.hasAttribute('data-flash')).toBe(true)
    expect(target?.textContent).toContain('Q2')
    scroll.mockRestore()
  })
})

describe('LeaderPage with the task lists', () => {
  it('reads older pages for an anchor outside the window and flashes it', async () => {
    hold.talk = 25
    hold.sent = Array.from({ length: 20 }, (_, i) => ({
      id: i + 6,
      at: now - 100 + i,
      kind: 'message',
      text: 'sent ' + (i + 6),
      state: 'read',
    }))
    const older: BanterPage = {
      entries: [
        {
          key: 'said:3',
          ts: now - 500,
          kind: 'said',
          id: 3,
          said: { id: 3, at: now - 500, kind: 'message', text: 'old words', state: 'read' },
        },
      ],
      total: 25,
      window: 20,
    }
    bantMock.mockImplementation((_agent, before) =>
      before ? new Promise(done => setTimeout(() => done(older), 100)) : new Promise(() => {}),
    )
    const scroll = vi.spyOn(Element.prototype, 'scrollIntoView')
    location.hash = '#/issues#said-3'
    render(
      <LeaderPage role={STEWARD} board={{ prefix: 'st', groups: [] }} hero={<div />}>
        <TaskLists q="" setQ={() => {}} />
      </LeaderPage>,
    )
    await waitFor(() => expect(scroll).toHaveBeenCalled())
    expect(scroll.mock.contexts[0]).toBe(document.getElementById('said-3'))
    scroll.mockRestore()
    expect(bantMock).toHaveBeenCalledWith('steward', expect.stringContaining(':said:'), expect.any(AbortSignal))
    await waitFor(() => expect(location.hash).toBe('#/issues'))
    hold.talk = 0
    hold.sent = undefined
    bantMock.mockImplementation(() => new Promise(() => {}))
  })
})

describe('LeaderPage wide', () => {
  it('shows one full-width Board section that opens the Board page', () => {
    history.replaceState(null, '', '/?wide')
    const groups = [{ id: 'work' as const, title: 'In work', n: 1, body: <span>lanes</span> }]
    render(<LeaderPage role={STEWARD} board={{ prefix: 'st-board', groups }} hero={<div />} />)
    expect(screen.getAllByRole('heading', { name: 'Board' })).toHaveLength(1)
    expect(screen.getByLabelText('Open Board').getAttribute('href')).toBe('#/issues/board')
    expect(screen.getByText('lanes')).toBeTruthy()
    history.replaceState(null, '', '/')
  })
})
