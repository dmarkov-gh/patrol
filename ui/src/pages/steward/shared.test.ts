import { render, renderHook } from '@testing-library/react'
import { createElement } from 'react'
import { describe, expect, it, vi } from 'vitest'

import { RefProposals } from '../../api/tracker'
import { summed } from '../kit/fixtures'
import { TEST_NICKS } from '../../fixtures/test-board'
import { setRegistry } from '../../lib/registry'
import { stageNow, type Placed } from './lanes'
import {
  AskLine,
  AskLines,
  boardColumns,
  heldHead,
  slotWaitText,
  skippedStages,
  StageMark,
  stageRun,
  stateLabel,
  stateTone,
  stewardAsked,
  StuckLine,
  stuckOf,
  useQueue,
} from './shared'

import type { Comment } from '../../api/tracker'
import type { ItemView, Step } from '../../lib/cards'
import type { IssueRow } from '../../lib/types'

const row = (id: number, over: Partial<IssueRow> = {}): IssueRow => ({
  id,
  category: 'bug',
  text: 'T' + id,
  source: 'user',
  age: '1h',
  at: id,
  state: 'new',
  ...over,
  flow: over.flow && summed(over.flow),
})

const issues = [row(1, { grooming: true }), row(2), row(3, { state: 'working' })]
const extra: IssueRow[] = []

vi.mock('../../lib/store', async () => {
  const { testBoard } = await import('../../fixtures/test-board')
  return {
    useIssuePulse: () => 0,
    useBoardKey: <T>(select: (b: ReturnType<typeof testBoard>) => T) => {
      const b = testBoard()
      return select({ ...b, steward: { ...b.steward, issues: [...issues, ...extra] } })
    },
    useLoadedBoard: () => testBoard(),
  }
})

const held = (id: number, state: 'new' | 'working' | 'done' | 'wontfix', reason = 'x', comments: Comment[] = []) =>
  row(id, {
    state,
    flow: {
      id,
      created: 1,
      updated: 1,
      kind: 'issue',
      category: 'bug',
      origin: 'user',
      title: 'T',
      state,
      waiting: {},
      shape: { plan: false, review: 'none', rounds: 1, design: 'none', land: 'auto' },
      files: [],
      attempt: 1,
      held: reason,
      comments,
    },
  })

const said = (id: number, author: string, reply_to?: number, kind?: string): Comment => ({
  id,
  item: 1,
  at: id,
  author,
  body: 'b',
  reply_to,
  kind,
})

describe('a hold reason head', () => {
  it('is the first line before its first colon', () => {
    expect(heldHead(held(1, 'new', 'build failed: tests: 3 failing\nsecond: line'))).toBe('build failed')
    expect(heldHead(held(1, 'new', 'no colon here\nsecond: line'))).toBe('no colon here')
  })

  it('keeps the whole first line when a colon leads it', () => {
    expect(heldHead(held(1, 'new', ': odd reason'))).toBe(': odd reason')
  })

  it('names the stuck state label', () => {
    expect(stateLabel(held(1, 'new', 'build failed: tests'))).toBe('stuck · build failed')
  })
})

describe('the state label of a waiting issue', () => {
  const waiting = (reason: string, ref: string) => {
    const base = held(1, 'working').flow
    if (!base) throw new Error('no flow')
    return row(1, { state: 'working', flow: { ...base, held: undefined, state: 'waiting', waiting: { reason, ref } } })
  }

  it('is only waits for a dep, however many', () => {
    expect(stateLabel(waiting('dep', '#4'))).toBe('waits')
    expect(stateLabel(waiting('dep', '#4 #7'))).toBe('waits')
  })

  it('keeps the feature and slot labels', () => {
    expect(stateLabel(waiting('feature', 'jira'))).toBe('waits · jira')
    expect(stateLabel(waiting('slot', ''))).toBe('waits for a slot')
    expect(stateLabel(waiting('user_action', ''))).toBe('waits for user action')
    expect(stateLabel(waiting('user_action', RefProposals))).toBe('waits for the proposals to be applied')
  })
})

