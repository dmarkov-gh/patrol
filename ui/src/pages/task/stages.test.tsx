import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { TaskPage } from './page'
import { PartAskBlock, PartAsks, PartTaps } from './part-asks'
import { askAction, partLabel, partNow, partsLine, routeSteps, stepName, workingStep } from './part-route'
import { SeverityBlocker, type Finding } from '../../api/contract'
import { RefProposals } from '../../api/tracker'
import { dropLocks } from '../../ui/held'
import { setRegistry } from '../../lib/registry'
import { Doer, PartLanes, PartsSection, RouteStepper } from './parts'
import { shipAsks, workerLabel } from '../../features/tasks'

import type { ItemView, Step } from '../../lib/cards'
import type { PlannerAsk, Proposal, SessionRow, TaskDetail, TaskRow } from '../../lib/types'

const api = vi.hoisted(() => {
  const detail: { current: unknown } = { current: null }
  return {
    run: vi.fn(() => Promise.resolve(true)),
    answer: vi.fn(() => Promise.resolve(true)),
    post: vi.fn(() => Promise.resolve(true)),
    ship: vi.fn((..._args: [number, string[], string, number[], number[], File[]?]) => Promise.resolve(true)),
    detail,
  }
})

vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true) }
})
vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  run: api.run,
  shipPart: api.ship,
  answerTaskAsk: api.answer,
  postReplies: api.post,
  getTask: () => Promise.resolve(api.detail.current),
}))

const board = vi.hoisted(() => {
  const sessions: SessionRow[] = []
  const can: Record<string, boolean> = {}
  const asked: { current?: PlannerAsk } = {}
  return { stage: 'design', sessions, can, planner: false, chat: '', asked }
})

vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const { testBoard } = await import('../../fixtures/test-board')
  const task = (): TaskRow => ({
    key: 'K-1',
    summary: 'Retry the poster',
    status: 'In Progress',
    line: '',
    stage: board.stage,
    tone: 'idle',
    planner: board.planner,
    chat: board.chat || undefined,
    asks: !!board.asked.current,
    workers: 0,
    repos: [],
    worktrees: [],
    news: [],
    can: board.can,
  })
  const b = () =>
    testBoard({
      groups: [{ name: 'In Progress', open: true, tasks: [task()] }],
      sessions: board.sessions,
      moves: board.asked.current
        ? [
            {
              id: board.asked.current.id,
              at: board.asked.current.at,
              kind: 'question',
              sender: 'K-1',
              task: 'K-1',
              text: board.asked.current.question,
              options: board.asked.current.options,
            },
          ]
        : [],
    })
  return { ...real, useBoard: () => b(), useLoadedBoard: () => b() }
})

const design = {
  parts: [
    {
      name: 'pay',
      repo: 'gitlab/x/pictures',
      branch: 'K-1',
      title: 'Retry budget',
      items: ['client'],
      done_when: [],
      size: 'M',
    },
    {
      name: 'lesson',
      repo: 'gitlab/x/lesson',
      branch: 'K-1',
      title: 'Retry row',
      items: [],
      done_when: [],
      size: 'S',
      after: ['pay'],
    },
  ],
  file: ['pay', 'lesson'],
}

const detailOf = (stage: string, withDesign = true) =>
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  ({
    key: 'K-1',
    card: '',
    files: [],
    journal: [],
    trees: [],
    stage,
    design: withDesign ? design : undefined,
  }) as unknown as TaskDetail

const part = (over: Partial<ItemView>): ItemView =>
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  ({ id: 1, state: 'working', waiting: {}, route: [], ...over }) as unknown as ItemView

beforeEach(() => {
  localStorage.clear()
  api.run.mockClear()
  api.answer.mockClear()
  api.post.mockClear()
  api.ship.mockClear()
  board.sessions = []
  board.can = {}
  board.planner = false
  board.chat = ''
  board.asked.current = undefined
})
afterEach(cleanup)
afterEach(() => dropLocks(''))

