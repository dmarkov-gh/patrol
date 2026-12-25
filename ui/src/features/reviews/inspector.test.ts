import { fireEvent, render, screen, within } from '@testing-library/react'
import { createElement, Fragment, type ReactNode } from 'react'
import { describe, expect, it, vi } from 'vitest'

import {
  BoardFixture,
  ColAuthor,
  ColCommented,
  ColNew,
  ColPick,
  ColReviewing,
  COLUMNS,
  ColVerdict,
  mrRef,
} from '../../sdk'
import { testBoard } from '../../sdk/testing'
import { actLine, Inspector, reviewGroups, reviewLane, reviewLanes, runningReviews } from './inspector'

import type { Board, ItemView } from '../../sdk'
import type { Extra } from '../../sdk/testing'

const card = (id: number, column: string, extra?: Extra): ItemView => ({
  id,
  created: 0,
  updated: 0,
  kind: 'review',
  category: 'bug',
  origin: 'mr',
  repo: 'group/svc',
  mr: `https://git.example/group/svc/-/merge_requests/${id}`,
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

const inspector = () => createElement(Inspector, { q: '', setQ: vi.fn() })
const lanes = (cards: ItemView[]) => reviewLanes(board(cards))
const newTip = (cards: ItemView[]) => lanes(cards)[0].tips?.('new', 0)

describe('reviewLanes', () => {
  it('gives a lane to every card outside Verdict', () => {
    const cards = [ColNew, ColReviewing, ColPick, ColCommented, ColAuthor, ColVerdict].map((c, i) => card(i + 1, c))
    expect(lanes(cards).map(l => l.key)).toEqual(['review-3', 'review-2', 'review-1', 'review-4', 'review-5'])
  })

  it('orders Your pick, Reviewing, New, Commented, Author’s move, by id inside a column', () => {
    const cards = [
      card(1, ColAuthor),
      card(2, ColCommented),
      card(3, ColNew),
      card(4, ColNew),
      card(5, ColReviewing),
      card(6, ColPick),
      card(7, ColPick),
    ]
    expect(lanes(cards).map(l => l.key)).toEqual([6, 7, 5, 3, 4, 2, 1].map(id => 'review-' + id))
  })

  it('sets the stage index and tone by column', () => {
    const by = Object.fromEntries(
      lanes([ColNew, ColReviewing, ColPick, ColCommented, ColAuthor].map((c, i) => card(i + 1, c))).map(l => [
        l.key,
        l,
      ]),
    )
    const at = (col: string) => COLUMNS.findIndex(([id]) => id === col)
    expect(by['review-1']).toMatchObject({ at: at(ColNew), tone: 'idle' })
    expect(by['review-2']).toMatchObject({ at: at(ColReviewing), tone: 'work' })
    expect(by['review-3']).toMatchObject({ at: at(ColPick), tone: 'you', asks: true })
    expect(by['review-4']).toMatchObject({ at: at(ColCommented), tone: 'idle' })
    expect(by['review-5']).toMatchObject({ at: at(ColAuthor), tone: 'idle' })
    expect(by['review-1'].asks).toBe(false)
  })

  it('marks the verdict stage done for a done review only', () => {
    const at = COLUMNS.findIndex(([id]) => id === ColVerdict)
    const status = (c: ItemView) => reviewLane(board([c]), c).status
    const done = status({ ...card(1, ColVerdict), state: 'done' })
    expect(COLUMNS.map((_, n) => done?.('', n))).toEqual(COLUMNS.map((_, n) => (n <= at ? 'done' : 'todo')))
    expect(status({ ...card(2, ColVerdict), state: 'wontfix' })).toBeUndefined()
    expect(status(card(3, ColReviewing))).toBeUndefined()
  })

  it('marks a draft new review and tips it', () => {
    const [l] = lanes([card(1, ColNew, { draft: true })])
    expect(l.mark).toBeTruthy()
    expect(newTip([card(1, ColNew, { draft: true })])).toBe('new · draft')
  })

  it('marks a new review with a running pipeline and tips it', () => {
    const cards = [card(1, ColNew, { pipeline: 'running' })]
    expect(lanes(cards)[0].mark).toBeTruthy()
    expect(newTip(cards)).toBe('new · pipeline running')
  })

  it('marks a new review with a failed pipeline and tips it', () => {
    const cards = [card(1, ColNew, { pipeline: 'failed' })]
    expect(lanes(cards)[0].mark).toBeTruthy()
    expect(newTip(cards)).toBe('new · pipeline failed')
  })

  it('leaves a new review with neither as not taken', () => {
    for (const extra of [undefined, { pipeline: 'success' }]) {
      const cards = [card(1, ColNew, extra)]
      expect(lanes(cards)[0].mark).toBeUndefined()
      expect(newTip(cards)).toBe('new · not taken')
    }
  })

  it('tips only the new cell and marks only new reviews', () => {
    const [l] = lanes([card(1, ColNew, { draft: true })])
    expect(l.tips?.('reviewing', 1)).toBeUndefined()
    const [r] = lanes([card(2, ColReviewing, { draft: true })])
    expect(r.mark).toBeUndefined()
    expect(r.tips?.('new', 0)).toBeUndefined()
  })
})

describe('what the inspector runs', () => {
  const step = { id: 1, attempt: 1, step: 'review', round: 1, role: 'reviewer', started: 1 }

  it('counts a card with an open agent step, and names the rest of Reviewing as waiting', () => {
    const running = { ...card(1, ColReviewing), trail: [step] }
    const waiting = { ...card(2, ColReviewing), trail: [{ ...step, ended: 2 }] }
    const answered = { ...card(3, ColAuthor), trail: [{ ...step, step: 'answer' }] }
    expect(runningReviews([running, waiting, answered])).toEqual([running, answered])
    expect(actLine([running, waiting, answered])).toBe('reviewing !1 svc · answering !3 svc · waits !2')
  })
})

describe('reviewGroups', () => {
  const cards = [ColVerdict, ColReviewing, ColPick, ColNew, ColPick, ColCommented, ColAuthor, ColNew].map((c, i) =>
    card(i + 1, c),
  )

  it('splits Your move (picks), In work (reviewing, commented, author), Queued (new) and Closed (verdict)', () => {
    const groups = reviewGroups(board(cards))
    expect(groups.map(g => [g.id, g.title, g.n])).toEqual([
      ['yours', 'Your move', 2],
      ['work', 'In work', 3],
      ['queued', 'Queued', 2],
      ['closed', 'Closed', 1],
    ])
    expect(groups.slice(0, 3).flatMap(g => g.refs ?? [])).not.toContain(mrRef(cards[0]))
  })

  it('names the refs of each group and the folds of Queued and Closed', () => {
    const [yours, work, queued, closed] = reviewGroups(board(cards))
    expect(yours.refs).toEqual([mrRef(cards[2]), mrRef(cards[4])])
    expect(work.refs).toEqual([mrRef(cards[1]), mrRef(cards[5]), mrRef(cards[6])])
    expect(queued.refs).toEqual([mrRef(cards[3]), mrRef(cards[7])])
    expect(queued.fold).toBe('inspector:board:queued')
    expect(closed.refs).toEqual([mrRef(cards[0])])
    expect(closed.fold).toBe('inspector:board:closed')
    expect(closed.tone).toBe('done')
  })

  it('keeps the four groups with nothing to show, Queued empty without a new review', () => {
    expect(reviewGroups(board([card(1, ColVerdict)])).map(g => g.n)).toEqual([0, 0, 0, 1])
    expect(reviewGroups(board([card(1, ColReviewing)])).map(g => g.n)).toEqual([0, 1, 0, 0])
  })

  describe('Closed', () => {
    const closed = (id: number, at: number, extra?: Extra): ItemView => ({ ...card(id, ColVerdict, extra), closed: at })
    const group = (list: ItemView[], fresh?: number[]) => reviewGroups(board(list), fresh, 1000)[3]

    it('holds the verdict reviews newest first, a hand’s and a rule’s together, and no open one', () => {
      const g = group([
        closed(1, 100),
        closed(2, 300, { auto: true }),
        { ...card(3, ColVerdict), created: 200 },
        card(4, ColReviewing),
      ])
      expect(g.refs).toEqual(['!2', '!3', '!1'])
      expect(g.n).toBe(3)
    })

    it('breaks a tie by id, newest first', () => {
      expect(group([closed(1, 100), closed(2, 100)]).refs).toEqual(['!2', '!1'])
    })

    it('reads the count as N · K new only with an unseen or fresh review', () => {
      expect(group([closed(1, 100), closed(2, 200)]).count).toBeUndefined()
      const unseen = group([closed(1, 100), closed(2, 200, { unseen: true })]).count
      expect(render(createElement(Fragment, null, unseen)).container.textContent).toBe('2 · 1 new')
      const fresh = group([closed(1, 100), closed(2, 200)], [1]).count
      expect(render(createElement(Fragment, null, fresh)).container.textContent).toBe('2 · 1 new')
    })

    it('says the 24 hours in the ticker', () => {
      expect(group([closed(1, 900, { auto: true })]).ticker?.[0]).toBe(
        'Closed 1 review in the last 24 hours, 1 by a rule',
      )
    })
  })
})

describe('the inspector scene', () => {
  it('lays the leader set on the grid, a spot each for the run and the new MRs', () => {
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null)
    const b = board([card(1, ColNew), card(2, ColNew)])
    b.leaders = (b.leaders ?? []).map(l => ({ ...l, queued: 2, running: true, name: 'Inspnick', intake: true }))
    const { container } = render(createElement(BoardFixture, { value: b }, inspector()))
    const cells = [...container.querySelectorAll('[style*="grid-column"]')].map(c => c.textContent ?? '')
    expect(cells).toHaveLength(2)
    expect(cells[0]).toContain('2 queued')
    expect(cells[1]).toContain('Inbox')
    expect(cells[1]).toContain('!1')
  })
})

describe('the inspector hero row', () => {
  it('has no Refresh reviews button, the item is in ⋯', async () => {
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null)
    render(createElement(BoardFixture, { value: board([card(1, ColNew)]) }, inspector()))
    expect(screen.queryByRole('button', { name: /Refresh reviews/ })).toBeNull()
    fireEvent.pointerDown(screen.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    expect(within(await screen.findByRole('menu')).getByText('Refresh reviews')).toBeTruthy()
  })
})

describe('a review row', () => {
  const extra = { author: 'anna' }
  const by = (column: string, over?: Extra) => lanes([card(1, column, { ...extra, ...over })])[0]
  const text = (n: ReactNode) => render(createElement(Fragment, null, n)).container.textContent

  it('ends line 1 with the author and the repo in every column', () => {
    for (const column of [ColPick, ColReviewing, ColNew, ColCommented, ColAuthor])
      expect(text(by(column).end)).toBe('anna · svc')
  })

  it('says the finding counts at the pick', () => {
    const picked = { ...card(1, ColPick, extra), findings: { blocker: 1, should: 2 } }
    expect(reviewLanes(board([picked]))[0].meta).toBe('1 blocker · 2 should')
  })

  it('says needs work on Commented and the wait on Author’s move, and no state word while reviewing', () => {
    expect(by(ColCommented).meta).toBe('needs work')
    expect(by(ColAuthor).meta).toBe('waits for anna')
    expect(by(ColReviewing).meta).toBe('')
  })

  it('adds the draft, the pipeline and auto after the state word', () => {
    expect(by(ColCommented, { draft: true, pipeline: 'failed', auto: true }).meta).toBe(
      'needs work · draft · pipeline failed · auto',
    )
    expect(by(ColReviewing, { pipeline: 'running' }).meta).toBe('pipeline running')
  })
})

describe('the review badge', () => {
  const lane = (column: string, extra?: Extra) => lanes([card(1, column, extra)])[0]
  const badge = (column: string, extra?: Extra) => {
    const l = lane(column, extra)
    return l.badge?.('stage', l.at)
  }

  it('shows the draft icon, the pipeline dot and the auto Tag at the current stage', () => {
    const shown = badge(ColReviewing, { draft: true, pipeline: 'running', auto: true })
    const { container } = render(createElement(Fragment, null, shown))
    expect(container.querySelector('[title="draft"]')).toBeTruthy()
    expect(container.querySelector('[title="pipeline running"]')).toBeTruthy()
    expect(container.textContent).toBe('auto')
  })

  it('tags a commented review as auto, not an unmarked or unseen one', () => {
    expect(badge(ColCommented, { commented: true })).toBeTruthy()
    expect(badge(ColReviewing, { unseen: true })).toBeUndefined()
    expect(badge(ColReviewing)).toBeUndefined()
  })

  it('draws nothing at another stage', () => {
    const l = lane(ColReviewing, { draft: true })
    expect(l.badge?.('stage', l.at + 1)).toBeUndefined()
  })

  it('leaves the draft and pipeline of a new review to its stage mark but keeps the auto Tag', () => {
    expect(badge(ColNew, { draft: true })).toBeUndefined()
    expect(badge(ColNew, { draft: true, auto: true })).toBeTruthy()
  })

  it('tips the current stage with what the badge shows', () => {
    const l = lane(ColReviewing, { draft: true, pipeline: 'failed', auto: true })
    expect(l.tips?.('reviewing', l.at)).toBe('reviewing · draft · pipeline failed · auto')
  })
})
