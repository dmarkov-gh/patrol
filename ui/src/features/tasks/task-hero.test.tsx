import type { ReactNode } from 'react'

import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { BoardFixture, clockOf, TASK_STAGES } from '../../sdk'
import { LANES_MAX, TaskPage, testBoard } from '../../sdk/testing'
import { PlannerHero, TaskTrack } from './task-hero'

import type { AccountUsage, FeatureRow, ItemView, Move, TaskDetail, TaskRow } from '../../sdk'

const api = vi.hoisted(() => ({ run: vi.fn(() => Promise.resolve(true)) }))

vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  run: api.run,
  getTask: () =>
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    Promise.resolve({
      key: 'K-1',
      card: '',
      files: [],
      journal: [],
      trees: [],
      stage: 'parts',
    } as unknown as TaskDetail),
}))

const task = (): TaskRow => ({
  key: 'K-1',
  summary: 'Retry the poster',
  status: 'In Progress',
  line: '',
  stage: 'parts',
  tone: 'idle',
  planner: false,
  workers: 0,
  repos: [],
  worktrees: [],
  news: [],
  can: { start: true, 'task-chat': true },
})

const RESET = 1794323400
const rejected: AccountUsage = {
  profile: 'work',
  state: 'rejected',
  threshold: 90,
  rejected_until: RESET,
  holder: 'limit-work: work five_hour rejected, resets ' + clockOf(RESET),
  windows: [{ name: 'five_hour', percent: 100, resets_at: RESET, status: 'rejected' }],
}

function page(features: FeatureRow[], accounts: AccountUsage[] = []) {
  const b = testBoard({ groups: [{ name: 'In Progress', open: true, tasks: [task()] }], features, accounts })
  return render(
    <BoardFixture value={b}>
      <TaskPage taskKey="K-1" />
    </BoardFixture>,
  )
}

beforeEach(() => {
  localStorage.clear()
  api.run.mockClear()
})
afterEach(cleanup)

