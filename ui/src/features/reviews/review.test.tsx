import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import {
  Before,
  BoardFixture,
  ColCommented,
  ColNew,
  ColPick,
  ColReviewing,
  ColVerdict,
  PanelContext,
  STAGES,
  WaitUserAction,
} from '../../sdk'
import { cardBanter, kitLeaderBoard, kitReviewDetail, summed } from '../../sdk/testing'
import { ReviewPage } from './review'
import { ReviewStepCard } from './step-card'

import type { Ask, BanterEntry, Board, ItemView, ReadWindow } from '../../sdk'

const getRecord = vi.hoisted(() => vi.fn((..._: unknown[]) => new Promise(() => {})))
const getIssue = vi.hoisted(() => vi.fn((..._: unknown[]) => new Promise<ItemView>(() => {})))
const folds = vi.hoisted(() => ({ open: true, real: false }))
vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  const real = await orig<typeof import('../../lib/fold')>()
  const useFold = (id: string) => {
    const fixed = useState(folds.open)
    const kept = real.useFold(id)
    return folds.real ? kept : fixed
  }
  return { ...real, useFold }
})
vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  getRecord,
  getIssue,
  getReview: vi.fn(() => new Promise(() => {})),
  getReviewDiff: vi.fn(() => new Promise(() => {})),
  run: vi.fn(() => Promise.resolve(true)),
}))

afterEach(() => {
  cleanup()
  folds.open = true
  folds.real = false
  history.replaceState(null, '', '/')
})

const board = kitLeaderBoard('long')
const card = board.leaders?.find(l => l.role === 'inspector')?.cards.find(c => c.id === 521)
const fixed = { ...kitReviewDetail('long'), banter: cardBanter(card) }
const title = card?.title ?? ''

const page = (id: string, old = false) =>
  render(
    <Before.Provider value={old}>
      <BoardFixture.Provider value={board}>
        <ReviewPage id={id} fixed={fixed} />
      </BoardFixture.Provider>
    </Before.Provider>,
  )

const toggles = () => screen.queryAllByRole('button', { name: /^Run · / })

describe('the review page head', () => {
  it('stacks the ref with the run toggle and Open MR, the whole title, the chips, the stage track and the links', () => {
    const { container } = page('521')
    const h1 = container.querySelector('h1')
    const first = h1?.previousElementSibling
    const chips = h1?.nextElementSibling
    expect(h1?.textContent).toBe(title)
    expect(first?.textContent).toContain('!21')
    expect(first?.querySelector('.font-mono')).toBeTruthy()
    expect(first?.contains(toggles()[0])).toBe(true)
    expect(first?.contains(screen.getByTitle('Open the MR'))).toBe(true)
    expect(first?.contains(screen.getByRole('button', { name: 'More' }))).toBe(true)
    const texts = [...(chips?.querySelectorAll('[data-keep], [data-item]') ?? [])].map(s => s.textContent)
    expect(texts).toEqual(expect.arrayContaining(['bob', 'core']))
    const below = container.querySelector('[data-testid="head-stepper"]')
    expect(below?.querySelector('[data-track]')).not.toBeNull()
    expect(
      [...within(screen.getByRole('navigation', { name: 'Texts' })).getAllByRole('link')].map(a => a.textContent),
    ).toEqual(['MR description', 'Summary', 'Posted'])
  })

  it('shows rule #N with the rule behind it, and nothing for a review no rule takes', () => {
    const withRule = (rule?: number): Board => ({
      ...board,
      rules: [{ id: 2, authors: ['bob'], repos: [], level: 'comment', created: 0, matched: 1 }],
      leaders: board.leaders?.map(l => ({
        ...l,
        cards: l.cards.map(c => (c.id === 521 ? { ...c, rule } : c)),
      })),
    })
    const shown = (b: Board) => {
      const { container, unmount } = render(
        <BoardFixture.Provider value={b}>
          <ReviewPage id="521" fixed={fixed} />
        </BoardFixture.Provider>,
      )
      const tag = [...container.querySelectorAll('[title]')].find(e => e.textContent === 'rule #2')
      unmount()
      return tag?.getAttribute('title')
    }
    expect(shown(withRule(2))).toBe('author bob → comment')
    expect(shown(withRule())).toBeUndefined()
  })

  it('keeps the run toggle out of the hero', () => {
    const { container } = page('521')
    const head = container.querySelector('h1')?.parentElement
    expect(toggles()).toHaveLength(1)
    expect(head?.contains(toggles()[0])).toBe(true)
    expect(container.querySelector('[data-hero]')?.contains(toggles()[0])).toBe(false)
  })

  it('draws a hero without a title line in the panel, and one holding the head in Bridge', () => {
    const { container, unmount } = page('521')
    const hero = container.querySelector('[data-hero]')
    expect(hero).not.toBeNull()
    expect(hero?.textContent).not.toContain(title)
    expect(hero?.querySelector('[data-testid="title-buttons"]')).toBeNull()
    unmount()
    render(
      <PanelContext.Provider value={false}>
        <BoardFixture.Provider value={board}>
          <ReviewPage id="521" fixed={fixed} />
        </BoardFixture.Provider>
      </PanelContext.Provider>,
    )
    expect(document.querySelectorAll('[data-hero]')).toHaveLength(1)
    expect(document.querySelector('[data-hero] h1')).not.toBeNull()
    expect(toggles()).toHaveLength(1)
  })

  it('draws the diff outside the columns in Bridge', () => {
    render(
      <PanelContext.Provider value={false}>
        <BoardFixture.Provider value={board}>
          <ReviewPage id="521" fixed={fixed} />
        </BoardFixture.Provider>
      </PanelContext.Provider>,
    )
    const diff = document.getElementById('review-diff')
    expect(diff).not.toBeNull()
    expect(diff?.closest('[data-page-block]')).toBeNull()
    expect(document.getElementById('review-activity')?.closest('[data-page-block="list"]')).not.toBeNull()
  })

  it('has no run toggle on a done review', () => {
    page('525')
    expect(toggles()).toHaveLength(0)
  })

  it('keeps the old head and the toggle in the hero in the Compare look', () => {
    const { container } = page('521', true)
    const head = container.querySelector('h1')?.parentElement
    expect(toggles()).toHaveLength(0)
    expect(head?.contains(screen.getByRole('group', { name: 'Run' }))).toBe(false)
  })
})