describe('a steward question on a held issue', () => {
  it('is the steward last comment with no reply_to', () => {
    expect(stewardAsked(held(1, 'new', 'x', [said(1, 'user'), said(2, 'steward')]))).toBe(true)
  })

  it('is not one once the comment replies to something', () => {
    expect(stewardAsked(held(1, 'new', 'x', [said(1, 'user'), said(2, 'steward', 1)]))).toBe(false)
  })

  it('is not one when the comment has a kind', () => {
    expect(stewardAsked(held(1, 'new', 'x', [said(1, 'steward', undefined, 'rerun')]))).toBe(false)
    expect(stewardAsked(held(1, 'new', 'x', [said(1, 'steward', undefined, 'left-as-is')]))).toBe(false)
  })

  it('is not one after a later patrol or user comment', () => {
    expect(stewardAsked(held(1, 'new', 'x', [said(1, 'steward'), said(2, 'patrol')]))).toBe(false)
    expect(stewardAsked(held(1, 'new', 'x', [said(1, 'steward'), said(2, 'user')]))).toBe(false)
  })

  it('is not one without a hold or a comment', () => {
    const open = held(1, 'new', 'x', [said(1, 'steward')])
    expect(stewardAsked({ ...open, flow: open.flow && { ...open.flow, held: undefined } })).toBe(false)
    expect(stewardAsked(held(1, 'new'))).toBe(false)
  })

  it('is one for a held issue with an open ask or move user', () => {
    expect(stewardAsked({ ...held(1, 'new'), state: 'asking' })).toBe(true)
    expect(stewardAsked({ ...held(1, 'new'), move: 'user' })).toBe(true)
  })

  it('stays one after a later patrol note on an open ask', () => {
    const asking = { ...held(1, 'new', 'x', [said(1, 'steward'), said(2, 'patrol')]), state: 'asking' as const }
    expect(stewardAsked(asking)).toBe(true)
  })

  it('is not one for an unheld asking issue', () => {
    expect(stewardAsked({ ...row(1), state: 'asking' })).toBe(false)
  })
})

describe('the stuck line', () => {
  it('cuts the reason at its first colon, one truncated span', () => {
    const { container, getByText } = render(
      createElement(StuckLine, { i: held(1, 'new', 'x'.repeat(500) + ': y', [said(1, 'steward')]) }),
    )
    const spans = [...container.querySelectorAll('span.truncate')]
    expect(spans).toHaveLength(1)
    expect(spans[0].textContent).toBe(TEST_NICKS.steward + ' asks you · ' + 'x'.repeat(500))
    expect(getByText('Answer')).toBeTruthy()
    expect(container.querySelector('button')?.className).toContain('t-you')
  })

  it('shows the full reason and Open when the steward asked nothing', () => {
    const { container, getByText, queryByText } = render(
      createElement(StuckLine, { i: held(1, 'new', 'coder blocked: no repo access') }),
    )
    expect(container.querySelector('span.truncate')?.textContent).toBe('stuck · coder blocked: no repo access')
    expect(getByText('Open')).toBeTruthy()
    expect(queryByText('Answer')).toBeNull()
  })
})

describe('the stage chip of a your-move row', () => {
  const chip = (c: HTMLElement) => c.querySelector('span.bg-hover')

  it('shows the stage of an asking issue', () => {
    const { container } = render(createElement(AskLine, { i: row(1, { state: 'asking', stage: 'land' }) }))
    expect(chip(container)?.textContent).toBe('land')
  })

  it('draws the deputy mark in the critter’s place on a judged issue only', () => {
    const judged = row(1, { state: 'asking' })
    const base = held(1, 'new').flow
    const a = render(
      createElement(AskLine, { i: { ...judged, flow: base && { ...base, held: undefined, judging: true } } }),
    )
    expect(a.container.querySelector('.deputy-mark')).toBeTruthy()
    const b = render(createElement(AskLine, { i: judged }))
    expect(b.container.querySelector('.deputy-mark')).toBeNull()
  })

  it('shows the stage of a stuck issue and keeps the truncated text', () => {
    const { container } = render(
      createElement(StuckLine, { i: { ...held(2, 'new', 'plan: which repo'), stage: 'review' } }),
    )
    expect(chip(container)?.textContent).toBe('review')
  })

  it('draws a chip on every row, in row order', () => {
    const list = [row(3, { state: 'asking', stage: 'land' }), { ...held(5, 'new', 'plan: why'), stage: 'review' }]
    const { container } = render(createElement(AskLines, { rows: list, laned: new Set<number>() }))
    expect([...container.querySelectorAll('span.bg-hover')].map(c => c.textContent)).toEqual(['land', 'review'])
  })

  it('draws no chip without a stage', () => {
    const { container } = render(createElement(AskLine, { i: row(3, { state: 'asking' }) }))
    expect(chip(container)).toBeNull()
  })

  it('draws no chip on a laned row', () => {
    const a = render(createElement(AskLine, { i: row(1, { state: 'asking', stage: 'land' }), laned: true }))
    expect(chip(a.container)).toBeNull()
    const s = render(
      createElement(StuckLine, { i: { ...held(2, 'new', 'plan: which repo'), stage: 'review' }, laned: true }),
    )
    expect(chip(s.container)).toBeNull()
  })

  it('keeps the chip of a row outside the laned set', () => {
    const list = [row(3, { state: 'asking', stage: 'land' }), row(4, { state: 'asking', stage: 'review' })]
    const { container } = render(createElement(AskLines, { rows: list, laned: new Set([3]) }))
    expect([...container.querySelectorAll('span.bg-hover')].map(c => c.textContent)).toEqual(['review'])
  })
})