describe('research chat entry', () => {
  const chatRow = (): SessionRow => ({ name: 'chat-K-1', kind: 'chat', task: 'K-1', state: 'running' })
  const open = (name: string | RegExp) =>
    fireEvent.pointerDown(screen.getByRole('button', { name }), { button: 0, ctrlKey: false })

  it('opens with no browser, on a task that has parts too, and sends the picked browser', async () => {
    board.stage = 'parts'
    board.can = { 'task-chat': true }
    api.detail.current = detailOf('parts', false)
    render(<TaskPage taskKey="K-1" />)
    open('Research chat')
    expect(screen.getByRole('radio', { name: 'None' }).getAttribute('aria-checked')).toBe('true')
    fireEvent.click(screen.getByRole('radio', { name: 'cmux browser' }))
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Start' }))
    })
    expect(api.run).toHaveBeenCalledWith('task-chat', { task: 'K-1', browser: 'cmux' })
  })

  it('is inert with the reason while planner runs', () => {
    board.stage = 'parts'
    board.planner = true
    api.detail.current = detailOf('parts', false)
    render(<TaskPage taskKey="K-1" />)
    const btn = screen.getByRole('button', { name: /^Research chat/ })
    expect(btn.getAttribute('aria-disabled')).toBe('true')
    expect(btn.getAttribute('title')).toContain('Stop the planner first')
    open(/^Research chat/)
    expect(screen.queryByRole('button', { name: 'Start' })).toBeNull()
    expect(api.run).not.toHaveBeenCalled()
  })

  it('makes planner’s options, answer field and Send inert with the reason while open', async () => {
    board.stage = 'design'
    board.chat = 'chat-K-1'
    board.sessions = [chatRow()]
    board.asked.current = {
      id: 7,
      at: 1,
      question: 'Which repo?',
      options: [{ key: 'api', label: 'api', action: 'api' }],
    }
    api.detail.current = { ...detailOf('design', false), call: 'locked' }
    render(<TaskPage taskKey="K-1" />)

    expect(await screen.findByText('Which repo?')).toBeTruthy()
    const option = screen.getByRole('button', { name: /^api/ })
    expect(option.getAttribute('aria-disabled')).toBe('true')
    expect(option.getAttribute('title')).toContain('research chat')
    fireEvent.click(option)

    const field = screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Answer planner' })
    expect(field.disabled).toBe(true)
    expect(field.placeholder).toContain('research chat')
    const send = within(field.parentElement ?? document.body).getByRole('button', { name: /Send/ })
    expect(send.getAttribute('aria-disabled')).toBe('true')
    expect(send.getAttribute('title')).toContain('research chat')
    fireEvent.click(send)
    expect(api.answer).not.toHaveBeenCalled()
  })

  it('shows Focus and Close while open, and locks the composer and Approve design', async () => {
    board.stage = 'design'
    board.chat = 'chat-K-1'
    board.sessions = [chatRow()]
    api.detail.current = { ...detailOf('design'), call: 'locked' }
    render(<TaskPage taskKey="K-1" />)
    expect(screen.queryByRole('button', { name: 'Research chat' })).toBeNull()
    expect(screen.queryByRole('button', { name: /Start planner/ })).toBeNull()
    expect(screen.getAllByText('in chat').length).toBeGreaterThan(0)

    const approve = await screen.findByRole('button', { name: /Approve design/ })
    expect(approve.getAttribute('aria-disabled')).toBe('true')
    expect(approve.getAttribute('title')).toContain('research chat')
    fireEvent.click(approve)

    fireEvent.click(screen.getByRole('button', { name: 'Focus' }))
    await waitFor(() => expect(api.run).toHaveBeenCalledWith('focus', { name: 'chat-K-1' }))
    api.run.mockClear()

    const close = screen.getByRole('button', { name: 'Close' })
    fireEvent.click(close)
    expect(api.run).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: /Confirm: / }))
    await waitFor(() => expect(api.run).toHaveBeenCalledWith('session-stop', { name: 'chat-K-1' }))
    expect(api.run).not.toHaveBeenCalledWith('design-approve', { task: 'K-1' })
  })
})

describe('headless planner', () => {
  const hqRow = (call?: boolean): SessionRow => ({
    name: 'K-1',
    kind: 'planner',
    task: 'K-1',
    state: 'running',
    call,
  })

  it('draws its planner at home and offers no start while it runs', () => {
    board.stage = 'parts'
    board.sessions = [hqRow(true)]
    board.can = { start: true }
    api.detail.current = detailOf('parts', false)
    render(<TaskPage taskKey="K-1" />)
    expect(screen.queryByText('Planner is off')).toBeNull()
    expect(screen.queryByRole('img', { name: /^empty / })).toBeNull()
    expect(screen.queryByRole('button', { name: /Open planner chat|Start planner/ })).toBeNull()
    expect(api.run).not.toHaveBeenCalled()
  })

  it('starts planner headless with Start planner when none runs', async () => {
    board.stage = 'parts'
    board.sessions = []
    board.can = { start: true }
    api.detail.current = detailOf('parts', false)
    render(<TaskPage taskKey="K-1" />)
    expect(screen.queryByRole('button', { name: /Open planner chat/ })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: /Start planner/ }))
    await waitFor(() => expect(api.run).toHaveBeenCalledWith('start', { task: 'K-1' }))
    expect(api.run).toHaveBeenCalledTimes(1)
  })
})

describe('task page stepper', () => {
  it('shows the five stages with the current one named', () => {
    board.stage = 'parts'
    api.detail.current = detailOf('parts', false)
    const { container } = render(<TaskPage taskKey="K-1" />)
    for (const s of ['research', 'design', 'parts', 'release', 'done'])
      expect(container.querySelector(`[data-track] [aria-label="${s}"]`)).not.toBeNull()
    expect(container.querySelector('[data-track]')?.textContent).toContain('parts')
    expect(screen.queryByText('release')).toBeNull()
  })
})

describe('Approve design', () => {
  it('lists the pending design’s parts and sends design-approve KEY', async () => {
    board.stage = 'design'
    api.detail.current = detailOf('design')
    render(<TaskPage taskKey="K-1" />)
    const btn = await screen.findByRole('button', { name: /Approve design/ })
    expect(screen.getByText('Retry budget')).toBeTruthy()
    expect(screen.getByText('Retry row')).toBeTruthy()
    fireEvent.click(btn)
    await waitFor(() => expect(api.run).toHaveBeenCalledWith('design-approve', { task: 'K-1' }))
  })

  const asked = (answered?: number) => ({ id: 7, at: 1, question: 'Which repo?', options: [], answered })

  const held = [{ waiting: 1 }, { call: 'running' }, { call: 'waiting' }, { call: 'ready', asks: [asked()] }]

  it.each(held)('hides the design while the planner holds the turn: %o', async over => {
    board.stage = 'design'
    api.detail.current = { ...detailOf('design'), ...over }
    render(<TaskPage taskKey="K-1" />)
    await waitFor(() => expect(screen.getByRole('button', { name: 'Files' }).textContent).toContain('0'))
    await act(async () => {
      await Promise.resolve()
    })
    expect(screen.queryByText('Retry budget')).toBeNull()
    expect(screen.queryByRole('button', { name: /Approve design/ })).toBeNull()
    expect(screen.queryByRole('button', { name: /Request changes/ })).toBeNull()
  })

  it('shows the design once the planner holds nothing', async () => {
    board.stage = 'design'
    api.detail.current = { ...detailOf('design'), call: 'ready', waiting: 0, asks: [asked(2)] }
    render(<TaskPage taskKey="K-1" />)
    expect(await screen.findByRole('button', { name: /Approve design/ })).toBeTruthy()
    expect(screen.getByRole('button', { name: /Request changes/ })).toBeTruthy()
  })

  it('shows no button once the stage moved past design', async () => {
    board.stage = 'parts'
    api.detail.current = detailOf('parts')
    render(<TaskPage taskKey="K-1" />)
    await waitFor(() => expect(screen.getByRole('button', { name: 'Files' }).textContent).toContain('0'))
    await act(async () => {
      await Promise.resolve()
    })
    expect(screen.queryByText('Retry budget')).toBeNull()
    expect(screen.queryByRole('button', { name: /Approve design/ })).toBeNull()
  })
})