describe('the planner asks', () => {
  it('says the first line of its question in the hero, besides the question box', () => {
    const row: TaskRow = { ...task(), planner: true, asks: true, you: true, tone: 'you', line: 'asks you' }
    const b = testBoard({
      groups: [{ name: 'In Progress', open: true, tasks: [row] }],
      moves: [
        { id: 3, at: 1, kind: 'question', sender: 'K-1', task: 'K-1', text: 'Which repo?\nthe long part', options: [] },
      ],
    })
    render(
      <BoardFixture value={b}>
        <TaskPage taskKey="K-1" />
      </BoardFixture>,
    )
    expect(screen.getAllByText(/^Which repo\?/).length).toBeGreaterThan(1)
  })

  it("says the planner's question in the hero without markdown", () => {
    const row: TaskRow = { ...task(), planner: true, asks: true, you: true, tone: 'you', line: 'asks you' }
    const text = '## Which **repo** takes `retry_count`, per [the MR](https://example.test/1)?\nthe long part'
    const b = testBoard({
      groups: [{ name: 'In Progress', open: true, tasks: [row] }],
      moves: [{ id: 3, at: 1, kind: 'question', sender: 'K-1', task: 'K-1', text, options: [] }],
    })
    const { container } = render(
      <BoardFixture value={b}>
        <PlannerHero t={row} taskKey="K-1" />
      </BoardFixture>,
    )
    expect(screen.getAllByText('Which repo takes retry_count, per the MR?').length).toBeGreaterThan(0)
    expect(container.textContent).not.toMatch(/\*\*|`|##|\]\(/)
  })
})

describe('a user move without a question', () => {
  const heroText = (row: TaskRow, moves: Move[] = []) => {
    const b = testBoard({ groups: [{ name: 'In Progress', open: true, tasks: [row] }], moves })
    const { container } = render(
      <BoardFixture value={b}>
        <PlannerHero t={row} taskKey="K-1" />
      </BoardFixture>,
    )
    return container.textContent ?? ''
  }

  it('does not say asks you in the hero', () => {
    const row: TaskRow = { ...task(), you: true, tone: 'you', stage: 'design', line: 'your move' }
    expect(heroText(row)).not.toContain('asks you')
  })

  it('says asks you once the question is in the moves', () => {
    const row: TaskRow = { ...task(), asks: true, you: true, tone: 'you', line: 'asks you' }
    const moves = [{ id: 3, at: 1, kind: 'question', sender: 'K-1', task: 'K-1', text: 'Which repo?', options: [] }]
    expect(heroText(row, moves)).toContain('asks you')
  })
})

describe('the task scene', () => {
  it('lays the item set on the grid: a spot for the workers and one for the planner talk', () => {
    const row: TaskRow = { ...task(), planner: true, workers: 1, tone: 'work' }
    const b = testBoard({
      groups: [{ name: 'In Progress', open: true, tasks: [row] }],
      sessions: [
        { name: 'K-1', kind: 'planner', state: 'running', task: 'K-1' },
        { name: 'item:7:coder:1', kind: 'step', state: 'running', task: 'K-1', repo: 'group/lesson', busy: true },
      ],
      talk: [{ at: Math.floor(Date.now() / 1000), session: 'K-1', text: 'task show K-1' }],
    })
    const { container } = render(
      <BoardFixture value={b}>
        <PlannerHero t={row} taskKey="K-1" />
      </BoardFixture>,
    )
    const cells = [...container.querySelectorAll('[style*="grid-column"]')].map(c => c.textContent ?? '')
    expect(cells).toHaveLength(2)
    expect(cells[0]).toContain('Parts')
    expect(cells[1]).toContain('Talk')
  })
})

describe('the task hero stepper', () => {
  it("draws the Board's StageTrack over the task stages, the task's stage named", () => {
    const row: TaskRow = { ...task(), stage: 'design' }
    const b = testBoard({ groups: [{ name: 'In Progress', open: true, tasks: [row] }] })
    const { container } = render(
      <BoardFixture value={b}>
        <TaskPage taskKey="K-1" />
      </BoardFixture>,
    )
    const track = container.querySelector('[data-track]')
    expect([...(track?.querySelectorAll('[aria-label]') ?? [])].map(c => c.getAttribute('aria-label'))).toEqual(
      TASK_STAGES,
    )
    expect(track?.textContent).toBe('design')
    expect(track?.querySelectorAll('svg.lucide-check')).toHaveLength(1)
  })
})

const part = (over: Partial<ItemView>): ItemView =>
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  ({
    id: 1,
    name: 'pay',
    state: 'working',
    waiting: {},
    route: [
      { step: 'code', status: 'current' },
      { step: 'review', status: 'todo' },
    ],
    ...over,
  }) as unknown as ItemView

const inBoard = (node: ReactNode) =>
  render(
    <BoardFixture value={testBoard({ groups: [{ name: 'In Progress', open: true, tasks: [task()] }] })}>
      {node}
    </BoardFixture>,
  )

describe('TaskTrack', () => {
  it('draws the task stages with a task row', () => {
    const { container } = inBoard(<TaskTrack t={task()} taskKey="K-1" parts={[]} />)
    const tracks = container.querySelectorAll('[data-track]')
    expect(tracks).toHaveLength(1)
    const steps = [...tracks[0].querySelectorAll('[aria-label]')]
    expect(steps.map(c => c.getAttribute('aria-label'))).toEqual(TASK_STAGES)
  })

  it('says in a stage card what is done and what is left', async () => {
    const parts = [part({ id: 1, name: 'pay' }), part({ id: 2, name: 'lesson', state: 'merged' })]
    const tasks = [{ key: 'K-1', summary: 'Retry the poster', stage: 'parts', parts }]
    const b = testBoard({ groups: [{ name: 'In Progress', open: true, tasks: [task()] }], tasks })
    const { container } = render(
      <BoardFixture value={b}>
        <TaskTrack t={task()} taskKey="K-1" parts={parts} />
      </BoardFixture>,
    )
    const step = container.querySelector<HTMLElement>('[data-track] [aria-label="parts"]')
    if (!step) throw new Error('no parts step')
    fireEvent.focus(step)
    const card = (await screen.findByRole('tooltip')).textContent
    for (const fact of ['current', '1/2 parts merged', 'pay: code']) expect(card).toContain(fact)
  })

  it('leaves in a passed stage card only the stages from the task’s own', async () => {
    const { container } = inBoard(<TaskTrack t={{ ...task(), stage: 'release' }} taskKey="K-1" parts={[]} />)
    const step = container.querySelector<HTMLElement>('[data-track] [aria-label="research"]')
    if (!step) throw new Error('no research step')
    fireEvent.focus(step)
    const card = (await screen.findByRole('tooltip')).textContent
    expect(card).toContain('release and done')
    expect(card).not.toContain('design')
  })

  it('draws nothing without a task row', () => {
    const { container } = inBoard(<TaskTrack taskKey="K-1" parts={[]} />)
    expect(container.querySelector('[data-track]')).toBeNull()
  })
})

describe('PlannerHero parts', () => {
  it('draws the open parts as mini lanes and no task stages', () => {
    const parts = [part({ id: 1, name: 'pay' }), part({ id: 2, name: 'lesson' }), part({ id: 3, state: 'merged' })]
    const { container } = inBoard(<PlannerHero t={task()} taskKey="K-1" parts={parts} />)
    expect(container.querySelectorAll('[data-track]')).toHaveLength(2)
    expect(container.querySelector('a[href="#/task/K-1/part/3"]')).toBeNull()
    expect(container.querySelector('a[href="#/task/K-1/part/1"]')?.textContent).toBe('pay')
    for (const stage of TASK_STAGES) expect(container.querySelector(`[title="${stage}"]`)).toBeNull()
  })

  it('draws the mini board beside the lanes, linking to the parts page', () => {
    inBoard(<PlannerHero t={task()} taskKey="K-1" parts={[part({})]} />)
    expect(screen.getByRole('link', { name: 'Open the Board' }).getAttribute('href')).toBe('#/task/K-1/parts')
    expect(screen.queryByText(/\+\d+ in work/)).toBeNull()
    expect(screen.queryByText('Open board')).toBeNull()
  })

  it('draws the lanes up to the cap and no +N in work for the rest', () => {
    const parts = Array.from({ length: LANES_MAX + 2 }, (_, i) => part({ id: i + 1, name: 'p' + (i + 1) }))
    const { container } = inBoard(<PlannerHero t={task()} taskKey="K-1" parts={parts} />)
    expect(container.querySelectorAll('[data-track]')).toHaveLength(LANES_MAX)
    expect(screen.queryByText(/\+\d+ in work/)).toBeNull()
  })

  it('draws no lanes and no mini board without parts', () => {
    const { container } = inBoard(<PlannerHero t={task()} taskKey="K-1" />)
    expect(container.querySelector('[data-track]')).toBeNull()
    expect(screen.queryByRole('link', { name: 'Open the Board' })).toBeNull()
  })
})

describe('the task hero menu of a held task', () => {
  it('greys Release out with the hold lines as its tooltip', () => {
    const row: TaskRow = { ...task(), stage: 'release', hold: ['Next item #1'], can: { stop: true } }
    inBoard(<PlannerHero t={row} taskKey="K-1" />)
    fireEvent.keyDown(screen.getByRole('button', { name: 'More' }), { key: 'Enter' })
    const release = screen.getByRole('menuitem', { name: 'Release' })
    expect(release.getAttribute('aria-disabled')).toBe('true')
    expect(release.getAttribute('title')).toBe('Release held\n\nNext item #1')
    fireEvent.click(release)
    expect(api.run).not.toHaveBeenCalled()
  })
})

describe('starting the planner by hand', () => {
  it('works while only the usage threshold holds the tasks feature', async () => {
    page([{ name: 'tasks', live: true, ready: false, hand: true, holder: 'usage-work' }])
    const start = screen.getByRole('button', { name: /Start planner/ })
    expect(start.getAttribute('aria-disabled')).toBeNull()
    fireEvent.click(start)
    await waitFor(() => expect(api.run).toHaveBeenCalledWith('start', { task: 'K-1' }))
  })

  it('is inert with the holder and the reset time while the limit is rejected', () => {
    page([{ name: 'tasks', live: false, ready: false, holder: 'limit-work' }], [rejected])
    const start = screen.getByRole('button', { name: /Start planner/ })
    expect(start.getAttribute('aria-disabled')).toBe('true')
    expect(start.getAttribute('title')).toBe('tasks not live: ' + rejected.holder)
    fireEvent.click(start)
    expect(api.run).not.toHaveBeenCalled()
  })

  it('disables the research chat with the same reason', () => {
    page([{ name: 'tasks', live: false, ready: false, holder: 'limit-work' }], [rejected])
    const chat = screen.getByRole('button', { name: /^Research chat/ })
    expect(chat.getAttribute('aria-disabled')).toBe('true')
    expect(chat.getAttribute('title')).toBe('tasks not live: ' + rejected.holder)
  })
})
