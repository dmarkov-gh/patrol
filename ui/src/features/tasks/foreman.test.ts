import { render } from '@testing-library/react'
import { createElement, Fragment, type ReactNode } from 'react'
import { describe, expect, it } from 'vitest'

import { AskRow, BoardFixture, shipAsks, shipTasks, TASK_STAGES, WaitUserAction } from '../../sdk'
import { testBoard, type State } from '../../sdk/testing'
import { movingTasks } from './asks'
import { actLine, foremanGroups, lane, runningTasks, tileLine } from './foreman'

import type { ItemView, MRRow, SessionRow, ShipTask, TaskRow } from '../../sdk'

const row = (over: Partial<TaskRow> = {}): TaskRow => ({
  key: 'K-1',
  summary: 'Retry the poster',
  status: 'In Progress',
  line: '',
  tone: 'idle',
  planner: false,
  workers: 0,
  repos: [],
  worktrees: [],
  news: [],
  can: {},
  ...over,
})

const part = (state: State): ItemView => ({
  id: 1,
  created: 0,
  updated: 0,
  kind: 'part',
  category: 'bug',
  origin: 'task',
  repo: 'svc',
  title: 'Part',
  state,
  waiting: {},
  shape: { plan: false, review: 'sonnet', rounds: 1, design: '', land: '' },
  files: [],
  attempt: 1,
})

const task = (stage: string, over: Partial<ShipTask> = {}): ShipTask => ({
  key: 'K-1',
  summary: 'Retry the poster',
  stage,
  parts: [],
  ...over,
})

const planner = (key: string, busy: boolean) =>
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  ({ name: key, kind: 'planner', task: key, state: 'running', busy }) as SessionRow

const atStep = (step: string, role: string): ItemView => ({
  ...part('working'),
  route: [{ step, status: 'current' }],
  steps: [{ id: 1, item: 1, attempt: 1, step, round: 1, role, started: 1, output: {} }],
})

describe('what runs', () => {
  const review = task('parts', { key: 'K-1', parts: [atStep('team-review', 'patrol')] })
  const merge = task('parts', { key: 'K-2', parts: [atStep('merged', 'patrol')] })
  const frozen = task('parts', {
    key: 'K-3',
    parts: [{ ...part('working'), frozen: 'code', route: [{ step: 'code', status: 'current' }] }],
  })
  const idle = task('research', { key: 'K-4', planner: true })
  const coding = task('parts', { key: 'K-5', parts: [atStep('code', 'coder')] })
  const checking = task('parts', { key: 'K-6', parts: [atStep('checks', 'patrol')] })

  const making = task('parts', { key: 'K-8', parts: [atStep('make', 'patrol')] })

  it('counts a code step, checks, make or a busy planner turn, no wait', () => {
    const tasks = [review, merge, frozen, idle, coding, checking, making]
    expect(runningTasks(tasks, [planner('K-4', false)]).map(t => t.key)).toEqual(['K-5', 'K-6', 'K-8'])
    expect(runningTasks(tasks, [planner('K-4', true)]).map(t => t.key)).toEqual(['K-4', 'K-5', 'K-6', 'K-8'])
  })

  it('names waiting tasks as waits', () => {
    expect(actLine([review, merge, frozen, { ...review, key: 'K-7' }])).toBe(
      'waits for team review K-1, K-7 · waits for the merge K-2 · code waits K-3',
    )
  })

  it('names why a part waits, and the parts fallback', () => {
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    const mrs = [
      { url: 'a', approval_reset: true },
      { url: 'b', blocked: 'no approval' },
    ] as unknown as MRRow[]
    const reset = { ...review, parts: [{ ...atStep('team-review', 'patrol'), mr: 'a' }], mrs }
    const blocked = { ...merge, parts: [...review.parts, { ...atStep('merged', 'patrol'), mr: 'b' }], mrs }
    expect(actLine([reset, blocked, task('parts', { key: 'K-9' })])).toBe(
      'waits for team review (approval reset) K-1 · waits for the merge (no approval) K-2 · parts wait K-9',
    )
  })
})