// A stepper step's tip: the peek card its focus opens.
async function peek(container: HTMLElement, step: string) {
  const cell = container.querySelector<HTMLElement>(`[data-track] [aria-label="${step}"]`)
  if (!cell) throw new Error(`no step ${step}`)
  fireEvent.focus(cell)
  const text = (await screen.findByRole('tooltip')).textContent
  fireEvent.blur(cell)
  await waitFor(() => expect(screen.queryByRole('tooltip')).toBeNull())
  return text
}

describe('part step tips', () => {
  const route = [
    { step: 'plan', status: 'done' },
    { step: 'code', status: 'done' },
    { step: 'review', status: 'skipped' },
  ]
  const coded = part({
    attempt: 1,
    route,
    steps: [
      {
        id: 1,
        item: 1,
        attempt: 1,
        step: 'code',
        round: 2,
        role: 'coder',
        started: 100,
        result: 'done',
        tokens: 12000,
        minutes: 5,
        output: {},
      },
    ],
  })

  it('says in the peek of the stepper that the part has no review step', async () => {
    const { container } = render(<RouteStepper part={coded} />)
    expect(await peek(container, 'review')).toBe('reviewskippedno review step for this part')
  })

  it('names the run, the reason a step was skipped and what the current one waits for', async () => {
    const p = part({
      attempt: 1,
      state: 'waiting',
      waiting: { reason: 'dep', ref: '#9' },
      extra: { skips: { review: 'trivial' } },
      route: [
        { step: 'code', status: 'done' },
        { step: 'review', status: 'skipped' },
        { step: 'checks', status: 'current' },
        { step: 'make', status: 'todo' },
      ],
      steps: coded.steps?.map(s => ({ ...s, ended: 400 })),
    })
    const { container } = render(<RouteStepper part={p} />)
    const code = await peek(container, 'code')
    for (const fact of ['done · round 2', 'coder · 12k tok · 5m']) expect(code).toContain(fact)
    expect(await peek(container, 'review')).toContain('skipped by you: trivial')
    expect(await peek(container, 'checks')).toContain('waits for a part to merge')
    expect(await peek(container, 'make')).toContain('no agent has worked here yet')
  })

  it('names only the current step', () => {
    const routed = part({
      route: [
        { step: 'plan', status: 'done' },
        { step: 'code', status: 'done' },
        { step: 'checks', status: 'current' },
        { step: 'review', status: 'todo' },
      ],
    })
    const { container } = render(<RouteStepper part={routed} />)
    expect(container.textContent).toBe('checks')
    expect(container.querySelectorAll('[data-track] [aria-label]')).toHaveLength(4)
  })

  it('names a current merged step awaits merge in the stepper', () => {
    const { container } = render(<RouteStepper part={part({ route: [{ step: 'merged', status: 'current' }] })} />)
    expect(container.textContent).toBe('awaits merge')
  })

  it('names a current merged step awaits merge in the part lanes', () => {
    const waiting = part({ route: [{ step: 'merged', status: 'current' }] })
    const { container } = render(<PartLanes parts={[waiting]} taskKey="K-1" />)
    expect(container.textContent).toContain('awaits merge')
  })

  it('separates a lane ref’s title from its totals with a blank line', () => {
    const stats = { tokens: 12000, minutes: 5, rounds: 2, asked: 0, wait: 0, asks: [], experts: {} }
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    const withStats = { ...coded, title: 'poster', stats } as unknown as ItemView
    const { container } = render(<PartLanes parts={[withStats]} taskKey="K-1" />)
    const tips = [...container.querySelectorAll('[title]')].map(e => e.getAttribute('title'))
    expect(tips).toContain('#1 · poster\n\n12k tokens · 5 min · 2 rounds')
  })
})

