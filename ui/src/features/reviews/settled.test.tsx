import { cleanup, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { ColAuthor, ColVerdict } from '../../sdk'
import { testBoard } from '../../sdk/testing'
import { closedReviewLines, ReviewLine, useSeenOnOpen } from './settled'

import type { Board, ItemView } from '../../sdk'
import type { Extra } from '../../sdk/testing'

const hold = vi.hoisted((): { cards: unknown[] } => ({ cards: [] }))

vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const b = () =>
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    testBoard({ leaders: [{ role: 'inspector', cards: hold.cards }] as unknown as Board['leaders'] })
  return { ...real, useBoard: b, useLoadedBoard: b }
})

const runMock = vi.hoisted(() => vi.fn((..._: unknown[]) => Promise.resolve(true)))
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), run: runMock }))

const card = (
  id: number,
  extra?: Extra,
  column: string = ColVerdict,
  state: ItemView['state'] = 'done',
  over: Partial<ItemView> = {},
): ItemView => ({
  id,
  created: 0,
  updated: 0,
  kind: 'review',
  category: 'bug',
  origin: 'mr',
  repo: 'group/svc',
  mr: `https://git.example/group/svc/-/merge_requests/${id}`,
  title: `MR ${id}`,
  state,
  waiting: {},
  shape: { plan: false, review: 'sonnet', rounds: 1, design: '', land: '' },
  files: [],
  attempt: 1,
  column,
  extra,
  ...over,
})

const settled = (...cards: ItemView[]) => {
  hold.cards = cards
}

beforeEach(() => {
  runMock.mockClear()
  hold.cards = []
})
afterEach(cleanup)

const line = (c: ItemView, fresh?: boolean) => {
  const { container } = render(<ReviewLine c={c} fresh={fresh} />)
  return container
}

describe('ReviewLine', () => {
  it('reads !IID, the title link, repo, the state word and the age', () => {
    const row = line(card(7, { auto: true }, ColVerdict, 'done', { closed: 100 }))
    expect(row.textContent).toMatch(/^!7MR 7.*svc.*approved/)
    const link = within(row).getByText('MR 7').closest('a')
    expect(link?.getAttribute('href')).toBe('#/reviews/7')
    expect(link?.getAttribute('title')).toBe('MR 7')
  })

  it('says approved for a rule, done for a hand and closed for a wontfix', () => {
    expect(line(card(1, { auto: true })).textContent).toContain('approved')
    cleanup()
    expect(line(card(2)).textContent).toContain('done')
    cleanup()
    expect(line(card(3, undefined, ColVerdict, 'wontfix')).textContent).toContain('closed')
  })

  it('tags auto only a rule-acted review', () => {
    expect(within(line(card(1, { auto: true }))).getByText('auto')).toBeTruthy()
    cleanup()
    expect(within(line(card(2, { commented: true }, ColAuthor))).getByText('auto')).toBeTruthy()
    cleanup()
    expect(within(line(card(3))).queryByText('auto')).toBeNull()
  })

  it('tags new only a fresh or unseen review', () => {
    expect(within(line(card(1))).queryByText('new')).toBeNull()
    cleanup()
    expect(within(line(card(1), true)).getByText('new')).toBeTruthy()
    cleanup()
    expect(within(line(card(2, { unseen: true }))).getByText('new')).toBeTruthy()
  })
})

describe('closedReviewLines', () => {
  const NOW = 1_000_000
  const at = (id: number, ago: number, extra?: Extra, over: Partial<ItemView> = {}) =>
    card(id, extra, ColVerdict, 'done', { closed: NOW - ago, ...over })

  it('counts the last 24 hours and the rule share, then the last closed', () => {
    const cards = [at(3, 60, { auto: true }), at(2, 3600), at(1, 7200, { auto: true })]
    expect(closedReviewLines(cards, NOW)).toEqual([
      'Closed 3 reviews in the last 24 hours, 2 by a rule',
      'Last closed: !3 MR 3',
    ])
  })

  it('says review for one and counts none of the older ones', () => {
    const cards = [at(2, 60), at(1, 90_000, { auto: true })]
    expect(closedReviewLines(cards, NOW)[0]).toBe('Closed 1 review in the last 24 hours, 0 by a rule')
  })

  it('adds the minutes spent on the last one only with stats', () => {
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    const stats = { minutes: 12 } as ItemView['stats']
    expect(closedReviewLines([at(5, 60, undefined, { stats })], NOW)).toEqual([
      'Closed 1 review in the last 24 hours, 0 by a rule',
      'Spent 12 minutes on the last one, !5',
      'Last closed: !5 MR 5',
    ])
  })

  it('says nothing closed when only old reviews are there, and stays empty with none', () => {
    expect(closedReviewLines([at(1, 90_000)], NOW)).toEqual([
      'Nothing closed in the last 24 hours',
      'Last closed: !1 MR 1',
    ])
    expect(closedReviewLines([], NOW)).toEqual(['Nothing closed in the last 24 hours'])
  })
})

function Probe() {
  return <span data-testid="opened">{useSeenOnOpen().join(' ')}</span>
}

describe('useSeenOnOpen', () => {
  it('sends review-seen once with the ids unseen at open', () => {
    settled(card(1, { auto: true, unseen: true }), card(2, { commented: true, unseen: true }), card(3, { auto: true }))
    const { rerender } = render(<Probe />)
    rerender(<Probe />)
    expect(runMock).toHaveBeenCalledTimes(1)
    expect(runMock).toHaveBeenCalledWith('review-seen', { ids: [1, 2] })
    expect(screen.getByTestId('opened').textContent).toBe('1 2')
  })

  it('sends nothing with nothing unseen', () => {
    settled(card(1, { auto: true }))
    render(<Probe />)
    expect(runMock).not.toHaveBeenCalled()
  })

  it('does not send a review that becomes unseen after open', () => {
    settled(card(1, { auto: true, unseen: true }))
    const { rerender } = render(<Probe />)
    settled(card(2, { commented: true, unseen: true }), card(1, { auto: true }))
    rerender(<Probe />)
    expect(runMock).toHaveBeenCalledTimes(1)
    expect(runMock).toHaveBeenCalledWith('review-seen', { ids: [1] })
    expect(screen.getByTestId('opened').textContent).toBe('1')
  })
})
