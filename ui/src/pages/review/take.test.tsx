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

function page(features: FeatureRow[], accounts: AccountUsage[] = []) {
  const b = testBoard({
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    leaders: [
      { role: 'inspector', name: 'Inspnick', intake: true, slots: 2, used: 0, busy: 0, cards: [waiting()] },
    ] as never,
    features,
    accounts,
  })
  return render(
    <BoardFixture value={b}>
      <ReviewPage id="7" />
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