describe('the ask lines', () => {
  const rows = (n: number) => Array.from({ length: n }, (_, k) => row(k + 1, { text: 'Q' + (k + 1) }))

  it('show four rows whole, with no link', () => {
    const { container } = render(createElement(AskLines, { rows: rows(4), laned: new Set<number>() }))
    expect(container.querySelectorAll('button')).toHaveLength(4)
    expect(container.querySelector('a')).toBeNull()
  })

  it('show four of six and +2 more to Your move on the Board page, naming the hidden ones in the tip', () => {
    const { container } = render(createElement(AskLines, { rows: rows(6), laned: new Set<number>() }))
    expect(container.querySelectorAll('button')).toHaveLength(4)
    const links = container.querySelectorAll('a')
    expect(links).toHaveLength(1)
    expect(links[0].textContent).toBe('+2 more')
    expect(links[0].getAttribute('href')).toBe('#/issues/board#st-board-yours')

    const tip = links[0].getAttribute('title') ?? ''
    expect(tip).toContain('#5 Q5')
    expect(tip).toContain('#6 Q6')
    expect(tip).not.toContain('#4')
  })

  it('draw a held row as the stuck line and another as the plain ask', () => {
    const list = [held(1, 'new', 'plan: which repo', [said(1, 'steward')]), row(2, { text: 'Q2' })]
    const { container } = render(createElement(AskLines, { rows: list, laned: new Set<number>() }))
    const texts = [...container.querySelectorAll('span.truncate')].map(s => s.textContent)
    expect(texts).toEqual([TEST_NICKS.steward + ' asks you · plan', 'Q2'])
  })
})

describe('the stuck issues', () => {
  it('take a held issue in any open state, not a closed or unheld one', () => {
    const list = [held(10, 'new'), held(11, 'working'), row(12), held(13, 'done')]
    expect(stuckOf(list).map(i => i.id)).toEqual([10, 11])
  })

  it('are in the queue', () => {
    extra.push(held(20, 'new'), held(21, 'wontfix'))
    const { result } = renderHook(() => useQueue())
    extra.length = 0
    expect(result.current.stuck.map(i => i.id)).toEqual([20])
  })
})

describe('a grooming issue', () => {
  const g = issues[0]

  it('reads as grooming in the work tone', () => {
    expect(stateLabel(g)).toBe('grooming')
    expect(stateTone(g)).toBe('work')
    expect(stateLabel(issues[1])).toBe('new')
  })

  it('reads as waiting for a slot when its next step has no slot', () => {
    const card: ItemView = {
      id: 5,
      created: 1,
      updated: 1,
      kind: 'issue',
      category: 'bug',
      origin: 'user',
      title: 'T',
      state: 'working',
      waiting: {},
      shape: { plan: false, review: 'none', rounds: 1, design: 'none', land: 'auto' },
      files: [],
      attempt: 1,
      slot_wait: true,
    }
    expect(stateLabel(row(5, { state: 'working', flow: card }))).toBe('waits for a slot')
    expect(stateTone(row(5, { state: 'working', flow: card }))).toBe('idle')
    expect(stateLabel(row(6, { state: 'working' }))).toBe('working')
    expect(stateTone(row(6, { state: 'working' }))).toBe('work')
  })

  describe('with a retry queued', () => {
    const waiting = (over: Partial<ItemView>): IssueRow =>
      row(5, {
        state: 'working',
        flow: {
          id: 5,
          created: 1,
          updated: 1,
          kind: 'issue',
          category: 'bug',
          origin: 'user',
          title: 'T',
          state: 'working',
          waiting: {},
          shape: { plan: false, review: 'none', rounds: 1, design: 'none', land: 'auto' },
          files: [],
          attempt: 1,
          slot_wait: true,
          events: [{ seq: 1, at: 10, kind: 'item.retried', actor: 'steward', payload: { step: 'code' } }],
          ...over,
        },
      })
    const step = (started: number): Step => ({
      id: 1,
      item: 5,
      attempt: 1,
      step: 'code',
      round: 1,
      role: 'coder',
      started,
      output: {},
    })

    it('reads retry STEP queued with the slots taken', () => {
      expect(stateLabel(waiting({}), { busy: 2, slots: 2 })).toBe('retry code queued · waits for a slot 2/2')
      expect(stateLabel(waiting({}))).toBe('retry code queued · waits for a slot')
    })

    it('reads plain once a step started after the retry, or with no retry', () => {
      expect(stateLabel(waiting({ steps: [step(10)] }), { busy: 2, slots: 2 })).toBe('waits for a slot')
      expect(stateLabel(waiting({ events: [] }), { busy: 2, slots: 2 })).toBe('waits for a slot')
    })

    it('stays stuck when held', () => {
      expect(stateLabel(waiting({ held: 'build failed: tests' }), { busy: 2, slots: 2 })).toBe('stuck · build failed')
    })

    it('reads a plain slot wait on a held issue', () => {
      expect(slotWaitText(waiting({ held: 'build failed: tests' }), { busy: 2, slots: 2 })).toBe('waits for a slot')
    })
  })

  it('sits in the Board work column', () => {
    const cols = boardColumns(issues)
    expect(cols.work.map(i => i.id)).toEqual([1, 3])
    expect(cols.todo.map(i => i.id)).toEqual([2])
  })

  it('is working in the queue, not fresh', () => {
    const { result } = renderHook(() => useQueue())
    expect(result.current.working.map(i => i.id)).toEqual([1, 3])
    expect(result.current.fresh.map(i => i.id)).toEqual([2])
  })
})