describe('the review wait text and stop control', () => {
  it('shows the wait text of a draft review once, under the stage track, not in the hero', () => {
    const { container } = page('522')
    const waits = screen.getAllByText('waits until the MR leaves draft')
    expect(waits).toHaveLength(1)
    expect(container.querySelector('[data-testid="head-stepper"]')?.contains(waits[0])).toBe(true)
    expect(container.querySelector('[data-hero]')?.contains(waits[0])).toBe(false)
  })

  it('draws one stop control, the run toggle, and Stop step in the more menu', async () => {
    const step = { id: 1, item: 521, attempt: 1, step: 'review', round: 1, role: 'reviewer', started: 1, output: {} }
    const running: Board = {
      ...board,
      leaders: board.leaders?.map(l => ({
        ...l,
        cards: l.cards.map(c => (c.id === 521 ? summed({ ...c, steps: [step] }) : c)),
      })),
    }
    render(
      <BoardFixture.Provider value={running}>
        <ReviewPage id="521" fixed={fixed} />
      </BoardFixture.Provider>,
    )
    expect(screen.queryByRole('button', { name: 'Stop' })).toBeNull()
    expect(toggles()).toHaveLength(1)
    fireEvent.pointerDown(screen.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    expect(await screen.findByText('Stop step')).toBeTruthy()
  })
})

describe('an open review on the board', () => {
  it('fetches an open review', async () => {
    if (!card) throw new Error('no kit review 521')
    const step = {
      id: 1,
      item: 521,
      attempt: 1,
      step: 'refute',
      round: 1,
      role: 'reviewer',
      started: 1,
      ended: 2,
      output: {},
    }
    const full = summed({ ...card, steps: [step] })
    const summary: Board = {
      ...board,
      leaders: board.leaders?.map(l => ({
        ...l,
        cards: l.cards.map(c => (c.id === 521 ? { ...full, steps: undefined, asks: undefined, docs: undefined } : c)),
      })),
    }
    getIssue.mockResolvedValue(full)
    const { container } = render(
      <BoardFixture.Provider value={summary}>
        <ReviewPage id="521" fixed={fixed} />
      </BoardFixture.Provider>,
    )
    expect(getIssue).toHaveBeenCalledWith(521, expect.anything())
    expect(container.querySelector('#review-steps .font-medium')).toBeNull()
    await waitFor(() => expect(container.querySelector('#review-steps .font-medium')?.textContent).toBe('refute'))
  })
})

describe('the review steps', () => {
  it('links a step to its item_step record and reads it only on focus', async () => {
    folds.open = false
    const step = { id: 31, item: 520, attempt: 1, step: 'review', round: 1, role: 'reviewer', started: 1, output: {} }
    const withStep: Board = {
      ...board,
      leaders: board.leaders?.map(l => ({
        ...l,
        cards: l.cards.map(c => (c.id === 520 ? { ...c, steps: [step] } : c)),
      })),
    }
    render(
      <BoardFixture.Provider value={withStep}>
        <ReviewPage id="520" fixed={fixed} />
      </BoardFixture.Provider>,
    )
    expect(getRecord).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: /^Steps/ }))
    expect(screen.queryByRole('button', { name: 'Fields' })).toBeNull()
    const link = await screen.findByRole('link', { name: 'step 31' })
    expect(link.getAttribute('href')).toBe('#/patrol/record/item_step/31')
    expect(getRecord).not.toHaveBeenCalled()
    fireEvent.focus(link)
    await waitFor(() => expect(getRecord).toHaveBeenCalledWith('item_step', '31', expect.any(AbortSignal)))
  })
})