describe('tileLine', () => {
  it('reads Stopped in the idle tone for a stopped task at any stage', () => {
    for (const stage of ['research', 'design', 'parts', 'release'])
      expect(tileLine(task(stage, { row: row({ stopped: true }) }))).toEqual({ text: 'Stopped', tone: 'idle' })
  })

  it('keeps the ask of a stopped task that asks', () => {
    expect(tileLine(task('research', { asks: true, row: row({ stopped: true }) }))).toEqual({
      text: 'asks you',
      tone: 'you',
    })
  })

  it('shows no count for a parts-stage task without parts', () => {
    const line = tileLine(task('parts', { row: row() }))
    expect(line?.text).not.toContain('0/0')
    expect(line?.tone).toBe('idle')
  })

  it('keeps done/total in the work tone for a task with parts', () => {
    const line = tileLine(task('parts', { parts: [part('working'), part('done')], row: row() }))
    expect(line?.text.startsWith('1/2')).toBe(true)
    expect(line?.tone).toBe('work')
  })

  it('says awaits merge for a part at the merged step', () => {
    const waiting = { ...part('working'), route: [{ step: 'merged', status: 'current' }] }
    expect(tileLine(task('parts', { parts: [waiting], row: row() }))?.text).toBe('0/1 · awaits merge')
    const mr = { url: 'u', blocked: 'no approval' } as unknown as MRRow // eslint-disable-line @typescript-eslint/consistent-type-assertions
    const [shipped] = shipTasks(testBoard({ tasks: [task('parts', { parts: [{ ...waiting, mr: 'u' }] })], mrs: [mr] }))
    expect(tileLine(shipped)?.text).toBe('0/1 · no approval')
  })

  it('reads not started in the idle tone for a task without a stage', () => {
    expect(tileLine(task('', { row: row() }))).toEqual({ text: 'not started', tone: 'idle' })
  })
})

describe('not started task', () => {
  const unstarted = task('', { key: 'K-2', row: row({ key: 'K-2' }) })
  const researching = task('research', { key: 'K-3', planner: true, row: row({ key: 'K-3', planner: true }) })

  it('has no current stage and a not started tip on every cell', () => {
    const l = lane(unstarted)
    expect(l.at).toBe(-1)
    expect(l.tone).toBe('idle')
    expect(TASK_STAGES.map((s, n) => l.tips?.(s, n))).toEqual(TASK_STAGES.map(() => 'not started'))
    expect(l.unlabeled).toBe(true)
    expect(lane(researching).at).toBe(0)
    expect(lane(researching).unlabeled).toBe(false)
  })

  it('is absent from the act line', () => {
    expect(actLine([unstarted, researching], [planner('K-3', true)])).toBe('researching K-3')
  })

  it('has its own Board group, absent without such a task', () => {
    const groups = foremanGroups([unstarted, researching])
    expect(groups.map(g => [g.id, g.title, g.n])).toEqual([
      ['yours', 'Your move', 0],
      ['work', 'In work', 1],
      ['queued', 'Not started', 1],
    ])
    expect(foremanGroups([researching]).some(g => g.id === 'queued')).toBe(false)
  })
})

