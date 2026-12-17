import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../../fixtures/test-board'
import { clockOf } from '../../lib/board'
import { BoardFixture } from '../../lib/store'
import { ReviewPage } from '../../features/reviews'

import type { AccountUsage, FeatureRow } from '../../api/web'
import type { ItemView } from '../../lib/cards'

const api = vi.hoisted(() => ({
  getReview: vi.fn(() => new Promise<never>(() => {})),
  run: vi.fn((_cmd: string, _arg?: string, _extra?: Record<string, string>) => Promise.resolve(true)),
}))
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), ...api }))

const RESET = 1794323400
const rejected: AccountUsage = {
  profile: 'work',
  state: 'rejected',
  threshold: 90,
  rejected_until: RESET,
  holder: 'limit-work: work five_hour rejected, resets ' + clockOf(RESET),
  windows: [{ name: 'five_hour', percent: 100, resets_at: RESET, status: 'rejected' }],
}

// A review that waits to be taken.
const waiting = () =>
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  ({
    id: 7,
    created: 1,
    updated: 1,
    kind: 'review',
    category: '',
    origin: 'patrol',
    repo: 'g/svc',
    mr: 'https://h/g/svc/-/merge_requests/7',
    title: 'MR 7',
    state: 'new',
    waiting: {},
    attempt: 1,
    shape: { level: 'review' },
    extra: { author: 'ann', draft: true },
  }) as unknown as ItemView

const LIVE: FeatureRow[] = [{ name: 'reviews', live: true, ready: true }]

function page(features: FeatureRow[], accounts: AccountUsage[] = [], over: Partial<ItemView> = {}) {
  const card = { ...waiting(), ...over }
  const b = testBoard({
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    leaders: [
      { role: 'inspector', name: 'Inspnick', intake: true, slots: 2, used: 0, busy: 0, cards: [card] },
    ] as never,
    features,
    accounts,
  })
  return render(
    <BoardFixture value={b}>
      <ReviewPage id={String(card.id)} />
    </BoardFixture>,
  )
}

beforeEach(() => {
  localStorage.clear()
  api.run.mockClear()
})
afterEach(cleanup)

describe('taking a review by hand', () => {
  it('works while only the usage threshold holds the reviews feature', async () => {
    page([{ name: 'reviews', live: true, ready: false, hand: true, holder: 'usage-work' }])
    const take = screen.getByRole('button', { name: /Review now/ })
    expect(take.getAttribute('aria-disabled')).toBeNull()
    fireEvent.click(take)
    await waitFor(() => expect(api.run).toHaveBeenCalledWith('review-take', { id: 7 }))
  })

  it('is inert with the holder and the reset time while the limit is rejected', () => {
    page([{ name: 'reviews', live: false, ready: false, holder: 'limit-work' }], [rejected])
    const take = screen.getByRole('button', { name: /Review now/ })
    expect(take.getAttribute('aria-disabled')).toBe('true')
    expect(take.getAttribute('title')).toBe('reviews not live: ' + rejected.holder)
    fireEvent.click(take)
    expect(api.run).not.toHaveBeenCalled()
  })
})

describe('Review again', () => {
  const author: Partial<ItemView> = { state: 'waiting', waiting: { reason: 'author' } }
  const again = () => screen.queryAllByRole('button', { name: 'Review again' })

  // A sent command with the same args is still pending in the next test, so the note-less case has its own id.
  it.each<[string, Partial<ItemView>, string, object]>([
    ['a done review', { state: 'done' }, ' look at the lock ', { id: 7, note: 'look at the lock' }],
    ['a review waiting for its author', { ...author, id: 8 }, '', { id: 8 }],
  ])('sends review-take of %s with the typed comment', async (_, over, note, args) => {
    page(LIVE, [], over)
    fireEvent.click(again()[0])
    expect(api.run).not.toHaveBeenCalled()
    const field = screen.getByLabelText('Comment to review again')
    fireEvent.change(field, { target: { value: note } })
    fireEvent.keyDown(field, { key: 'Enter' })
    await waitFor(() => expect(api.run).toHaveBeenCalledWith('review-take', args))
  })

  it.each<[string, Partial<ItemView>]>([
    ['in work', { state: 'working' }],
    ['waiting on its MR', { state: 'waiting', waiting: { reason: 'mr' } }],
    ['stopped', { state: 'waiting', waiting: { reason: 'user_action' } }],
  ])('is absent on a review %s', (_, over) => {
    page(LIVE, [], over)
    expect(again()).toHaveLength(0)
  })

  it('shows the unread replies in their own block, the read ones under Earlier replies', () => {
    const extra = { author: 'ann', replies: ['ann on d1: renamed it', 'ann on d2: it is guarded'], replies_read: 1 }
    const { container } = page(LIVE, [], { ...author, extra })
    const unread = container.querySelector('#review-unread')
    expect(unread?.textContent).toContain('it is guarded')
    expect(unread?.textContent).not.toContain('renamed it')
    const earlier = container.querySelector('#review-replies')
    expect(earlier?.textContent).toContain('renamed it')
    expect(earlier?.textContent).not.toContain('it is guarded')
  })

  it('has no Earlier replies while no review has read any', () => {
    const { container } = page(LIVE, [], { ...author, extra: { author: 'ann', replies: ['ann on d1: renamed it'] } })
    expect(container.querySelector('#review-unread')).not.toBeNull()
    expect(container.querySelector('#review-replies')).toBeNull()
  })

  it('drops the block once a review has read every reply', () => {
    const extra = { author: 'ann', replies: ['ann on d1: renamed it'], replies_read: 1 }
    const { container } = page(LIVE, [], { ...author, extra })
    expect(container.querySelector('#review-unread')).toBeNull()
    expect(container.querySelector('#review-replies')).not.toBeNull()
  })
})