it.each([
  ['#review-diff', 'true'],
  ['', 'false'],
])('has Diff unfolded %s: %s', async (anchor, open) => {
  folds.real = true
  getIssue.mockImplementation(() => Promise.resolve(card ?? Promise.reject(new Error('no kit review 521'))))
  location.hash = '#/reviews/521' + anchor
  page('521')
  await waitFor(() => expect(screen.getByRole('button', { name: /^Diff/ }).getAttribute('aria-expanded')).toBe(open))
})

describe('the review page order', () => {
  it('puts the pick under the hero and Banter after Steps and Activity', () => {
    const step = { id: 1, item: 520, attempt: 1, step: 'review', round: 1, role: 'reviewer', started: 1, output: {} }
    const picking: Board = {
      ...board,
      leaders: board.leaders?.map(l => ({
        ...l,
        cards: l.cards.map(c => (c.id === 520 ? { ...c, steps: [step] } : c)),
      })),
    }
    const { container } = render(
      <BoardFixture.Provider value={picking}>
        <ReviewPage id="520" fixed={fixed} />
      </BoardFixture.Provider>,
    )
    const blocks = [
      'h1',
      '[data-hero]',
      '#review-move',
      '#review-findings',
      '#review-steps',
      '#review-activity',
      '#review-talk',
    ].map(sel => container.querySelector(sel))
    blocks.slice(1).forEach((el, k) => {
      const prev = blocks[k]
      if (!prev || !el) throw new Error('a block is missing')
      expect(prev.compareDocumentPosition(el) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    })
  })
})

describe('the pick form', () => {
  const ask: Ask = {
    id: 5200,
    item: 520,
    at: 1,
    question: '',
    options: [
      { key: 'Post', label: 'Post the picked findings', action: 'post' },
      { key: 'Again', label: 'Review it again', action: 'reply' },
      { key: 'Done', label: 'Post nothing', action: 'drop' },
    ],
  }
  const pick = (question: string) => {
    const withQuestion: Board = {
      ...board,
      leaders: board.leaders?.map(l => ({
        ...l,
        cards: l.cards.map(c => (c.id === 520 ? summed({ ...c, asks: [{ ...ask, question }] }) : c)),
      })),
    }
    return render(
      <BoardFixture.Provider value={withQuestion}>
        <ReviewPage id="520" fixed={fixed} />
      </BoardFixture.Provider>,
    )
  }
  const hint = 'Pick the findings to post below, then Post them.'

  it('shows the ask question above the answer box', () => {
    const { container } = pick(
      'Needs work: the retry loop can drop a poster.\n\nA failed batch leaves its entries half written.',
    )
    const move = container.querySelector('#review-move')
    expect(move?.textContent).toContain('Needs work: the retry loop can drop a poster.')
    expect(move?.textContent).toContain('A failed batch leaves its entries half written.')
    expect(move?.textContent).not.toContain(hint)
    const text = container.querySelector('#review-move .md')
    const again = screen.getByRole('button', { name: /Review again/ })
    if (!text) throw new Error('the summary is missing')
    expect(text.compareDocumentPosition(again) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it('falls back to the hint on an empty question', () => {
    const { container } = pick('')
    expect(container.querySelector('#review-move')?.textContent).toContain(hint)
  })
})

describe('the review texts', () => {
  const judged = { ...fixed, detail: { ...fixed.detail, verdict: 'approve', user_verdict: 'need-work' } }

  it('windows the review banter', async () => {
    const comments = Array.from({ length: 25 }, (_, i) => ({
      id: 900 + i,
      item: 521,
      at: 5000 + i,
      author: 'user',
      body: 'remark ' + (i + 1),
    }))
    const sorted = [...comments].sort((a, b) => b.at - a.at)
    const cursor = (c: (typeof comments)[number]) => `${c.at}:comment:${c.id}`
    const banter = vi.fn<ReadWindow>((before: string) => {
      const from = before ? sorted.findIndex(c => cursor(c) === before) + 1 : 0
      const page = sorted.slice(from, from + 20)
      return Promise.resolve({
        entries: page.map((c): BanterEntry => ({
          key: 'comment:' + c.id,
          ts: c.at,
          kind: 'comment',
          id: c.id,
          comment: c,
          row: { id: c.id, ts: c.at, who: 'user', kind: 'comment', text: c.body },
        })),
        total: 25,
        before: from + 20 < 25 ? cursor(page[19]) : undefined,
        window: 20,
      })
    })
    render(
      <BoardFixture.Provider value={board}>
        <ReviewPage id="521" fixed={{ ...fixed, banter }} />
      </BoardFixture.Provider>,
    )
    expect(await screen.findByText('remark 25')).toBeTruthy()
    expect(screen.queryByText('remark 5')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Show more 5' }))
    expect(await screen.findByText('remark 1')).toBeTruthy()
    expect(banter).toHaveBeenLastCalledWith(cursor(sorted[19]), expect.any(AbortSignal))
  })

  it('holds the MR description, Summary, Posted and Verdict as blocks of the Banter, the older description folded', async () => {
    const { container } = render(
      <BoardFixture.Provider value={board}>
        <ReviewPage id="521" fixed={judged} />
      </BoardFixture.Provider>,
    )
    await waitFor(() => expect(container.querySelector('#text-verdict')).not.toBeNull())
    const talk = container.querySelector('#review-talk')
    const ids = [...(talk?.querySelectorAll('li[id^="text-"]') ?? [])].map(li => li.id)
    expect(ids.sort()).toEqual(
      ['text-description-v1', 'text-description-v2', 'text-posted', 'text-summary-v1', 'text-verdict'].sort(),
    )
    expect(talk?.querySelector('#text-description-v1')?.textContent).not.toContain('Adds the lesson export.')
    expect(talk?.querySelector('#text-description-v2')?.textContent).toContain('v2')
    expect(talk?.querySelector('#text-posted')?.textContent).toContain('1 comment on !21')
    expect(talk?.querySelector('#text-verdict')?.textContent).toContain('Approved')
    expect(talk?.querySelector('#text-verdict')?.textContent).toContain('You: requested changes')
    expect(
      [...within(screen.getByRole('navigation', { name: 'Texts' })).getAllByRole('link')].map(a => a.textContent),
    ).toEqual(['MR description', 'Summary', 'Posted', 'Verdict'])
    expect(container.querySelector('#review-summary')).toBeNull()
  })

  it('links only the texts that exist', () => {
    render(
      <BoardFixture.Provider value={board}>
        <ReviewPage id="521" fixed={{ ...fixed, docs: [], detail: { ...fixed.detail, summary: '', findings: [] } }} />
      </BoardFixture.Provider>,
    )
    expect(screen.queryByRole('navigation', { name: 'Texts' })).toBeNull()
  })
})

describe('the review hero stepper', () => {
  it("draws the Board's StageTrack over the inspector's stages, the current column named", () => {
    const { container } = page('521')
    const track = container.querySelector('[data-track]')
    expect([...(track?.querySelectorAll('[aria-label]') ?? [])].map(c => c.getAttribute('aria-label'))).toEqual(STAGES)
    expect(track?.textContent).toBe('reviewing')
    expect(track?.querySelectorAll('svg.lucide-check')).toHaveLength(1)
  })

  it('puts a trail step of the review into its column’s card', async () => {
    if (!card) throw new Error('no card')
    const trail = [
      { id: 1, attempt: 1, step: 'refute', round: 1, role: 'reviewer', started: 100, ended: 400, said: 'Two stand' },
    ]
    const lean = { ...card, attempt: 1, steps: undefined, trail }
    const at = (column: string) =>
      render(
        <BoardFixture.Provider value={board}>
          <ReviewStepCard c={lean} column={column} />
        </BoardFixture.Provider>,
      )
    const { container } = at(ColReviewing)
    for (const fact of ['reviewing', 'done', 'reviewer', '5m', 'Two stand'])
      expect(container.textContent).toContain(fact)
    cleanup()
    expect(at(ColCommented).container.textContent).not.toContain('Two stand')
  })

  it('says in a column card who did not work and what a review waits for', () => {
    if (!card) throw new Error('no card')
    const text = (over: Partial<ItemView>, column: string) => {
      const { container } = render(
        <BoardFixture.Provider value={board}>
          <ReviewStepCard c={{ ...card, steps: undefined, trail: [], asks: undefined, ...over }} column={column} />
        </BoardFixture.Provider>,
      )
      const out = container.textContent
      cleanup()
      return out
    }
    expect(text({ column: ColReviewing, state: 'working' }, ColNew)).toContain('no agent worked here')
    const held = { column: ColPick, state: 'waiting', waiting: { reason: WaitUserAction, ref: 'sign in' } } as const
    expect(text(held, ColPick)).toContain('sign in')
    const closed = text({ column: ColVerdict, state: 'wontfix' }, ColVerdict)
    expect(closed).toContain('closed')
    expect(closed).not.toContain('current')
  })
})