describe('foremanGroups', () => {
  it('puts the tasks that wait for the user first, the staged ones in work and leaves done tasks out', () => {
    const asking = task('parts', { key: 'K-4', asks: true })
    const working = task('parts', { key: 'K-5' })
    const done = task('done', { key: 'K-6' })
    const groups = foremanGroups([working, asking, done])
    expect(groups.map(g => [g.id, g.n])).toEqual([
      ['yours', 1],
      ['work', 1],
    ])
  })

  it("holds an auto task's run control while the intake is off", () => {
    const icon = (t: ShipTask, intake: boolean) => {
      const body = foremanGroups([t], intake).find(g => g.id === 'work')?.body
      const { container, unmount } = render(createElement(Fragment, null, body))
      const button = container.querySelector('button[aria-label^="Run · "]')
      const found = ['play', 'square'].find(i => button?.querySelector(`svg.lucide-${i}`))
      unmount()
      return found
    }
    const working = task('parts', { parts: [part('working')], row: row() })
    const idle = [task('research', { row: row() }), working, task('release', { row: row() })]
    for (const t of idle) {
      expect(icon(t, false)).toBe('play')
      expect(icon(t, true)).toBe('square')
    }
    expect(icon(task('research', { row: row({ run: 'start' }) }), false)).toBe('square')
    expect(icon(task('research', { planner: true, row: row({ planner: true }) }), false)).toBe('square')
    expect(icon(task('research', { row: row({ run: 'stop' }) }), true)).toBe('play')
  })

  it('puts a releasable done task in Your move with a Release ask', () => {
    const releasable = task('done', { key: 'K-7', row: row({ key: 'K-7', can: { release: true } }) })
    const held = task('release', {
      key: 'K-8',
      row: row({ key: 'K-8', line: 'tick Next item', hold: ['Next item #1'] }),
    })
    const heldMR = task('release', { key: 'K-9', row: row({ key: 'K-9', line: 'release held', hold: ['open MR'] }) })
    const groups = foremanGroups([releasable, held, heldMR])
    expect(groups.map(g => [g.id, g.n])).toEqual([
      ['yours', 2],
      ['work', 1],
    ])
    expect(tileLine(heldMR)).toEqual({ text: 'release held', tone: 'idle' })
    expect(shipAsks([releasable, held]).map(a => [a.key, a.verb, a.text])).toEqual([
      ['K-7:release', 'Release', 'Release · Retry the poster'],
    ])
    expect(tileLine(held)).toEqual({ text: 'tick Next item', tone: 'you' })
    expect(lane(held).meta).toBeUndefined()
    expect(lane(heldMR).meta).toBe('release held')
    expect(actLine([held])).toBe('')
    expect(shipAsks([task('done', { row: row({ hold: ['open MR'] }) })])).toEqual([])
  })

  it('gives a releasable epic the Release row and lane, an unfinished one none', () => {
    const epic = (key: string, done: number, can: TaskRow['can']) =>
      row({ key, can, epic: { done, total: 1, children: [] } })
    const tasks = shipTasks(
      testBoard({
        groups: [{ name: 'Epics', open: true, tasks: [epic('E-1', 1, { release: true }), epic('E-2', 0, {})] }],
      }),
    )
    expect(shipAsks(tasks).map(a => [a.key, a.verb])).toEqual([['E-1:release', 'Release']])
    expect(foremanGroups(tasks).map(g => [g.id, g.n])).toEqual([
      ['yours', 1],
      ['work', 0],
    ])
  })

  it('lists a task closed in Jira and an epic that wait for a tick under Your move', () => {
    const due = { line: 'tick Next item', stage: 'release', tone: 'you' as const, you: true, hold: ['Next item #1'] }
    const closed = row({ key: 'K-1', status: 'Finished', closed: true, ...due })
    const epic = row({ key: 'E-1', epic: { done: 1, total: 1, children: [] }, ...due })
    const tasks = shipTasks(
      testBoard({
        groups: [
          { name: 'Finished', open: false, tasks: [closed, row({ key: 'K-2', status: 'Finished', closed: true })] },
          { name: 'Epics', open: false, tasks: [epic] },
        ],
      }),
    )
    expect(foremanGroups(tasks).map(g => [g.id, g.refs])).toEqual([
      ['yours', ['K-1', 'E-1']],
      ['work', []],
    ])
    expect(tasks.map(t => tileLine(t)?.text)).toEqual(['tick Next item', 'tick Next item'])
  })

  it('puts a task with a pending prod deploy in Your move', () => {
    const release = {
      name: 'svc!1',
      url: 'https://git.example/g/svc/-/merge_requests/1',
      title: 'Retry the poster',
      key: 'K-1',
      tag: 'v1.2.0',
      pipeline: 'success',
      stage: 'success',
      prod: 'manual',
      tone: 'you' as const,
      can: {},
    }
    const tasks = shipTasks(
      testBoard({ tasks: [task('release'), task('release', { key: 'K-2' })], releases: [release] }),
    )
    const waiting = tasks.filter(t => t.prod)
    expect(waiting.map(t => t.key)).toEqual(['K-1'])
    expect(tileLine(waiting[0])).toEqual({ text: 'ready for prod', tone: 'you' })
    expect(foremanGroups(tasks).map(g => [g.id, g.refs])).toEqual([
      ['yours', ['K-1']],
      ['work', ['K-2']],
    ])
    expect(shipAsks(tasks)).toEqual([])
  })

  it('shows a task at release with an open chat as in chat, not deploying', () => {
    const chatting = task('release', { row: row({ chat: 'chat-K-1', line: 'in chat' }) })
    expect(tileLine(chatting)).toEqual({ text: 'in chat', tone: 'idle' })
    expect(lane(chatting).meta).toBe('in chat')
    expect(actLine([chatting])).toBe('')
  })

  it('hides a settled done task', () => {
    const settled = task('done', { key: 'K-9', row: row({ key: 'K-9' }) })
    expect(foremanGroups([settled]).map(g => [g.id, g.n])).toEqual([
      ['yours', 0],
      ['work', 0],
    ])
    expect(shipAsks([settled])).toEqual([])
  })
})

