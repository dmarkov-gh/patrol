import { describe, expect, it } from 'vitest'

import { ColPick, ColVerdict } from '../../api/tracker'
import { testBoard } from '../../fixtures/test-board'
import { navBadge } from './badge'

import type { Extra, ItemView } from '../../api/tracker'
import type { Board } from '../../lib/types'

const card = (id: number, column: string, extra?: Extra): ItemView => ({
  id,
  created: 0,
  updated: 0,
  kind: 'review',
  category: 'bug',
  origin: 'mr',
  repo: 'group/svc',
  title: `MR ${id}`,
  state: 'working',
  waiting: {},
  shape: { plan: false, review: 'sonnet', rounds: 1, design: '', land: '' },
  files: [],
  attempt: 1,
  column,
  extra,
})

const board = (cards: ItemView[]): Board =>
  testBoard({
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    leaders: [{ role: 'inspector', cards }] as unknown as Board['leaders'],
  })

describe('navBadge reviews', () => {
  it('counts only the reviews waiting for the pick, in the you tone', () => {
    const b = board([
      card(1, ColPick),
      card(2, ColVerdict, { auto: true, unseen: true }),
      card(3, ColVerdict, { commented: true, unseen: true }),
    ])
    expect(navBadge(b, 'reviews')).toEqual({ n: 1, tone: 'you' })
  })

  it('shows nothing for unseen reviews alone', () => {
    const b = board([card(2, ColVerdict, { auto: true, unseen: true }), card(3, ColVerdict, { commented: true })])
    expect(navBadge(b, 'reviews')).toBeNull()
  })
})
