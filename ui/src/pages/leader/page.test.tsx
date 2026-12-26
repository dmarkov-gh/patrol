import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { testArea, testBoard } from '../../fixtures/test-board'
import { PanelContext } from '../../lib/route'
import { STEWARD } from './leader'
import { TaskLists } from '../../features/tasks'
import { AskRow, LeaderHero } from './hero'
import { LeaderPage } from './page'

import type { BanterPage, BoardHealth } from '../../api/web'
import type { Board, Said } from '../../lib/types'

const now = Math.floor(Date.now() / 1000)
const hold = vi.hoisted((): { talk: number; sent?: Said[]; health?: BoardHealth } => ({ talk: 0 }))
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
          ...(hold.health && { health: hold.health }),
        }),
      ],
    })
  return { ...real, useBoard: b, useLoadedBoard: b, useBoardKey: <T,>(select: (x: Board) => T) => select(b()) }
})

const show = () => render(<LeaderPage role={STEWARD} board={{ prefix: 'st', groups: [] }} hero={<div />} />)

describe('LeaderPage panel', () => {
  it('an ask row takes the panel to its item', () => {
    render(<AskRow role={STEWARD} refText="#5" text="Answer it" to={['issues', 'issue', '5']} />)
    fireEvent.click(screen.getByRole('button'))
    expect(location.hash).toBe('#/issues/issue/5')
    location.hash = ''
  })

  it('has no Board row; the hero holds its link', () => {
    show()
    expect(screen.queryByRole('link', { name: /Board/ })).toBeNull()
  })

  it('keeps the inline Banter with its composer', () => {
    show()
    expect(screen.getByLabelText('Write to STEWARD')).toBeTruthy()
    expect(screen.queryByRole('link', { name: /Banter/ })).toBeNull()
  })

  it('labels each message and scrolls to the one #message-ID names and flashes it', async () => {
    location.hash = '#/issues#message-2'
    const scroll = vi.spyOn(Element.prototype, 'scrollIntoView')
    show()
    await waitFor(() => expect(scroll).toHaveBeenCalled())
    const target = document.getElementById('message-2')
    expect(scroll.mock.contexts[0]).toBe(target)
    expect(target?.hasAttribute('data-flash')).toBe(true)
    expect(target?.textContent).toContain('Q2')
    scroll.mockRestore()
  })
})

describe('LeaderPage health', () => {
  const finding = { rule: 'retried-twice', subject: '#97 checks', since: now - 3600 }
  const text = '#97: the checks step was retried 2 times since 01-02 15:04'

  it('links each item of a finding and says data is too little in place of the figures', () => {
    hold.health = { figures: [{ name: 'rounds', label: 'rounds per item' }], findings: [{ ...finding, text }] }
    show()
    expect(screen.getByRole('link', { name: '#97' }).getAttribute('href')).toBe('#/patrol/record/item/97')
    expect(screen.getByText(/Too little data/)).toBeTruthy()
    expect(screen.queryByText('rounds per item')).toBeNull()
    hold.health = undefined
  })

  it('is neither in the hero nor around the desk in Bridge', () => {
    hold.health = {
      figures: [{ name: 'rounds', label: 'rounds per item', value: '4.2', usual: '2.6' }],
      findings: [{ ...finding, text }],
    }
    render(
      <PanelContext.Provider value={false}>
        <LeaderPage
          role={STEWARD}
          board={{ prefix: 'st', groups: [] }}
          hero={
            <LeaderHero role={STEWARD} act={{ kind: 'alone' }} word={{ state: 'idle', tone: 'idle' }} mood="idle" />
          }
          desk={<div />}
        />
      </PanelContext.Provider>,
    )
    expect(screen.queryByText('rounds per item')).toBeNull()
    expect(screen.queryByRole('link', { name: '#97' })).toBeNull()
    hold.health = undefined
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

describe('LeaderPage in Bridge', () => {
  it('draws the hero, the Board block left and Banter right, each once', () => {
    const groups = [{ id: 'work' as const, title: 'In work', n: 1, body: <span>lanes</span> }]
    const { container } = render(
      <PanelContext.Provider value={false}>
        <LeaderPage role={STEWARD} board={{ prefix: 'st-board', groups }} hero={<div data-hero />}>
          <section id="rules">rules</section>
        </LeaderPage>
      </PanelContext.Provider>,
    )
    expect(container.querySelectorAll('[data-hero]')).toHaveLength(1)
    expect(screen.getAllByRole('heading', { name: /^Board/ })).toHaveLength(1)
    expect(screen.getByLabelText('Open Board').getAttribute('href')).toBe('#/issues/board')
    expect(screen.getAllByText('lanes')).toHaveLength(1)
    expect(container.querySelectorAll('#rules')).toHaveLength(1)
    expect(screen.getAllByLabelText('Write to STEWARD')).toHaveLength(1)
    const board = container.querySelector('#st-board')
    const talk = container.querySelector('#issues-talk')
    expect(board?.parentElement?.contains(talk)).toBe(false)
    expect(container.querySelector('section.card')).toBeNull()
  })

  it.each([
    ['Lookout', true, 1],
    ['Bridge', false, 0],
  ])('draws the hero’s waiting rows in %s: %s', (_, panel, rows) => {
    const hero = (
      <LeaderHero
        role={STEWARD}
        act={{ kind: 'alone' }}
        word={{ state: 'idle', tone: 'idle' }}
        mood="idle"
        asks={<AskRow role={STEWARD} refText="#5" text="Answer it" to={['issues', 'issue', '5']} />}
      />
    )
    render(
      <PanelContext.Provider value={panel}>
        <LeaderPage role={STEWARD} board={{ prefix: 'st', groups: [] }} hero={hero} />
      </PanelContext.Provider>,
    )
    expect(document.querySelectorAll('[data-ask]')).toHaveLength(rows)
  })
})