describe('part step doers and marks', () => {
  const role = (key: string, critter: string) => ({ key, label: key, name: key, critter, verb: key })
  const live = (step: string, over: Partial<Step> = {}): Step => ({
    id: 1,
    item: 1,
    attempt: 1,
    step,
    round: 1,
    role: 'coder',
    started: 100,
    output: {},
    ...over,
  })
  const ended = (step: string, over: Partial<Step> = {}) => live(step, { ended: 150, result: 'done', ...over })
  const blocker: Finding = { severity: SeverityBlocker, text: 'wrong row' }
  const cell = (c: HTMLElement, step: string) =>
    c.querySelector<HTMLElement>(
      `[aria-label="${step}"], [title^="${step} ·"], [title^="${stepName(step)} ·"], [title^="no ${step} step"]`,
    )
  const marked = (c: HTMLElement, step: string, sel: string) => cell(c, step)?.querySelector(sel) != null
  const both = (p: ItemView) => [render(<RouteStepper part={p} />), render(<PartLanes parts={[p]} taskKey="K-1" />)]

  beforeEach(() => {
    setRegistry({
      roles: [
        role('coder', 'kitten'),
        role('architect', 'architect'),
        role('editor', 'editor'),
        role('patrol', 'patrol'),
      ],
      steps: [],
      stages: ['plan'],
      routes: [],
      moved: {},
    })
  })
  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('shows the tool beside the critter over a running step', () => {
    const cases: [string, string, string][] = [
      ['code', 'coder', 'keyboard'],
      ['draft', 'editor', 'pencil'],
      ['make', 'patrol', 'square-terminal'],
    ]
    for (const [step, who, icon] of cases) {
      const p = part({ attempt: 1, route: [{ step, status: 'current' }], steps: [live(step, { role: who })] })
      for (const { container } of both(p)) {
        expect(container.querySelector('.critter')).not.toBeNull()
        expect(container.querySelector(`.lucide-${icon}`)).not.toBeNull()
      }
      cleanup()
    }
  })

  it('takes a chip’s said and blockers from its trail', async () => {
    const run = ended('code')
    const p = part({
      attempt: 1,
      route: [{ step: 'code', status: 'current' }],
      steps: [run],
      trail: [{ ...run, said: 'Fixed the row', blockers: 1 }],
    })
    const [stepper, lanes] = both(p)
    for (const { container } of [stepper, lanes]) expect(marked(container, 'code', '.lucide-x')).toBe(true)
    expect(await peek(stepper.container, 'code')).toContain('Fixed the row')
  })

  it('draws no doer without a running step', () => {
    const p = part({ attempt: 1, route: [{ step: 'code', status: 'current' }], steps: [ended('code')] })
    for (const { container } of both(p)) {
      expect(container.querySelector('.critter')).toBeNull()
      expect(container.querySelector('.lucide-keyboard')).toBeNull()
    }
  })

  describe('MR news steps', () => {
    const NOW = 1000
    const patrol = (step: string, over: Partial<Step> = {}) => live(step, { role: 'patrol', ...over })
    const doerOn = (c: HTMLElement, step: string) => cell(c, step)?.querySelector('.critter') != null
    const currentOn = (c: HTMLElement, step: string) =>
      cell(c, step)?.querySelector('[class*="var(--t)"], [class*="ring-[3px]"]') != null
    const routed = (current: string, steps: Step[]) =>
      part({
        attempt: 1,
        route: [
          { step: 'ci', status: 'done' },
          { step: 'team-review', status: current === 'team-review' ? 'current' : 'done' },
          { step: 'merged', status: current === 'merged' ? 'current' : 'todo' },
        ],
        steps,
      })

    beforeEach(() => {
      vi.useFakeTimers({ toFake: ['Date'] })
      vi.setSystemTime(NOW * 1000)
    })
    afterEach(() => {
      vi.useRealTimers()
    })

    it('draws no doer over an open team-review or merged step and keeps its cell current', () => {
      for (const step of ['team-review', 'merged']) {
        const p = routed(step, [patrol(step)])
        expect(workingStep(p)).toBeUndefined()
        for (const { container } of both(p)) {
          expect(container.querySelector('.critter')).toBeNull()
          expect(currentOn(container, step)).toBe(true)
        }
        cleanup()
      }
    })

    it.each([
      ['team-review', 'threads', (ago: number) => patrol('team-review', { round: 2, started: NOW - ago })],
      ['merged', 'approved', (ago: number) => patrol('merged', { started: NOW - ago })],
    ])('draws the doer over the open %s step for under 3 seconds after %s', (step, result, next) => {
      const at = (ago: number) => routed(step, [patrol('team-review', { ended: NOW - ago, result }), next(ago)])
      for (const { container } of both(at(2))) {
        expect(doerOn(container, step)).toBe(true)
        expect(currentOn(container, step)).toBe(true)
      }
      cleanup()
      for (const { container } of both(at(3))) expect(container.querySelector('.critter')).toBeNull()
    })

    it('draws the doer after a merge on an open part, none and no doer row on a settled one', () => {
      const steps = [patrol('merged', { ended: NOW - 2, result: 'merged' })]
      for (const { container } of both(routed('merged', steps))) expect(doerOn(container, 'merged')).toBe(true)
      cleanup()
      for (const { container } of both({ ...routed('merged', steps), state: 'merged' })) {
        expect(container.querySelector('.critter')).toBeNull()
        expect(container.querySelector('[style*="height"]')).toBeNull()
      }
    })

    it('keeps the doer row of the current lane cell while the robot comes and goes', () => {
      const row = (c: HTMLElement, step: string) => cell(c, step)?.querySelector<HTMLElement>('[style*="height"]')
      const waits = [
        { step: 'team-review', steps: [patrol('team-review')] },
        {
          step: 'team-review',
          steps: [patrol('team-review', { ended: NOW - 2, result: 'threads' }), patrol('team-review', { round: 2 })],
        },
        { step: 'team-review', steps: [patrol('team-review', { ended: NOW - 3, result: 'threads' })] },
        {
          step: 'merged',
          steps: [
            patrol('team-review', { ended: NOW - 2, result: 'approved' }),
            patrol('merged', { started: NOW - 2 }),
          ],
        },
        { step: 'merged', steps: [patrol('merged')] },
      ]
      const heights = waits.map(({ step, steps }) => {
        const { container } = render(<PartLanes parts={[routed(step, steps)]} taskKey="K-1" />)
        const h = row(container, step)?.style.height
        cleanup()
        return h
      })
      for (const h of heights) expect(!!h).toBe(true)
      expect(new Set(heights)).toHaveProperty('size', 1)
    })

    it('still draws the doer over open code, ci and rollout steps', () => {
      for (const step of ['code', 'ci', 'rollout']) {
        const p = part({ attempt: 1, route: [{ step, status: 'current' }], steps: [live(step)] })
        expect(workingStep(p)?.step).toBe(step)
        for (const { container } of both(p)) expect(doerOn(container, step)).toBe(true)
        cleanup()
      }
    })
  })

  it('keeps the tool off the 14px board tile', () => {
    const { container, rerender } = render(<Doer s={live('code')} size={14} />)
    expect(container.querySelector('.critter')).not.toBeNull()
    expect(container.querySelector('.lucide-keyboard')).toBeNull()
    rerender(<Doer s={live('code')} size={26} />)
    expect(container.querySelector('.critter')).not.toBeNull()
    expect(container.querySelector('.lucide-keyboard')).not.toBeNull()
  })

  it('marks a finished step with a check, a failed one with an X, a skipped one struck', () => {
    const p = part({
      attempt: 1,
      route: [
        { step: 'plan', status: 'done' },
        { step: 'code', status: 'done' },
        { step: 'checks', status: 'done' },
        { step: 'review', status: 'done' },
        { step: 'make', status: 'skipped' },
      ],
      steps: [
        ended('plan'),
        ended('code', { result: 'failed' }),
        ended('checks', { output: { findings: [blocker] } }),
        ended('review', { result: 'lost' }),
      ],
    })
    const [stepper, lanes] = both(p)
    for (const { container } of [stepper, lanes]) {
      expect(marked(container, 'plan', '.lucide-check')).toBe(true)
      for (const s of ['code', 'checks', 'review']) expect(marked(container, s, '.lucide-x')).toBe(true)
      expect(container.querySelector('.lucide-minus')).toBeNull()
    }
    for (const { container } of [stepper, lanes]) {
      expect(marked(container, 'make', '.lucide-ban')).toBe(true)
      expect(marked(container, 'plan', '.lucide-ban')).toBe(false)
    }
  })

  it('keeps the X on a failed current step and on a step the part went back from, and drops it on a new run', () => {
    const failed = part({
      attempt: 1,
      route: [{ step: 'checks', status: 'current' }],
      steps: [ended('checks', { result: 'failed' })],
    })
    const { container } = render(<RouteStepper part={failed} />)
    expect(container.textContent).toBe('checks')
    expect(marked(container, 'checks', '.lucide-x')).toBe(true)
    cleanup()

    const route = [
      { step: 'code', status: 'current' },
      { step: 'review', status: 'done' },
    ]
    const reviewed = ended('review', { output: { findings: [blocker] } })
    const back = part({ attempt: 1, route, steps: [reviewed] })
    for (const r of both(back)) {
      expect(marked(r.container, 'review', '.lucide-x')).toBe(true)
      expect(cell(r.container, 'code')).not.toBeNull()
      expect(marked(r.container, 'code', '.lucide-x')).toBe(false)
    }
    cleanup()

    const again = { ...back, steps: [reviewed, live('review', { id: 2, round: 2, started: 300 })] }
    for (const r of both(again)) expect(r.container.querySelector('.lucide-x')).toBeNull()
    cleanup()

    const old = part({ attempt: 2, route, steps: [ended('review', { result: 'failed' })] })
    for (const r of both(old)) expect(r.container.querySelector('.lucide-x')).toBeNull()
  })

  it('shows a question icon and the ask in the tip of an asking current step', async () => {
    const asking = part({
      attempt: 1,
      state: 'asking',
      route: [{ step: 'code', status: 'current' }],
      steps: [ended('code', { result: 'failed' })],
      asks: [{ id: 1, item: 1, at: 1, question: 'Ship the MR?\nthen', options: [] }],
    })
    const [stepper, lanes] = both(asking)
    for (const { container } of [stepper, lanes]) {
      expect(container.querySelector('[aria-label="asks you"]')).not.toBeNull()
      expect(container.querySelector('.lucide-x')).toBeNull()
    }
    const tip = lanes.container.querySelector('[aria-label="asks you"]')?.closest('[title]')?.getAttribute('title')
    expect(tip).toMatch(/^asks you · Ship the MR\?\n\ncode · failed/)
    const card = await peek(stepper.container, 'code')
    for (const fact of ['asks you · Ship the MR?', 'coder']) expect(card).toContain(fact)
  })

  it('puts what the last run said under the status line', async () => {
    const said = part({
      attempt: 1,
      route: [
        { step: 'code', status: 'done' },
        { step: 'plan', status: 'done' },
      ],
      steps: [
        ended('code', { round: 2, tokens: 12000, minutes: 5, output: { report: 'Added the tool\nmore' } }),
        ended('plan'),
      ],
    })
    const [stepper, lanes] = both(said)
    const tips = [...lanes.container.querySelectorAll('[title]')].map(e => e.getAttribute('title'))
    expect(tips).toContain('code · round 2 · done · 12k tokens · 5 min\n\nAdded the tool')
    expect(tips).toContain('plan · done')
    const card = await peek(stepper.container, 'code')
    for (const fact of ['done · round 2', '12k tok · 5m', 'Added the tool']) expect(card).toContain(fact)
    expect(await peek(stepper.container, 'plan')).toContain('done')
  })

  it('tips a step the part lacks with no STEP step for this part', () => {
    const other = part({
      id: 2,
      route: [
        { step: 'plan', status: 'done' },
        { step: 'review', status: 'todo' },
      ],
    })
    const short = part({ id: 3, route: [{ step: 'plan', status: 'done' }] })
    const lanes = render(<PartLanes parts={[other, short]} taskKey="K-1" />)
    const tips = [...lanes.container.querySelectorAll('[title]')].map(e => e.getAttribute('title'))
    expect(tips).toContain('no review step for this part')
  })
})