describe('movingTasks', () => {
  it('lists the tasks with a question or a wait on the user, in board order, and leaves one only in work out', () => {
    const asking: ItemView = {
      ...part('asking'),
      asks: [{ id: 3, item: 1, at: 1, question: 'Ship?', options: [{ key: 'Ship', label: 'ship', action: 'ship' }] }],
    }
    const b = testBoard({
      groups: [{ name: 'In Progress', open: true, tasks: [row({ key: 'K-3', can: { release: true } })] }],
      tasks: [
        task('research', { key: 'K-1', asks: true }),
        task('parts', { key: 'K-2', parts: [asking] }),
        task('done', { key: 'K-3' }),
        task('release', { key: 'K-4' }),
        task('release', { key: 'K-5' }),
        task('parts', { key: 'K-6', parts: [part('working')] }),
        task('parts', { key: 'K-7', parts: [part('working')] }),
      ],
      moves: [{ id: 9, at: 1, kind: 'message', sender: 'planner', text: 'Look at the API', task: 'K-7' }],
      releases: [
        {
          name: 'svc!1',
          url: 'https://git.example/g/svc/-/merge_requests/1',
          title: 'Retry the poster',
          key: 'K-4',
          tag: 'v1.2.0',
          pipeline: 'success',
          stage: 'success',
          prod: 'manual',
          tone: 'you',
          can: {},
        },
      ],
      rollouts: [
        {
          id: 4,
          key: 'K-5',
          status: 'choosing',
          tone: 'you',
          service: 'core',
          env: 'stage',
          ref: 'v1',
          checks: [],
          can: {},
        },
      ],
    })
    expect(movingTasks(b).map(t => t.key)).toEqual(['K-3', 'K-1', 'K-2', 'K-4', 'K-5', 'K-7'])
  })
})

describe('a your-move row', () => {
  it('shows an ask row and its tip without markdown', () => {
    const text = '## Which **repo** takes `retry_count`, per [the MR](https://example.test/1)?\nthe long part'
    const asking: ItemView = {
      ...part('asking'),
      name: 'pay',
      asks: [{ id: 1, item: 1, at: 1, question: text, options: [] }],
    }
    const planner = { id: 3, at: 1, kind: 'question', sender: 'K-1', task: 'K-1', question: text, options: [] }
    const rows = shipAsks([task('parts', { asks: true, ask: planner, parts: [asking] })])
    const { container } = render(
      createElement(
        BoardFixture,
        { value: testBoard({}) },
        rows.map(a => createElement(AskRow, { ...a, key: a.key, role: 'foreman' })),
      ),
    )
    const plain = 'Which repo takes retry_count, per the MR?'
    const drawn = [...container.querySelectorAll('button[data-ask]')]
    expect(drawn.map(b => b.getAttribute('title'))).toEqual([`K-1 · ${plain}`, `K-1 · pay · ${plain}`])
    expect(drawn.map(b => b.querySelector('.truncate')?.textContent)).toEqual([plain, `pay · ${plain}`])
  })
})