describe('a landed issue', () => {
  const landed = row(8, { state: 'landed', stage: 'land' })

  it('reads landed in a tone other than done’s', () => {
    expect(stateLabel(landed)).toBe('landed')
    expect(stateTone(landed)).toBe('work')
    expect(stateTone(row(9, { state: 'done' }))).toBe('done')
  })

  it('sits in its own Board column, out of work and closed', () => {
    const done = row(9, { state: 'done', closed_at: 500 })
    const wontfix = row(10, { state: 'wontfix', closed_at: 100 })
    const fresh = { ...landed, closed_at: 900 }
    const cols = boardColumns([wontfix, done, row(3, { state: 'working' }), fresh])
    expect(cols.landed.map(i => i.id)).toEqual([8])
    expect(cols.closed.map(i => i.id)).toEqual([9, 10])
    expect(cols.work.map(i => i.id)).toEqual([3])
  })
})

describe('the current stage', () => {
  it('is the issue own stage while it waits on the user', () => {
    expect(stageNow(row(4, { state: 'asking', stage: 'mockup' }), [])).toBe('mockup')
  })

  it('is plan for a grooming issue with no stage', () => {
    expect(stageNow(row(5, { grooming: true }), [])).toBe('plan')
  })

  describe('while a designer step runs', () => {
    const designer: Placed = { key: 'item:8:designer:1', tip: 't', label: 't', kind: 'designer', name: 'm', step: true }
    const running = (id: number, name: string) => {
      const g = held(id, 'working')
      if (!g.flow) throw new Error('no flow')
      const steps = [{ id, item: id, attempt: 1, step: name, round: 1, role: 'designer', started: 1, output: {} }]
      return { ...g, stage: 'design', flow: summed({ ...g.flow, steps }) }
    }

    it('is mockup for a mockup step', () => {
      expect(stageNow(running(8, 'mockup'), [designer])).toBe('mockup')
    })

    it('is design for a design step', () => {
      expect(stageNow(running(9, 'design'), [designer])).toBe('design')
    })
  })

  it('is none for a closed issue or one not started', () => {
    expect(stageNow(row(6, { state: 'done', stage: 'code' }), [])).toBe('')
    expect(stageNow(row(7), [])).toBe('')
  })
})

describe('the stage mark', () => {
  const mark = (ask: boolean) =>
    render(createElement(StageMark, { done: true, failed: false, stuck: false, at: true, ask }))

  it('shows the ask mark where the question was asked', () => {
    expect(mark(true).queryByLabelText('asks you')).not.toBeNull()
  })

  it('does not show it for a working issue', () => {
    expect(mark(false).queryByLabelText('asks you')).toBeNull()
  })
})