describe('part route', () => {
  it('names what a part does now', () => {
    const pay = part({ id: 1, name: 'pay', repo: 'x/pictures', route: [{ step: 'code', status: 'current' }] })
    expect(partNow(pay)).toBe('pay: code')
  })

  it('reads an open merged step as awaiting merge', () => {
    const pay = part({
      id: 1,
      name: 'k8s-pictures',
      repo: 'x/pictures',
      route: [{ step: 'merged', status: 'current' }],
    })
    expect(partNow(pay)).toBe('k8s-pictures: awaits merge')
    expect(partsLine([pay])).toBe('k8s-pictures: awaits merge')
  })

  it('reads a part waiting for an asleep feature as waking it', () => {
    const wait = part({ id: 1, name: 'api', state: 'waiting', waiting: { reason: 'feature', ref: 'kind' } })
    expect(partNow(wait)).toBe('api waits · kind')
    expect(partNow(wait, [wait], ['docker'])).toBe('api waits · kind')
    expect(partNow(wait, [wait], ['kind'])).toBe('api wakes · kind')
    expect(partsLine([wait], ['kind'])).toBe('api wakes · kind')
  })

  it('names every part a waiting part waits for and the merge condition', () => {
    const k8s = part({ id: 1, name: 'k8s-supplement', state: 'working' })
    const vm = part({ id: 2, name: 'vm-supplement-off', state: 'waiting', waiting: { reason: 'dep', ref: '#1' } })
    const api = part({ id: 3, name: 'api', state: 'working' })
    const both = part({ id: 4, name: 'ui', state: 'waiting', waiting: { reason: 'dep', ref: '#1 #3' } })
    const lost = part({ id: 5, name: 'docs', state: 'waiting', waiting: { reason: 'dep', ref: '#9' } })

    expect(partsLine([k8s, vm])).toBe('k8s-supplement: working · vm-supplement-off waits for k8s-supplement to merge')
    expect(partNow(both, [k8s, api, both])).toBe('ui waits for k8s-supplement and api to merge')
    expect(partNow(lost, [k8s, lost])).toBe('docs waits for a part to merge')

    const header = (parts: ItemView[]) => {
      const { container } = render(<PartsSection parts={parts} taskKey="K-1" />)
      const note = container.querySelector('p.text-mute')?.textContent
      cleanup()
      return note
    }
    expect(header([k8s, vm])).toBe('1 waits for k8s-supplement to merge')
    expect(header([k8s, api, both])).toBe('1 waits for k8s-supplement and api to merge')
    expect(header([k8s, vm, both, api])).toBe('2 wait for k8s-supplement and api to merge')
    expect(header([k8s, lost])).toBe('1 waits for a part to merge')
  })

  it('labels two parts of one repo apart', () => {
    const a = part({ id: 1, name: 'api', repo: 'x/pictures', title: 'Retry budget' })
    const b = part({ id: 2, name: 'migrate', repo: 'x/pictures', title: 'Move rows' })
    const { container } = render(<PartLanes parts={[a, b]} taskKey="K-1" />)
    expect(screen.getByText('api')).toBeTruthy()
    expect(screen.getByText('migrate')).toBeTruthy()
    const tips = [...container.querySelectorAll('[title]')].map(e => e.getAttribute('title'))
    expect(tips).toContain('api · x/pictures · Retry budget')
    expect(tips).toContain('migrate · x/pictures · Move rows')
  })

  it('falls back from name to repo to id', () => {
    expect(partLabel(part({ id: 3, name: 'pay', repo: 'x/pictures' }))).toBe('pay')
    expect(partLabel(part({ id: 3, repo: 'x/pictures' }))).toBe('pictures')
    expect(partLabel(part({ id: 3 }))).toBe('#3')
  })

  it('names a worker by its part', () => {
    const parts = [part({ id: 2, name: 'lesson', repo: 'x/pictures' })]
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    const sess = (name: string) => ({ name, repo: 'x/pictures' }) as unknown as SessionRow
    expect(workerLabel(sess('item:2:coder:1'), parts)).toBe('lesson')
    expect(workerLabel(sess('item:9:coder:1'), parts)).toBe('x/pictures')
    expect(workerLabel(sess('K-1'), parts)).toBe('x/pictures')
  })

  it('asks the user to resume a part only they can move', async () => {
    const mig = part({
      id: 80,
      repo: 'x/api',
      state: 'waiting',
      waiting: { reason: 'user_action', ref: 'migrated: confirm to run' },
    })
    expect(askAction(mig)).toBe('resume')
    expect(partNow(mig)).toBe('api: resume?')
    const rows = shipAsks([{ key: 'K-1', summary: 's', stage: 'parts', parts: [mig] }])
    expect(rows).toMatchObject([{ text: 'api · migrated: confirm to run', verb: 'Resume' }])
    render(<PartTaps part={mig} />)
    fireEvent.click(screen.getByRole('button', { name: /Resume/ }))
    await waitFor(() => expect(api.run).toHaveBeenCalledWith('item-resume', { id: 80 }))
  })

  it('offers no Resume to a part waiting for its proposals', () => {
    const mig = part({ id: 82, repo: 'x/api', state: 'waiting', waiting: { reason: 'user_action', ref: RefProposals } })
    expect(askAction(mig)).toBe('apply proposals')
    expect(partNow(mig)).toBe('api: apply proposals')
    const rows = shipAsks([{ key: 'K-1', summary: 's', stage: 'parts', parts: [mig] }])
    expect(rows).toMatchObject([{ verb: 'Apply proposals' }])
    render(<PartTaps part={mig} />)
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('starts the Ship pick on No reviewer with Ship enabled, then sends the picked names', async () => {
    const options = (pick?: string[]) => [
      { key: 'Ship', label: 'ship', action: 'ship', pick },
      { key: 'Drop', label: 'drop', action: 'drop' },
    ]
    const asking = (pick?: string[]) =>
      part({
        id: 81,
        repo: 'x/api',
        state: 'asking',
        asks: [{ id: 5, item: 81, at: 1, question: 'Ship?', options: options(pick) }],
      })

    render(<PartTaps part={asking(['ann', 'bob'])} />)
    expect(screen.getByRole('button', { name: /Ship/ }).getAttribute('aria-disabled')).toBeNull()
    expect(screen.getByRole('button', { name: /Reviewer/ }).textContent).toContain('None')

    fireEvent.pointerDown(screen.getByRole('button', { name: /Reviewer/ }), { button: 0, ctrlKey: false })
    const boxes = await screen.findAllByRole('menuitemcheckbox')
    expect(boxes.map(r => r.textContent)).toEqual(['No reviewer', 'ann', 'bob'])
    expect(boxes[0].getAttribute('aria-checked')).toBe('true')
    fireEvent.click(await screen.findByRole('menuitemcheckbox', { name: 'ann' }))
    fireEvent.click(await screen.findByRole('menuitemcheckbox', { name: 'bob' }))
    expect(screen.getByRole('menuitemcheckbox', { name: 'No reviewer' }).getAttribute('aria-checked')).toBe('false')
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' })
    expect(screen.getByRole('button', { name: /Reviewer/ }).textContent).toContain('ann +1')
    fireEvent.click(screen.getByRole('button', { name: /Ship/ }))
    await waitFor(() => expect(api.ship).toHaveBeenCalledWith(81, ['ann', 'bob'], '', [], [], []))
    cleanup()
    dropLocks('')

    render(<PartTaps part={asking(['ann', 'bob'])} />)
    fireEvent.click(screen.getByRole('button', { name: /Ship/ }))
    await waitFor(() => expect(api.ship).toHaveBeenCalledWith(81, ['-none'], '', [], [], []))
    cleanup()
    dropLocks('')

    render(<PartTaps part={asking()} />)
    expect(screen.queryByRole('button', { name: /Reviewer/ })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: /Ship/ }))
    await waitFor(() => expect(api.ship).toHaveBeenCalledWith(81, [], '', [], [], []))
  })

  it('shows the comment field with Ship on a Ship ask without findings, and a comment turns it into Rework', async () => {
    const asking = part({
      id: 83,
      repo: 'x/api',
      state: 'asking',
      asks: [
        {
          id: 7,
          item: 83,
          at: 1,
          question: 'Ship?',
          options: [
            { key: 'Ship', label: 'ship', action: 'ship' },
            { key: 'Rework', label: 'rework', action: 'reply' },
          ],
        },
      ],
    })
    render(<PartTaps part={asking} />)
    expect(screen.queryByRole('button', { name: /^Rework/ })).toBeNull()
    fireEvent.change(screen.getByLabelText('Comment to the coder'), { target: { value: 'one more thing' } })
    fireEvent.click(screen.getByRole('button', { name: /^Rework/ }))
    await waitFor(() => expect(api.ship).toHaveBeenCalledWith(83, [], 'one more thing', [], [], []))
  })

  it('shows a routed finding with its link, no pick, and leaves it out of the count', () => {
    const asking = part({
      id: 84,
      task: 'K-1',
      repo: 'x/api',
      state: 'asking',
      asks: [
        {
          id: 8,
          item: 84,
          at: 1,
          question: 'Ship?',
          options: [{ key: 'Ship', label: 'ship', action: 'ship' }],
          findings: [
            { severity: 'nit', path: 'a.go', text: 'rename' },
            { severity: 'nit', path: 'b.md', text: 'no log line', routed: 'x/docs', instruction: 7 },
          ],
        },
      ],
    })
    render(<PartTaps part={asking} />)
    expect(screen.queryByRole('button', { name: 'Fix finding 2' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Accept finding 2' })).toBeNull()
    expect(screen.getByRole('link', { name: 'instruction #7' }).getAttribute('href')).toContain('#instruction-7')
    expect(screen.getByText('1 of 1 accepted')).toBeTruthy()
  })

  it('offers Accept only on a not-checked line, Fix and Accept on a not-met one', () => {
    const asking = part({
      id: 85,
      repo: 'x/api',
      state: 'asking',
      asks: [
        {
          id: 9,
          item: 85,
          at: 1,
          question: 'Ship?',
          options: [{ key: 'Ship', label: 'ship', action: 'ship' }],
          findings: [
            { severity: 'should', text: 'not checked: tone' },
            { severity: 'should', text: 'not met: budget' },
          ],
        },
      ],
    })
    render(<PartTaps part={asking} />)
    expect(screen.getByText('done-when not checked')).toBeTruthy()
    expect(screen.getByText(/Ship takes it unchecked/)).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Fix finding 1' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Accept finding 1' })).toBeTruthy()
    expect(screen.getByText('done-when not met')).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Fix finding 2' })).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Accept finding 2' })).toBeTruthy()
  })

  describe('after a tap', () => {
    const shipAsk = (id: number) =>
      part({
        id: 100 + id,
        repo: 'x/api',
        state: 'asking',
        asks: [
          { id, item: 100 + id, at: 1, question: 'Ship?', options: [{ key: 'Ship', label: 'ship', action: 'ship' }] },
        ],
      })
    const postAsk = (id: number, answered?: number) =>
      part({
        id: 91,
        repo: 'x/api',
        state: 'asking',
        asks: [
          {
            id,
            item: 91,
            at: 1,
            question: 'Post?',
            options: [{ key: 'Post', label: 'post', action: 'post' }],
            answered,
          },
        ],
      })

    it('keeps Ship busy until the ask closes', async () => {
      const onSent = vi.fn()
      const { rerender } = render(<PartTaps part={shipAsk(7)} onSent={onSent} />)
      fireEvent.click(screen.getByRole('button', { name: /Ship/ }))
      await waitFor(() => expect(onSent).toHaveBeenCalledTimes(1))
      expect(screen.getByRole('button', { name: /Ship/ }).getAttribute('aria-disabled')).toBe('true')

      rerender(<PartTaps part={shipAsk(7)} onSent={onSent} />)
      expect(screen.getByRole('button', { name: /Ship/ }).getAttribute('aria-disabled')).toBe('true')

      rerender(<PartTaps part={postAsk(7, 2)} onSent={onSent} />)
      expect(screen.queryByRole('button', { name: /Ship/ })).toBeNull()
    })

    it('calls onSent on a Ship success only', async () => {
      const onSent = vi.fn()
      api.ship.mockResolvedValueOnce(false)
      render(<PartTaps part={shipAsk(8)} onSent={onSent} />)
      fireEvent.click(screen.getByRole('button', { name: /Ship/ }))
      await waitFor(() => expect(api.ship).toHaveBeenCalledTimes(1))
      await waitFor(() => expect(screen.getByRole('button', { name: /Ship/ }).getAttribute('aria-disabled')).toBeNull())
      expect(onSent).not.toHaveBeenCalled()

      fireEvent.click(screen.getByRole('button', { name: /Ship/ }))
      await waitFor(() => expect(onSent).toHaveBeenCalledTimes(1))
    })

    it('keeps Post busy while posting and after, and frees it on a failure', async () => {
      const onSent = vi.fn()
      let done: (ok: boolean) => void = () => undefined
      api.post.mockImplementationOnce(() => new Promise<boolean>(r => (done = r)))
      render(<PartTaps part={postAsk(9)} onSent={onSent} />)
      fireEvent.click(screen.getByRole('button', { name: /Post/ }))
      await waitFor(() =>
        expect(screen.getByRole('button', { name: /Post/ }).getAttribute('aria-disabled')).toBe('true'),
      )

      await act(async () => {
        done(false)
        await Promise.resolve()
      })
      await waitFor(() => expect(screen.getByRole('button', { name: /Post/ }).getAttribute('aria-disabled')).toBeNull())
      expect(onSent).not.toHaveBeenCalled()

      fireEvent.click(screen.getByRole('button', { name: /Post/ }))
      await waitFor(() => expect(onSent).toHaveBeenCalledTimes(1))
      expect(screen.getByRole('button', { name: /Post/ }).getAttribute('aria-disabled')).toBe('true')
    })
  })

  it('PartAsks shows the held hint for an amended part', () => {
    const asking = part({
      id: 82,
      repo: 'x/api',
      state: 'asking',
      asks: [{ id: 6, item: 82, at: 1, question: 'Ship?', options: [{ key: 'Ship', label: 'ship', action: 'ship' }] }],
    })
    const hint = /^Ship is hidden while the pending design amends this part/
    render(<PartAsks taskKey="K-1" parts={[asking]} amend={[82]} />)
    expect(screen.getByText('Ship?')).toBeTruthy()
    expect(screen.getByText(hint)).toBeTruthy()
    expect(screen.queryByRole('button', { name: /Ship/ })).toBeNull()
    cleanup()

    render(<PartAsks taskKey="K-1" parts={[asking]} />)
    expect(screen.getByRole('button', { name: /Ship/ })).toBeTruthy()
    expect(screen.queryByText(hint)).toBeNull()
  })

  const proposed = (id: number, branch: string, path: string): Proposal =>
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    ({ id, target: 'repo', repo: 'x/api', branch, path, state: 'open', at: 1 }) as unknown as Proposal
  const shipping = (over: Partial<ItemView>) => part({ id: 82, repo: 'x/api', branch: 'K-1-api', ...over })

  it('PartAsks holds Ship for an open proposal', () => {
    const asking = shipping({
      state: 'asking',
      asks: [{ id: 6, item: 82, at: 1, question: 'Ship?', options: [{ key: 'Ship', label: 'ship', action: 'ship' }] }],
    })
    render(<PartAsks taskKey="K-1" parts={[asking]} proposals={[proposed(1, 'K-1-api', 'Makefile')]} />)
    expect(screen.getByText(/^Ship is hidden while a proposed file is open/)).toBeTruthy()
    expect(screen.queryByRole('button', { name: /Ship/ })).toBeNull()
    expect(screen.queryByText('Makefile')).toBeNull()
  })

  it("PartAskBlock lists the part's proposals", () => {
    const detail = {
      ...detailOf('parts', false),
      proposals: [proposed(1, 'K-1-api', 'Makefile'), proposed(2, 'K-1-other', 'go.mod')],
    }
    render(<PartAskBlock part={shipping({ state: 'working' })} detail={detail} />)
    expect(screen.getByText('your move')).toBeTruthy()
    expect(screen.getAllByText('Makefile').length).toBeGreaterThan(0)
    expect(screen.getByRole('button', { name: /Apply/ })).toBeTruthy()
    expect(screen.queryByText('go.mod')).toBeNull()
  })

  it('PartAsks draws the whole question and the other options under What to change', () => {
    const asking = part({
      id: 83,
      repo: 'x/api',
      state: 'asking',
      asks: [
        {
          id: 7,
          item: 83,
          at: 1,
          question: 'The tests pass.\n\nThe migration needs a second look.',
          options: [
            { key: 'Rework', label: 'rework', action: 'rework' },
            { key: 'Done', label: 'done', action: 'done' },
          ],
        },
      ],
    })
    const { container } = render(<PartAsks taskKey="K-1" parts={[asking]} />)
    expect(screen.getByText('The migration needs a second look.')).toBeTruthy()
    expect(screen.getByLabelText('What to change')).toBeTruthy()
    for (const name of ['Rework', 'Done']) expect(screen.getByRole('button', { name })).toBeTruthy()
    expect(container.querySelector('a[href="#/task/K-1/part/83"]')).toBeTruthy()
  })

  it('shares the steps any part draws in route order', () => {
    const a = part({
      route: [
        { step: 'code', status: 'current' },
        { step: 'ship', status: 'todo' },
      ],
    })
    const b = part({
      route: [
        { step: 'plan', status: 'done' },
        { step: 'code', status: 'todo' },
      ],
    })
    expect(routeSteps([a, b], ['plan', 'code', 'checks', 'ship'])).toEqual(['plan', 'code', 'ship'])
  })
})