describe('a task lane on the Board', () => {
  const text = (n: ReactNode) => render(createElement(Fragment, null, n)).container.textContent
  const failed = row({ act: { cmd: 'merge', state: 'failed' } })

  it('ends line 1 with what asks you or failed, in its tone, and has no meta then', () => {
    const asking = lane(task('parts', { key: 'K-1', asks: true }))
    expect(text(asking.end)).toBe('asks you')
    expect(asking.meta).toBeUndefined()
    const designing = lane(task('design', { design: true }))
    expect(text(designing.end)).toBe('design')
    expect(text(lane(task('parts', { row: failed })).end)).toBe('merge failed')
  })

  it('truncates a long attention end and keeps the full text in its title', () => {
    const asking: ItemView = {
      ...part('waiting'),
      name: 'vm-notification-sender-off',
      waiting: { reason: WaitUserAction },
    }
    const l = lane(task('parts', { parts: [asking] }))
    const end = render(createElement(Fragment, null, l.end)).container.firstElementChild
    expect(end?.className).toContain('max-w-24')
    expect(end?.className).toContain('truncate')
    expect(end?.getAttribute('title')).toBe('vm-notification-sender-off · resume')
    expect(end?.textContent).toBe('vm-notification-sender-off · resume')
  })

  it('asks only on an open question', () => {
    const resumable: ItemView = { ...part('waiting'), waiting: { reason: WaitUserAction } }
    const silent = [
      task('release', { row: row({ line: 'tick Next item', hold: ['Next item #1'] }) }),
      task('done', { row: row({ can: { release: true } }) }),
      task('parts', { parts: [resumable] }),
    ]
    expect(silent.map(t => lane(t).asks)).toEqual([false, false, false])
    const asking = [task('research', { asks: true }), task('parts', { parts: [part('asking')] })]
    expect(asking.map(t => lane(t).asks)).toEqual([true, true])
  })

  it('has no end for a task that runs or is idle, and says its line as the meta unless it is the stage', () => {
    const planning = lane(task('research', { planner: true }))
    expect(planning.end).toBeUndefined()
    expect(planning.meta).toBe('Planner running')
    expect(lane(task('research')).meta).toBe('queued')
    expect(lane(task('design')).meta).toBeUndefined()
    expect(lane(task('', { row: row() })).meta).toBe('not started')
    expect(lane(task('release')).meta).toBeUndefined()
  })

  it('has no meta at the parts stage when its open parts are listed below', () => {
    const l = lane(task('parts', { parts: [part('working'), part('done')] }))
    expect(l.meta).toBeUndefined()
    expect(l.label).toBe('parts 1/2')
    expect(l.below).toBeTruthy()
  })

  it('says the step as the meta for a lone part', () => {
    const lone = { ...part('working'), route: [{ step: 'code', status: 'current' }] }
    const l = lane(task('parts', { parts: [lone] }))
    expect(l.meta).toBe('code')
    expect(l.below).toBeUndefined()
  })

  it('labels the track with the parts count only at the parts stage with parts', () => {
    expect(lane(task('parts')).label).toBeUndefined()
    expect(lane(task('release', { parts: [part('done')] })).label).toBeUndefined()
  })

  it('lists the open parts under the lane only with more than one part at the parts stage', () => {
    expect(lane(task('parts', { parts: [part('working'), part('new')] })).below).toBeTruthy()
    expect(lane(task('parts', { parts: [part('working')] })).below).toBeUndefined()
    expect(lane(task('release', { parts: [part('working'), part('new')] })).below).toBeUndefined()
  })

  it('folds Not started under its own id, with the refs of its tasks', () => {
    const groups = foremanGroups([
      task('', { key: 'K-2', row: row({ key: 'K-2' }) }),
      task('', { key: 'K-3', row: row({ key: 'K-3' }) }),
    ])
    const queued = groups.find(g => g.id === 'queued')
    expect(queued?.fold).toBe('foreman:board:queued')
    expect(queued?.refs).toEqual(['K-2', 'K-3'])
  })
})

describe('a task lane', () => {
  const withParts = (stage: string) => lane(task(stage, { parts: [part('working'), part('done')] }))

  it('grows its parts at the parts stage', () => {
    expect(withParts('parts').grow).toBeTruthy()
    expect(lane(task('parts')).grow).toBeUndefined()
  })

  it('shows the parts as a count on the parts cell at release and done, and no tree', () => {
    for (const stage of ['release', 'done']) {
      const l = withParts(stage)
      expect(l.grow).toBeUndefined()
      expect(l.badge?.('parts', 2)).toBeTruthy()
      expect(l.badge?.('release', 3)).toBeUndefined()
    }
  })

  it('has neither before the parts stage', () => {
    for (const stage of ['research', 'design']) {
      const l = withParts(stage)
      expect(l.grow).toBeUndefined()
      expect(l.badge?.('parts', 2)).toBeUndefined()
    }
  })
})