describe('the plan stage run', () => {
  setRegistry({
    roles: [],
    steps: [
      { key: 'groom', stage: 'plan', role: 'lead' },
      { key: 'plan', stage: 'plan', role: 'architect' },
      { key: 'mockup', stage: 'mockup', role: 'designer' },
      { key: 'design', stage: 'design', role: 'designer' },
      { key: 'review', stage: 'review', role: 'reviewer' },
    ],
    stages: ['plan', 'mockup', 'code', 'review', 'design'],
    routes: [],
    moved: {},
  })
  const step = (n: number, over: Partial<Step>): Step => ({
    id: n,
    item: 1,
    attempt: 1,
    step: 'plan',
    round: 1,
    role: 'architect',
    started: n,
    output: {},
    ...over,
  })
  const groom = step(1, {
    attempt: 0,
    step: 'groom',
    role: 'lead',
    result: 'groomed',
    tokens: 3000,
    minutes: 2,
    output: { subject: 'Fix the tip' },
  })
  const card = (steps: Step[]): ItemView => ({
    id: 1,
    created: 1,
    updated: 1,
    kind: 'issue',
    category: 'bug',
    origin: 'user',
    title: 'T',
    state: 'working',
    waiting: {},
    shape: { plan: false, review: 'none', rounds: 1, design: 'none', land: 'auto' },
    files: [],
    attempt: 1,
    steps,
  })
  const withSteps = (steps: Step[]) => row(1, { flow: card(steps) })

  it('reads as groomed once its card is groomed', () => {
    expect(stateLabel(row(4, { flow: { ...card([]), state: 'groomed' } }))).toBe('groomed')
  })

  it('shows the groom when the issue has no plan step', () => {
    const run = stageRun(withSteps([groom]), 'plan')
    expect(run?.last.id).toBe(groom.id)
    expect(run?.tip).toBe('plan · groomed · 3k tokens · 2 min\n\nFix the tip')
  })

  it('reports the plan step as last and tips a line for each', () => {
    const plan = step(2, { result: 'planned', tokens: 5000, minutes: 4, output: { subject: 'Plan it' } })
    const run = stageRun(withSteps([groom, plan]), 'plan')
    expect(run?.last.id).toBe(plan.id)
    expect(run?.tip).toBe('groom · groomed · 3k tokens · 2 min\nplan · planned · 5k tokens · 4 min\n\nPlan it')
  })

  describe('the review round an accept skipped', () => {
    const reviewStep = step(2, { step: 'review', role: 'reviewer', result: 'clean' })
    const accepted = (after: number) => ({
      seq: 9,
      at: 20,
      kind: 'item.accepted',
      actor: 'steward',
      payload: { attempt: 1, after, ask: 0 },
    })
    const run = (steps: Step[], after: number) =>
      stageRun(row(1, { flow: { ...card(steps), events: [accepted(after)] } }), 'review')

    it('names the round and who accepted', () => {
      expect(run([reviewStep], 2)?.tip).toContain('round 2 skipped: accepted by steward')
    })

    it('says nothing once a review step ran after the accept', () => {
      const later = step(3, { step: 'review', role: 'reviewer', round: 2 })
      expect(run([reviewStep, later], 2)?.tip).not.toContain('skipped')
    })
  })

  describe('the skipped stages', () => {
    const designStep = step(3, { step: 'design', role: 'designer' })
    const mockupStep = step(4, { step: 'mockup', role: 'designer' })

    it('hold design for a design-none issue without a design step', () => {
      expect(skippedStages(withSteps([]))).toContain('design')
    })

    it('leave design out once its flow has a design step', () => {
      expect(skippedStages(withSteps([designStep]))).not.toContain('design')
    })

    it('leave mockup out once its flow has a mockup step', () => {
      expect(skippedStages(withSteps([]))).toContain('mockup')
      expect(skippedStages(withSteps([mockupStep]))).not.toContain('mockup')
    })
  })
})

describe('the Board queue', () => {
  const flowRow: ItemView = {
    id: 0,
    created: 1,
    updated: 1,
    kind: 'issue',
    category: 'bug',
    origin: 'user',
    title: 'T',
    state: 'groomed',
    waiting: {},
    shape: { plan: false, review: 'none', rounds: 1, design: 'none', land: 'auto' },
    files: [],
    attempt: 0,
  }

  it('goes by the take queue, the issues out of it after', () => {
    const queued = (id: number, queue?: number) =>
      row(id, { state: 'open', flow: queue ? { ...flowRow, id, queue } : undefined })
    const cols = boardColumns([queued(1), queued(2, 2), queued(3, 1), row(4)])
    expect(cols.todo.map(i => i.id)).toEqual([3, 2, 1, 4])
  })
})
