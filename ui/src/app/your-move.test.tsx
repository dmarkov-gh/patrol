import * as DM from '@radix-ui/react-dropdown-menu'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { BOARD_SECTIONS } from '../api/manifest'
import { ColPick, WaitUserAction } from '../api/tracker'
import { TEST_NICKS, testArea, testBoard } from '../fixtures/test-board'
import { garageAnchor, openIssueGroups, waitingMoves, yourMove } from '../lib/board'
import { normalize } from '../lib/store'
import { shipAsks, shipTasks, tasksStage } from '../features/tasks'
import { leaderName, STEWARD } from '../pages/leader/leader'
import { stateLabel, stepText } from '../pages/steward/shared'
import { PlannerQuestion } from '../pages/task/planner-ask'
import { GridSpots } from '../scene/spots'
import { dropLocks } from '../ui/held'
import { moveCount, moveGroups, YourMoveList } from './your-move'

import type * as bus from '../api/bus'
import type { State } from '../api/tracker'
import type {
  Cause,
  PocketAgent,
  PocketApproval,
  PocketArea,
  PocketAsk,
  PocketCard,
  PocketCritter,
  PocketEpic,
  PocketExtra,
  PocketHead,
  PocketOption,
  PocketPart,
  PocketProposal,
  PocketStep,
  PocketTask,
  PocketTaskGroup,
  PocketTaskRow,
  PocketWaiting,
} from '../api/web'
import type { ItemView } from '../lib/cards'
import type { Board, InstructionRow, IssueRow, Move, Proposal, TaskRow } from '../lib/types'

const runMock = vi.hoisted(() => vi.fn(() => Promise.resolve(true)))
const answerMock = vi.hoisted(() => vi.fn(() => Promise.resolve(true)))
const answerAskMock = vi.hoisted(() => vi.fn((_ask: number, _key: string, _text: string) => Promise.resolve(true)))
vi.mock('../lib/api', async orig => ({
  ...(await orig<typeof import('../lib/api')>()),
  run: runMock,
  answerTaskAsk: answerMock,
  answerAsk: answerAskMock,
}))

const now = Math.floor(Date.now() / 1000)

afterEach(() => dropLocks(''))

const hqOptions = [
  { key: 'now', label: 'Tag now', action: '' },
  { key: 'wait', label: 'Wait', action: '' },
]

const hqText = 'Tag now?\nthe lesson part is open'

// A delivery waiting for the user; an agent's action unless the test says otherwise.
const move = (over: Partial<Move>): Move => ({
  id: 1,
  at: now,
  kind: 'action',
  sender: 'keeper',
  text: 'ask',
  ...over,
})

const plannerQuestion = (task: string, id = 9) =>
  move({ id, at: now - 240, kind: 'question', sender: task, task, text: hqText, options: hqOptions })

const board = () =>
  testBoard({
    areas: [testArea('guard'), testArea('keeper', { area: { ...testArea('keeper').area, title: 'Integrity' } })],
    moves: [
      move({ id: 1, sender: 'guard', run: 7, at: now - 600, text: 'Bash(*) is allowed everywhere' }),
      move({
        id: 2,
        sender: 'keeper',
        run: 9,
        at: now - 60,
        text: 'Prune the worktrees',
        command: 'make prune',
        dir: '/repo',
      }),
    ],
  })

const row = (key: string, over: Partial<TaskRow> = {}): TaskRow =>
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  ({
    key,
    summary: key + ' summary',
    status: 'In Progress',
    line: 'working',
    tone: 'work',
    planner: false,
    ...over,
  }) as TaskRow

const part = (id: number, over: object): ItemView =>
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  ({ id, title: 'part ' + id, repo: 'group/lesson', asks: [], ...over }) as unknown as ItemView

const movesBoard = () =>
  testBoard({
    groups: [
      {
        name: 'In Progress',
        open: true,
        tasks: [row('K-1'), row('K-2'), row('K-3', { planner: true, asks: true, you: true, tone: 'you' })],
      },
      {
        name: 'Backlog',
        open: true,
        tasks: [
          row('K-4', { fresh: true, news: ['MR merged'], line: 'idle' }),
          row('K-5', { you: true, tone: 'you', line: 'idle' }),
        ],
      },
    ],
    tasks: [
      { key: 'K-1', summary: 'K-1 summary', stage: 'design', design: true, parts: [] },
      {
        key: 'K-2',
        summary: 'K-2 summary',
        stage: 'parts',
        parts: [
          part(7, { state: 'waiting', waiting: { reason: WaitUserAction, ref: 'resume the part' } }),
          part(8, {
            state: 'asking',
            asks: [{ id: 1, question: 'ship the MR?', answered: false, options: [{ action: 'ship' }] }],
          }),
        ],
      },
    ],
  })

describe('tasks in Your move', () => {
  it("lists the hero's rows in the Tasks group, then the tasks without one", () => {
    const b = movesBoard()
    const hero = shipAsks(shipTasks(b))
    const entries = moveGroups(b).find(([label]) => label === 'Tasks')?.[1] ?? []
    expect(entries.slice(0, hero.length).map(e => [e.key, e.verb])).toEqual(hero.map(a => [a.key, a.verb]))
    expect(hero.map(a => a.verb)).toEqual(['Approve', 'Resume', 'Ship', 'Answer planner'])
    expect(entries.slice(0, hero.length).map(e => e.to)).toEqual([
      '#/task/K-1',
      '#/task/K-2/part/7',
      '#/task/K-2/part/8',
      '#/task/K-3',
    ])
    expect(entries.slice(hero.length).map(e => e.key)).toEqual(['K-5'])
    expect(moveCount(moveGroups(b))).toBe(entries.length)
  })

  it('leaves out a task with MR news only', () => {
    const b = movesBoard()
    const entries = moveGroups(b).find(([label]) => label === 'Tasks')?.[1] ?? []
    expect(entries.map(e => e.key)).not.toContain('K-4')
    expect(moveCount(moveGroups(b))).toBe(entries.length)
  })

  it('offers no Start planner move, only answers, and opens no terminal', () => {
    const b = testBoard({
      groups: [
        {
          name: 'In Progress',
          open: true,
          tasks: [
            row('K-3', { planner: true, asks: true, you: true, tone: 'you' }),
            row('K-5', { planner: false, you: true, tone: 'you' }),
            row('K-6', { planner: false, asks: true, you: true, tone: 'you' }),
          ],
        },
      ],
      moves: [plannerQuestion('K-3', 9), plannerQuestion('K-6', 10)],
    })
    const entries = moveGroups(b).find(([label]) => label === 'Tasks')?.[1] ?? []
    const [answer, none, idle] = ['K-3', 'K-5', 'K-6'].map(k => entries.find(e => e.key === k + ':planner'))
    expect([answer?.verb, none, idle?.verb]).toEqual(['Answer planner', undefined, 'Answer planner'])
    expect([answer?.below, idle?.below].map(x => !!x)).toEqual([true, true])
    expect(JSON.stringify(idle?.meta)).toContain('Planner starts on your answer')
    expect(JSON.stringify(answer?.meta)).not.toContain('Planner starts on your answer')
    expect(entries.every(e => !('after' in e))).toBe(true)
  })

  it('has no planner row for a design waiting on approval without a question', () => {
    const b = testBoard({
      groups: [
        {
          name: 'In Progress',
          open: true,
          tasks: [row('K-1', { planner: true, you: true, tone: 'you', line: 'design' })],
        },
      ],
      tasks: [{ key: 'K-1', summary: 'K-1 summary', stage: 'design', design: true, parts: [] }],
    })
    expect(shipAsks(shipTasks(b)).map(a => a.key)).toEqual(['K-1:design'])
    const entries = moveGroups(b).find(([label]) => label === 'Tasks')?.[1] ?? []
    expect(entries.map(e => e.key)).toEqual(['K-1:design'])
  })

  it("asks to approve a led epic's design like a task's", () => {
    const epic = row('E-1', {
      you: true,
      tone: 'you',
      line: 'design',
      stage: 'design',
      epic: { design: true, done: 0, total: 0, children: [] },
    })
    const idle = row('E-2', { tone: 'idle', line: 'idle', epic: { done: 1, total: 3, children: [] } })
    const running = row('E-3', { planner: true, stage: 'research', epic: { done: 0, total: 0, children: [] } })
    const b = testBoard({ groups: [{ name: 'Epics', open: false, tasks: [epic, idle, running] }] })
    expect(shipTasks(b).map(t => [t.key, t.row?.key])).toEqual([['E-1', 'E-1']])
    const entries = moveGroups(b).find(([label]) => label === 'Tasks')?.[1] ?? []
    expect(entries.map(e => [e.key, e.verb])).toEqual([['E-1:design', 'Approve']])
  })

  it('answers a planner question by option without selecting the row; Write… selects it', () => {
    const b = testBoard({
      groups: [
        {
          name: 'In Progress',
          open: true,
          tasks: [row('K-3', { planner: true, asks: true, you: true, tone: 'you' })],
        },
      ],
      moves: [plannerQuestion('K-3')],
    })
    const entry = (moveGroups(b).find(([label]) => label === 'Tasks')?.[1] ?? []).find(e => e.key === 'K-3:planner')
    expect(entry?.title).toBe('Tag now?')
    expect(entry?.to).toBe('#/task/K-3#task-move')
    const picked = vi.fn()
    render(
      <div role="menuitem" tabIndex={-1} onClick={picked} onKeyDown={picked}>
        {entry?.below}
      </div>,
    )
    expect(screen.getAllByRole('button').map(x => x.textContent)).toEqual(['Tag now', 'Wait', 'Write…'])
    fireEvent.click(screen.getByRole('button', { name: 'Write…' }))
    expect(picked).toHaveBeenCalledTimes(1)
    fireEvent.click(screen.getByRole('button', { name: 'Wait' }))
    expect(answerMock).toHaveBeenCalledWith('K-3', 9, 'wait', '', [])
    expect(picked).toHaveBeenCalledTimes(1)
  })

  it('titles the planner row of a board task without an In Progress row with its question', () => {
    const b = testBoard({
      tasks: [{ key: 'K-7', summary: 'K-7 summary', stage: 'design', parts: [] }],
      moves: [plannerQuestion('K-7')],
    })
    const [item] = shipAsks(shipTasks(b))
    expect([item?.key, item?.text]).toEqual(['K-7:planner', 'Tag now?'])
  })

  it('sends an answer in the own words of the user through Send', () => {
    answerMock.mockClear()
    render(<PlannerQuestion taskKey="K-3" ask={{ id: 9, at: now, question: hqText, options: hqOptions }} />)
    fireEvent.change(screen.getByRole('textbox', { name: 'Answer planner' }), { target: { value: ' use the lesson ' } })
    fireEvent.click(screen.getByRole('button', { name: /^Send/ }))
    expect(answerMock).toHaveBeenCalledWith('K-3', 9, '', 'use the lesson', [])
  })

  it('words two running planners on the spot without repeating its label', () => {
    const b = testBoard()
    b.sessions = [
      { name: 'K-1', kind: 'planner', state: 'running', task: 'K-1' },
      { name: 'K-2', kind: 'planner', state: 'running', task: 'K-2' },
    ]
    render(<GridSpots spots={tasksStage(b, [row('K-1'), row('K-2')]).spots} />)
    expect(screen.getByTitle('2 running').textContent).toBe('· 2 running')
    expect(screen.queryByTitle(/planners/)).toBeNull()
  })

  it('keys the scene spots by the leader kinds, a planner that asks above the user act', () => {
    const b = testBoard()
    b.sessions = [
      { name: 'K-1', kind: 'planner', state: 'running', task: 'K-1' },
      { name: 'item:7:coder:1', kind: 'step', state: 'running', task: 'K-1', busy: true },
    ]
    b.devkubes = [{ context: 'kind', namespace: 'dev-k1', holder: 'K-1', worktree: '/tmp/k1', since: 1 }]
    const act = { kind: 'merge', target: 'task:K-1', at: now }
    const keys = (spots: ReturnType<typeof tasksStage>['spots']) => spots.flatMap(s => (s ? [s.key] : []))
    expect(keys(tasksStage(b, [row('K-1')], act).spots)).toEqual(['planner', 'you', 'workers', 'devkube'])
  })

  it('draws the MR events of its own tasks that are recent by now', () => {
    const b = testBoard()
    const t = 10_000
    b.mrevents = [
      { at: t - 5, task: 'K-1', kind: 'autopilot', text: 'svc!1 merged' },
      { at: t - 5, task: 'K-9', kind: 'mr', text: 'svc!9 linked' },
      { at: t - 999, task: 'K-1', kind: 'follow', text: 'old' },
    ]
    const keys = (spots: ReturnType<typeof tasksStage>['spots']) => spots.flatMap(s => (s ? [s.key] : []))
    expect(keys(tasksStage(b, [row('K-1')]).spots)).toEqual([])
    expect(keys(tasksStage(b, [row('K-1')], undefined, t).spots)).toEqual(['mrevents'])
    render(<GridSpots spots={tasksStage(b, [row('K-1')], undefined, t).spots} />)
    expect(screen.getByText(/K-1 svc!1 merged/)).toBeTruthy()
    expect(screen.queryByText(/svc!9/)).toBeNull()
    expect(screen.queryByText(/old/)).toBeNull()
  })

  it('names a task whose only move is a pending design on the stage', () => {
    const b = movesBoard()
    expect(tasksStage(b, []).line).toContain('K-1')
  })

  it('names a Garage fix row on the stage, and no job or command', () => {
    const fix: Cause = { kind: 'check', what: 'check work-net', why: 'down', fix: { kind: 'none' }, group: 'fix' }
    const b = testBoard({
      causes: [fix],
      jobs: [{ name: 'refresh', label: 'Refresh', owner: 'patrol', does: [], state: 'error', every: '5m' }],
      commands: [{ cmd: 'restart', state: 'failed', ts: now }],
    })
    const line = tasksStage(b, []).line
    expect(line).toContain('check work-net')
    expect(line).not.toContain('Refresh')
    expect(line).not.toContain('restart')
  })
})

const issueRow = (state: State): IssueRow => ({
  id: 7,
  category: 'bug',
  text: 'T7',
  source: 'user',
  age: '1h',
  at: 7,
  state: state === 'landed' ? 'landed' : 'working',
  flow: {
    id: 7,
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
  },
})

describe('issue asks in Your move', () => {
  const issueAsk = (state: State): Move =>
    move({
      id: 4,
      sender: 'steward',
      item: 7,
      item_kind: 'issue',
      item_state: state,
      bind: 'after:land',
      text: 'Run the deploy',
      command: 'make deploy',
      dir: '/repo',
    })
  const withIssueAsk = (state: State = 'landed') => ({
    ...board(),
    moves: [...board().moves, issueAsk(state)],
    steward: { ...board().steward, issues: [issueRow(state)] },
  })
  const group = (label: string) => moveGroups(withIssueAsk()).find(([name]) => name === label)?.[1] ?? []

  it('lists it in the steward group with the issue link and the bind, not under Area agents', () => {
    const entry = group(leaderName(testBoard(), STEWARD)).find(e => e.title === 'Run the deploy')
    expect(entry?.to).toBe('#/issues/issue/7')
    expect(entry?.verb).toBe('Run the command')
    const { container } = render(<>{entry?.meta}</>)
    expect(container.textContent).toContain('#7')
    expect(container.textContent).toContain('after land')
    expect(group('Area agents').map(e => e.title)).not.toContain('Run the deploy')
  })

  it('names approve, rework or wontfix on an approval row', () => {
    const b = withIssueAsk('working')
    const row = issueRow('working')
    const approvals = [{ bind: 'before:code', by: 'user', asked: 1, step: 'plan', ask: 4, open: true }]
    const issues = row.flow ? [{ ...row, flow: { ...row.flow, approvals } }] : []
    const groups = moveGroups({ ...b, steward: { ...b.steward, issues } })
    const entries = groups.find(([name]) => name === leaderName(testBoard(), STEWARD))?.[1] ?? []
    expect(entries.find(e => e.title === 'Run the deploy')?.verb).toBe('Approve, rework or wontfix')
  })

  it('shows the dir and the command in the block, with Done and Refuse, and the card holds it as plain text', () => {
    const entry = group(leaderName(testBoard(), STEWARD)).find(e => e.title === 'Run the deploy')
    expect(entry?.card?.commands).toEqual(['cd /repo && make deploy'])
    render(<>{entry?.below}</>)
    expect(screen.getByText('cd /repo && make deploy').tagName).toBe('PRE')
    expect(screen.getByRole('button', { name: 'Done' })).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Refuse' })).toBeTruthy()
  })

  it('counts it', () => {
    expect(moveCount(moveGroups(withIssueAsk()))).toBe(3)
  })

  it('lists an after:land ask an agent filed on its landed issue', () => {
    const titles = moveGroups(withIssueAsk('landed')).flatMap(([, entries]) => entries.map(e => e.title))
    expect(titles).toContain('Run the deploy')
  })
})

describe('pocket actions of each row', () => {
  const actOf = (b: Board, key: string) =>
    moveGroups(b)
      .flatMap(([, entries]) => entries)
      .find(e => e.key === key)?.card?.act
  const options = ['approve', 'reply', 'drop', 'land', 'ship', 'post'].map(action => ({
    key: action,
    label: action + ' it',
    action,
  }))
  const keysOf = (act: ReturnType<typeof actOf>) => (act?.kind === 'answer' ? act.options.map(o => o.key) : undefined)

  it.each([
    ['groom', ['approve', 'reply', 'drop'], 'Groom of #7'],
    ['mockup', ['approve', 'reply', 'drop'], 'Mockup of #7'],
    ['mockup', ['reply', 'drop'], 'Question of #7'],
    ['review', ['continue', 'accept'], 'Rounds cap of #7'],
    ['review', ['land', 'reply', 'drop'], 'Land of #7'],
  ])('gives an issue ask of the %s step with %j its act, named %s', (step, actions, lead) => {
    const issue = issueRow('asking')
    const trail = [{ id: 70, attempt: 1, step, round: 1, role: 'lead', started: 1 }]
    const asked = actions.map(action => ({ key: action, label: action, action }))
    const b = testBoard({
      steward: { issues: issue.flow ? [{ ...issue, flow: { ...issue.flow, trail } }] : [] },
      moves: [
        move({ id: 17, kind: 'question', sender: 'steward', item: 7, item_kind: 'issue', step: 70, options: asked }),
      ],
    })
    expect(actOf(b, 'issue7')).toEqual({ kind: 'issue', ask: 17, issue: 7, lead, question: 'ask' })
  })

  it('gives a planner question its options but land, ship, post and drop, and a text', () => {
    const b = testBoard({
      tasks: [{ key: 'K-7', summary: 'K-7 summary', stage: 'design', parts: [] }],
      moves: [{ ...plannerQuestion('K-7'), options: [...hqOptions, ...options] }],
    })
    const act = actOf(b, 'K-7:planner')
    const mac = 'drop it, land it, ship it, post it'
    expect(act).toMatchObject({ kind: 'answer', ask: 9, task: 'K-7', mac, question: hqText })
    expect(keysOf(act)).toEqual(['now', 'wait', 'approve', 'reply'])
  })

  it('gives a part question, a proposal and an instruction none, each with its own reason', () => {
    const b = testBoard({
      tasks: [{ key: 'K-1', summary: 'K-1 summary', stage: 'parts', parts: [part(8, { state: 'asking' })] }],
      moves: [
        move({ id: 11, kind: 'question', sender: 'foreman', item: 8, item_kind: 'part', task: 'K-1', options }),
        move({ id: 15, kind: 'proposal', ref: 'proposal:1' }),
        move({ id: 16, kind: 'instruction', ref: 'instruction:3' }),
      ],
    })
    const entries = moveGroups(b).flatMap(([, list]) => list)
    expect(entries.map(e => e.key)).toEqual(['K-1:8', 'proposal15', 'instruction3'])
    expect(entries.map(e => e.card?.act)).toEqual([undefined, undefined, undefined])
    expect(new Set(entries.map(e => e.card?.mac).filter(Boolean)).size).toBe(3)
  })

  it('gives an action Done only with no command and no bind, and an approval ask none', () => {
    const issue = issueRow('working')
    const approvals = [{ bind: 'before:code', by: 'user', asked: 1, step: 'plan', ask: 4, open: true }]
    const b = testBoard({
      steward: { issues: issue.flow ? [{ ...issue, flow: { ...issue.flow, approvals } }] : [] },
      moves: [
        move({ id: 1 }),
        move({ id: 2, command: 'make prune' }),
        move({ id: 3, item: 7, item_kind: 'issue', bind: 'after:land' }),
        move({ id: 4, item: 7, item_kind: 'issue', bind: 'before:code' }),
      ],
    })
    expect(actOf(b, 'ask1')).toMatchObject({ kind: 'ask', ask: 1, done: true })
    expect(actOf(b, 'ask2')).toMatchObject({ kind: 'ask', ask: 2, done: false })
    expect(actOf(b, 'ask3')).toMatchObject({ kind: 'ask', ask: 3, done: false })
    expect(actOf(b, 'ask4')).toBeUndefined()
  })

  it('marks a message, an unseen review and fresh news read, the news up to the last one shown', () => {
    const b = testBoard({
      groups: [
        {
          name: 'Backlog',
          open: true,
          tasks: [
            row('K-4', { you: true, fresh: true, seen_id: 12, news: ['MR merged'] }),
            row('K-5', { you: true, fresh: true, news: [] }),
          ],
        },
      ],
      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
      leaders: [
        { role: 'inspector', cards: [{ id: 9, title: 'Review', column: ColPick, extra: { unseen: true } }] },
      ] as unknown as Board['leaders'],
      moves: [move({ id: 5, kind: 'message' })],
    })
    const call = (key: string) => {
      const act = actOf(b, key)
      return act?.kind === 'read' ? act.call : undefined
    }
    expect(call('K-4')).toEqual({ cmd: 'seen', args: { task: 'K-4', upto: 12 } })
    expect(call('K-5')).toBeUndefined()
    expect(call('review9')).toEqual({ cmd: 'review-seen', args: { ids: [9] } })
    expect(call('message5')).toEqual({ cmd: 'delivery-read', args: { ids: [5] } })
  })

  it('approves a design only with its split and hash on the board', () => {
    const b = movesBoard()
    const api = {
      name: 'api',
      title: 'Add the query',
      repo: 'g/lesson',
      branch: 'api',
      items: [],
      done_when: [],
      size: 'S',
    }
    const design = { parts: [api] }
    expect(actOf(b, 'K-1:design')).toBeUndefined()
    expect(actOf({ ...b, designs: { 'K-1': design } }, 'K-1:design')).toBeUndefined()
    const whole = { ...design, hash: 'a1' }
    expect(actOf({ ...b, designs: { 'K-1': whole } }, 'K-1:design')).toEqual({
      kind: 'design',
      task: 'K-1',
      hash: 'a1',
      design: whole,
      locked: undefined,
    })
  })
})

// Cuts a value to the keys of a generated pocket type; a key the type gains or loses fails to compile.
const cut =
  <T,>(keys: { [K in keyof T]-?: 1 | ((v: unknown) => unknown) }) =>
  (v: unknown): unknown => {
    const of = new Map<string, unknown>(Object.entries(keys))
    const one = (x: unknown) =>
      Object.fromEntries(
        Object.entries(x ?? {})
          .filter(([k]) => of.has(k))
          .map(([k, f]) => {
            const deeper = of.get(k)
            return [k, typeof deeper === 'function' && f !== undefined ? deeper(f) : f]
          }),
      )
    return Array.isArray(v) ? v.map(one) : one(v)
  }

const pocketWaiting = cut<PocketWaiting>({ reason: 1, ref: 1 })
const pocketAsk = cut<PocketAsk>({
  id: 1,
  question: 1,
  options: cut<PocketOption>({ key: 1, label: 1, action: 1 }),
  answered: 1,
})
const pocketCard = cut<PocketCard>({
  ...{ id: 1, kind: 1, category: 1, origin: 1, title: 1, repo: 1, size: 1, created: 1, updated: 1, state: 1 },
  ...{ attempt: 1, column: 1, held: 1, held_for: 1, frozen: 1, slot_wait: 1, queue: 1, next_step: 1 },
  ...{ preparing: 1, move: 1, landing: 1, waiting: pocketWaiting, ask: pocketAsk },
  extra: cut<PocketExtra>({ author: 1, unseen: 1 }),
  approvals: cut<PocketApproval>({ bind: 1, by: 1, step: 1, ask: 1, open: 1, handed: 1 }),
  trail: cut<PocketStep>({ id: 1, attempt: 1, step: 1, round: 1, result: 1, started: 1, ended: 1 }),
})
const POCKET_CUTS: Record<string, (v: unknown) => unknown> = {
  leaders: cut<PocketHead>({ role: 1, name: 1, intake: 1, cards: pocketCard }),
  tasks: cut<PocketTask>({
    ...{ key: 1, summary: 1, stage: 1, asks: 1, design: 1, planner: 1 },
    parts: cut<PocketPart>({ id: 1, name: 1, repo: 1, title: 1, state: 1, waiting: pocketWaiting, asks: pocketAsk }),
  }),
  groups: cut<PocketTaskGroup>({
    ...{ name: 1, open: 1 },
    tasks: cut<PocketTaskRow>({
      ...{ key: 1, summary: 1, line: 1, stage: 1, tone: 1, planner: 1, you: 1, asks: 1, stopping: 1, chat: 1 },
      ...{ news: 1, fresh: 1, seen_id: 1, can: 1, epic: cut<PocketEpic>({ design: 1 }) },
    }),
  }),
  areas: cut<PocketArea>({
    area: cut<PocketAgent>({ agent: 1, name: 1, title: 1, critter: cut<PocketCritter>({ kind: 1, name: 1 }) }),
  }),
  proposals: cut<PocketProposal>({
    ...{ id: 1, owner: 1, author: 1, target: 1, repo: 1, branch: 1, path: 1, why: 1, state: 1, stale: 1 },
  }),
}

// The core keys the server names pocket itself (CoreSections), then the modules' ones.
const onPocket = (key: string) =>
  ['registry', 'team', 'routes', 'window', 'leaders'].includes(key) ||
  Object.entries(BOARD_SECTIONS).some(([k, s]) => k === key && s.routes.some((r: string) => r === 'pocket'))

describe('the rows of a pocket stream', () => {
  const issue = (id: number, state: State, over: object = {}) => ({
    ...issueRow(state).flow,
    ...{ id, state, title: 'issue ' + id, tree: '/t', base: 'abc', files: ['a.go'] },
    ...over,
  })
  const step = (id: number, name: string, ended?: number) => ({
    ...{ id, attempt: 1, step: name, round: 1, role: 'lead', started: now - 60, ended, session: 'item:7:lead:1' },
  })
  const options = [{ key: 'Go', label: 'Go', action: 'approve' }]
  const cards = [
    issue(1, 'asking', { trail: [step(70, 'groom', now)] }),
    issue(2, 'working', {
      trail: [step(71, 'code')],
      approvals: [{ bind: 'before:code', by: 'user', ask: 4, open: true }],
    }),
    issue(3, 'new', { trail: [step(72, 'triage')] }),
    issue(4, 'waiting', { waiting: { reason: 'dep', ref: '#2' } }),
    issue(5, 'groomed', { queue: 2 }),
    issue(6, 'working', { slot_wait: true }),
    issue(18, 'landed', { ask: { id: 90, at: now, question: 'Look at it?', options } }),
    issue(9, 'landed'),
    issue(10, 'working', { held: 'lost its lane: twice' }),
  ]
  const head = { intake: true, slots: 2, used: 1, busy: 1 }
  const review = { ...issue(20, 'working'), title: 'Review', column: ColPick, repo: 'g/lesson' }
  const full = () =>
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    testBoard({
      ...movesBoard(),
      steward: undefined,
      areas: board().areas,
      groups: [
        ...movesBoard().groups,
        {
          name: 'Epics',
          open: false,
          tasks: [row('E-1', { you: true, line: 'design', epic: { design: true, done: 0, total: 0, children: [] } })],
        },
        {
          name: 'Ready',
          open: true,
          tasks: [row('K-6', { you: true, fresh: true, seen_id: 12, news: ['MR merged'] })],
        },
      ].map(g => ({ ...g, tasks: g.tasks.map(t => Object.assign({ can: {}, news: [] }, t)) })),
      sessions: [{ name: 'item:3:lead:1', kind: 'step', state: 'running' }],
      leaders: [
        { ...head, role: 'steward', name: TEST_NICKS.steward, cards },
        {
          ...head,
          role: 'inspector',
          name: TEST_NICKS.inspector,
          cards: [{ ...review, extra: { author: 'anna', unseen: true } }],
        },
      ],
      proposals: [
        {
          id: 1,
          owner: 'issue:2',
          author: 'keeper',
          target: 'file',
          path: 'f1.yml',
          why: 'why',
          state: 'open',
          at: now,
        },
      ],
      moves: [
        plannerQuestion('K-3'),
        move({ id: 4, item: 2, item_kind: 'issue', bind: 'before:code' }),
        move({ id: 11, kind: 'question', sender: 'foreman', item: 8, item_kind: 'part', task: 'K-2', options }),
        move({ id: 12, kind: 'question', sender: 'steward', item: 1, item_kind: 'issue', step: 70, options }),
        move({ id: 14, sender: 'keeper', command: 'make prune', dir: '/repo' }),
        move({ id: 15, kind: 'proposal', ref: 'proposal:1' }),
        move({ id: 16, kind: 'message', sender: 'guard' }),
      ],
    } as unknown as Parameters<typeof testBoard>[0])
  const pocket = () =>
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    Object.fromEntries(
      Object.entries(full())
        .filter(([k]) => onPocket(k))
        .map(([k, v]) => [k, POCKET_CUTS[k]?.(v) ?? v]),
    ) as unknown as Board
  // What the phone draws of a row: the menu's own blocks stay out.
  const drawn = (b: Board) =>
    moveGroups(b).map(([label, entries]) => [label, entries.map(e => ({ ...e, below: undefined, action: undefined }))])

  it('match the full board’s, actions included, and each has an action or a reason', () => {
    const rows = drawn(normalize(pocket()))
    expect(rows).toEqual(drawn(normalize(full())))
    const mute = moveGroups(normalize(full())).flatMap(([, entries]) =>
      entries.filter(e => !e.card?.act && !e.card?.mac),
    )
    expect(mute.map(e => e.key)).toEqual([])
    const keys = rows.flatMap(([, entries]) => (Array.isArray(entries) ? entries.map(e => String(e.key)) : []))
    for (const key of ['K-1:design', 'K-2:7', 'K-2:8', 'K-3:planner', 'E-1:design', 'K-6', 'proposal1', 'review20'])
      expect(keys).toContain(key)
    for (const key of ['issue1', 'issue18', 'ask4', 'ask14', 'message16']) expect(keys).toContain(key)
  })

  it('put every other open issue in its group in the same words, a step without sessions grooming it', () => {
    const groups = (b: Board) =>
      Object.entries(openIssueGroups(b.steward.issues)).map(([k, issues]) => [
        k,
        issues.map(i => [i.id, stateLabel(i), stepText(i)]),
      ])
    const b = normalize(pocket())
    expect(groups(b)).toEqual(groups(normalize(full())))
    expect(openIssueGroups(b.steward.issues).work.map(i => i.id)).toContain(3)
    expect(b.steward.issues.filter(i => i.grooming).map(i => i.id)).toEqual([3])
  })
})

describe('proposals and instructions in Your move', () => {
  const proposal = (id: number, over: Partial<Proposal> = {}): Proposal => ({
    id,
    owner: 'patrol',
    author: 'keeper',
    target: 'file',
    path: `f${id}.yml`,
    why: 'why',
    state: 'open',
    at: now,
    current: '',
    ...over,
  })
  const instruction = (id: number, over: Partial<InstructionRow> = {}): InstructionRow => ({
    id,
    text: `rule ${id}`,
    target: 'tasks.texts',
    source: 'user',
    state: 'on',
    ...over,
  })
  const titles = (b: Board, label: string) =>
    moveGroups(b)
      .find(([l]) => l === label)?.[1]
      .map(e => e.title) ?? []

  it('shows the rows that have an open delivery, whatever their state', () => {
    const b = testBoard({
      instruction_targets: [
        { id: 'tasks.texts', title: 'Team texts', does: 'x', repos: 'optional', readers: [], reads: [] },
      ],
      proposals: [proposal(1), proposal(2, { state: 'applied' })],
      instructions: [instruction(3, { state: 'proposed' }), instruction(4, { state: 'on' })],
      moves: [
        move({ id: 5, kind: 'proposal', ref: 'proposal:1' }),
        move({ id: 6, kind: 'proposal', ref: 'proposal:2' }),
        move({ id: 7, kind: 'instruction', ref: 'instruction:3' }),
        move({ id: 8, kind: 'instruction', ref: 'instruction:4' }),
      ],
    })
    expect(titles(b, 'Files')).toEqual(['f1.yml: why', 'f2.yml: why'])
    expect(titles(b, leaderName(b, STEWARD))).toEqual(['rule 3', 'rule 4'])
    const entries = moveGroups(b).find(([l]) => l === leaderName(b, STEWARD))?.[1] ?? []
    expect(entries.every(e => e.meta.includes('Team texts'))).toBe(true)
  })

  it('offers a task with its requests, sends Start and No only with a reason', async () => {
    const held = { target: 'tasks.request', created: now, marks: [{ repo: 'group/pictures', offer: 2 }] }
    const b = testBoard({
      instructions: [instruction(4, held), instruction(5, held), instruction(6)],
      moves: [
        move({
          id: 9,
          kind: 'instruction',
          sender: 'foreman',
          text: 'One upload path',
          ref: 'offer:2',
          blocks: { facts: { why: 'one change settles both' } },
        }),
      ],
    })
    expect(titles(b, leaderName(b, STEWARD))).toEqual([])
    const entry = moveGroups(b).find(([l]) => l === 'Tasks')?.[1][0]
    expect([entry?.title, entry?.to, entry?.card?.act]).toEqual([
      'One upload path',
      '#/patrol/instructions#offer-2',
      undefined,
    ])
    runMock.mockClear()
    localStorage.clear()
    render(<>{entry?.below}</>)
    expect(screen.getByText('one change settles both')).toBeTruthy()
    expect(screen.getAllByRole('link').map(a => a.textContent)).toEqual(['#4', '#5'])
    fireEvent.click(screen.getByText('No'))
    fireEvent.click(screen.getByText('Send'))
    expect(runMock).not.toHaveBeenCalled()
    fireEvent.change(screen.getByLabelText('Why not'), { target: { value: ' not\nnow ' } })
    fireEvent.click(screen.getByText('Send'))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('request-decline', { id: 2, text: 'not now' }))
    dropLocks('')
    runMock.mockClear()
    fireEvent.click(await screen.findByText('Start'))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('request-start', { id: 2 }))
  })

  it('answers an offer of guides with Not now and no reason', async () => {
    const held = { target: 'tasks.guide', guide: true, created: now, marks: [{ repo: 'group/pictures', offer: 3 }] }
    const b = testBoard({
      instructions: [instruction(4, held), instruction(5, held)],
      moves: [
        move({
          id: 9,
          kind: 'instruction',
          sender: 'foreman',
          text: 'Two guides',
          ref: 'offer:3',
          blocks: { facts: { why: 'untaken for long' } },
        }),
      ],
    })
    const entry = moveGroups(b).find(([l]) => l === 'Tasks')?.[1][0]
    runMock.mockClear()
    localStorage.clear()
    render(<>{entry?.below}</>)
    expect(screen.queryByText('No')).toBeNull()
    expect(screen.queryByLabelText('Why not')).toBeNull()
    fireEvent.click(screen.getByText('Not now'))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('request-decline', { id: 3, text: 'not now' }))
  })

  it('starts a task from a proposed request that has a free repo', async () => {
    const b = testBoard({
      instructions: [instruction(3, { state: 'proposed', start: true }), instruction(4, { state: 'proposed' })],
      moves: [
        move({ id: 7, kind: 'instruction', ref: 'instruction:3' }),
        move({ id: 8, kind: 'instruction', ref: 'instruction:4' }),
      ],
    })
    const entries = moveGroups(b).find(([l]) => l === leaderName(b, STEWARD))?.[1] ?? []
    expect(entries.map(e => !!e.below)).toEqual([true, false])
    runMock.mockClear()
    render(<>{entries[0].below}</>)
    fireEvent.click(screen.getByText('Start task'))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('request-task', { id: 3 }))
  })

  it('leads a file row to its task or issue on a board without proposals', () => {
    const b = testBoard({
      moves: [
        move({ id: 5, kind: 'proposal', ref: 'proposal:1', task: 'K-1' }),
        move({ id: 6, kind: 'proposal', ref: 'proposal:2', item: 7, item_kind: 'issue' }),
        move({ id: 7, kind: 'proposal', ref: 'proposal:3' }),
      ],
    })
    const files = moveGroups(b).find(([l]) => l === 'Files')?.[1] ?? []
    expect(files.map(e => e.to)).toEqual(['#/task/K-1', '#/issues/issue/7', '#/patrol'])
  })

  it('hides the rows without an open delivery, whatever their state', () => {
    const b = testBoard({
      proposals: [proposal(1), proposal(2, { state: 'waiting' })],
      instructions: [instruction(3, { state: 'proposed' }), instruction(4, { state: 'off-asked' })],
    })
    expect(titles(b, 'Files')).toEqual([])
    expect(titles(b, leaderName(b, STEWARD))).toEqual([])
  })
})

describe('every delivery to the user in Your move', () => {
  const keys = (b: Board, label: string) => (moveGroups(b).find(([l]) => l === label)?.[1] ?? []).map(e => e.key)

  // A test of its own for each kind: a kind the build leaves out of the menu fails here, as #938's did on a card.
  it('makes one row of each kind in its group', () => {
    const b = testBoard({
      groups: [
        { name: 'In Progress', open: true, tasks: [row('K-1', { planner: true, asks: true, you: true, tone: 'you' })] },
      ],
      tasks: [{ key: 'K-1', summary: 'K-1 summary', stage: 'parts', parts: [part(8, { state: 'asking' })] }],
      steward: { issues: [issueRow('working')] },
      proposals: [
        {
          id: 1,
          owner: 'patrol',
          author: 'keeper',
          target: 'file',
          path: 'f1.yml',
          why: 'why',
          state: 'open',
          at: now,
          current: '',
        },
      ],
      instructions: [{ id: 3, text: 'rule 3', target: 'tasks.texts', source: 'user', state: 'proposed' }],
      moves: [
        plannerQuestion('K-1', 10),
        move({
          id: 11,
          kind: 'question',
          sender: 'foreman',
          item: 8,
          item_kind: 'part',
          task: 'K-1',
          text: 'Ship the MR?',
        }),
        move({ id: 12, kind: 'question', sender: 'steward', item: 7, item_kind: 'issue', text: 'Land it?' }),
        move({ id: 13, sender: 'steward', item: 7, item_kind: 'issue', item_state: 'working', text: 'Run the deploy' }),
        move({ id: 14, sender: 'keeper', text: 'Prune the worktrees' }),
        move({ id: 15, kind: 'proposal', ref: 'proposal:1' }),
        move({ id: 16, kind: 'instruction', ref: 'instruction:3' }),
      ],
    })
    expect(keys(b, 'Tasks')).toEqual(['K-1:planner', 'K-1:8'])
    expect(keys(b, 'Files')).toEqual(['proposal1'])
    expect(keys(b, leaderName(b, STEWARD))).toEqual(['issue7', 'ask13', 'instruction3'])
    expect(keys(b, 'Area agents')).toEqual(['ask14'])
    expect(moveCount(moveGroups(b))).toBe(7)
  })

  it('keeps every action and folds a review question into its Reviews row', () => {
    const b = testBoard({
      moves: [
        move({ id: 1, item: 7, item_kind: 'issue', item_state: 'working', bind: 'after:land' }),
        move({ id: 2, item: 7, item_kind: 'issue', item_state: 'landed', bind: 'after:land' }),
        move({ id: 3, kind: 'question', sender: 'inspector', item: 9, item_kind: 'review' }),
      ],
    })
    expect(waitingMoves(b).map(m => m.id)).toEqual([1, 2])
  })

  it('leaves the rows of MRs, deploys and reviews as they are and has no Patrol group', () => {
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    const b = testBoard({
      mrs: [{ url: 'u', name: 'g!1', tone: 'you', title: 'MR', badge: 'review', approvals: 0, threads: 0, can: {} }],
      rollouts: [
        { id: 4, status: 'choosing', tone: 'you', service: 'core', env: 'stage', ref: 'v1', checks: [], ts: now },
      ],
      jobs: [{ name: 'refresh', label: 'Refresh', state: 'error', error: 'boom' }],
      commands: [{ cmd: 'restart', state: 'failed', ts: now }],
      leaders: [
        {
          role: 'inspector',
          name: 'inspector',
          intake: true,
          slots: 1,
          used: 1,
          busy: 0,
          cards: [{ id: 9, title: 'Review', column: ColPick }],
        },
      ],
      moves: [move({ id: 3, kind: 'question', sender: 'inspector', item: 9, item_kind: 'review' })],
    } as unknown as Parameters<typeof testBoard>[0])
    const labels = moveGroups(b)
      .filter(([, entries]) => entries.length)
      .map(([label]) => label)
    expect(labels).toEqual(['MRs', 'Reviews', 'Deploys'])
    expect(yourMove(b).moves).toEqual([])
    expect(moveCount(moveGroups(b))).toBe(3)
    const verbs = moveGroups(b).flatMap(([, entries]) => entries.map(e => e.verb))
    expect(verbs).not.toContain('Check the job')
    expect(verbs).not.toContain('Check the command')
  })
})

describe('Garage rows in Your move', () => {
  const garage = (b: Board) => moveGroups(b).find(([label]) => label === 'Garage')?.[1] ?? []
  const row = (group: string, over: Partial<Cause> = {}): Cause => ({
    kind: 'job',
    what: 'Jira ' + group,
    why: 'email_cmd: no answer in 30s',
    fix: { kind: 'none' },
    group,
    ...over,
  })

  it('links a fix row to Garage without the error text', () => {
    const why = 'dial tcp: i/o timeout'
    const text = 'fix its cause, then Run check re-tests it'
    const c = row('fix', { feature: 'jira', why, verdict: { kind: 'user', source: 'rule', text } })
    const b = testBoard({ causes: [c] })
    const entries = garage(b)
    expect(entries).toHaveLength(1)
    expect(entries[0].verb).toBe('Fix in Garage')
    expect(entries[0].title).toBe(c.what)
    expect(entries[0].to.endsWith('#' + garageAnchor(c))).toBe(true)
    expect(entries[0].to).toContain('garage')
    expect(entries[0].meta).toHaveLength(2)
    expect(entries[0].meta[1]).toBe('jira')
    const { container } = render(
      <DM.Root open modal={false}>
        <DM.Trigger />
        <DM.Content>
          <YourMoveList b={b} />
        </DM.Content>
      </DM.Root>,
    )
    const shown = (container.ownerDocument.body.textContent ?? '').replace(/\s+/g, ' ')
    expect(shown).toContain('Fix in Garage')
    expect(shown).toContain(c.what)
    expect(shown).not.toContain(why)
    expect(shown).not.toContain(text)
  })

  it('skips the rows of the other groups', () => {
    const causes = ['fine', 'broken', 'issue', 'pending'].map(g => row(g))
    const b = testBoard({ causes, errors: [row('fine', { what: 'err' })] })
    expect(garage(b)).toEqual([])
  })

  it('takes a fix row of errors too', () => {
    expect(garage(testBoard({ errors: [row('fix')] }))).toHaveLength(1)
  })
})

describe('messages to the user in Your move', () => {
  const message = (id: number, over: Partial<Move> = {}) =>
    move({ id, kind: 'message', sender: 'guard', text: 'result ' + id, at: now - id, ...over })
  const group = (b: Board, label: string) => moveGroups(b).find(([l]) => l === label)?.[1] ?? []
  const menu = (b: Board) =>
    render(
      <DM.Root open modal={false}>
        <DM.Trigger />
        <DM.Content>
          <YourMoveList b={b} />
        </DM.Content>
      </DM.Root>,
    )

  it('lists an open message under its sender with Read, and counts it', () => {
    const b = board()
    b.moves = [message(5)]
    const [entry] = group(b, 'GUARD')
    expect([entry.title, entry.verb, entry.to]).toEqual(['result 5', 'Read', '#/team/guard#said-5'])
    expect(moveCount(moveGroups(b))).toBe(1)
    runMock.mockClear()
    render(<>{entry.action}</>)
    fireEvent.click(screen.getByRole('button', { name: /Read/ }))
    expect(runMock).toHaveBeenCalledWith('delivery-read', { ids: [5] })
  })

  it('links a reply from a non-area sender to its task or issue', () => {
    const b = board()
    b.moves = [
      message(5, { kind: 'reply', sender: 'K-1', task: 'K-1' }),
      message(6, { kind: 'reply', sender: 'coder', item: 7, item_kind: 'issue' }),
    ]
    expect([group(b, 'K-1')[0].to, group(b, 'coder')[0].to]).toEqual([
      '#/task/K-1#message-5',
      '#/issues/issue/7#message-6',
    ])
  })

  it('lists a reply to the user as a message with Read', () => {
    const b = board()
    b.moves = [message(7, { kind: 'reply' })]
    const [entry] = group(b, 'GUARD')
    expect([entry.title, entry.verb]).toEqual(['result 7', 'Read'])
    expect(moveCount(moveGroups(b))).toBe(1)
    runMock.mockClear()
    render(<>{entry.action}</>)
    fireEvent.click(screen.getByRole('button', { name: /Read/ }))
    expect(runMock).toHaveBeenCalledWith('delivery-read', { ids: [7] })
  })

  it('draws an ack message as its blocks with exactly one Read', () => {
    const b = board()
    b.moves = [
      message(4, {
        expects: 'ack',
        blocks: {
          text: { markdown: 'Pruned five' },
          refs: [{ kind: 'item', id: '1387' }],
          meta: { model: 'opus', files: ['a/1', 'a/2', 'a/3', 'a/4', 'a/5', 'a/6'] },
        },
      }),
    ]
    const [entry] = group(b, 'GUARD')
    expect(entry.title).toBe('Pruned five')
    menu(b)
    expect(screen.getAllByRole('button', { name: /Read/ })).toHaveLength(1)
    expect(screen.getByRole('link', { name: '#1387' })).toBeTruthy()
    expect(screen.getByText(/opus/)).toBeTruthy()
    expect(screen.getByRole('button', { name: '+6 files' })).toBeTruthy()
  })

  it('draws an issue question that expects an answer with its options and no send of a reply without text', async () => {
    const b = board()
    b.moves = [
      move({
        id: 21,
        kind: 'question',
        sender: 'steward',
        item: 7,
        item_kind: 'issue',
        text: 'Land it?',
        expects: 'answer',
        blocks: {
          question: {
            text: 'Land it?',
            options: [
              { key: 'Land', label: 'Land it' },
              { key: 'Rework', label: 'Rework it', action: 'reply' },
            ],
          },
        },
      }),
    ]
    answerAskMock.mockClear()
    menu(b)
    const rework = screen.getByRole('button', { name: /^Rework it/ })
    expect(rework.getAttribute('aria-disabled')).toBe('true')
    fireEvent.click(rework)
    expect(answerAskMock).not.toHaveBeenCalled()
    fireEvent.change(screen.getByLabelText('Answer'), { target: { value: 'rename it' } })
    fireEvent.click(rework)
    await waitFor(() => expect(answerAskMock).toHaveBeenCalledWith(21, 'Rework', 'rename it'))
  })

  it('draws a part question that expects an answer with its options, a ship one with a pick without', async () => {
    const q = (id: number, item: number, options: bus.Option[]) =>
      move({
        id,
        kind: 'question',
        sender: 'foreman',
        item,
        item_kind: 'part',
        task: 'K-1',
        text: 'Ship the MR?',
        expects: 'answer',
        blocks: { question: { text: 'Ship the MR?', options } },
      })
    const b = testBoard({
      tasks: [
        {
          key: 'K-1',
          summary: 'K-1 summary',
          stage: 'parts',
          parts: [part(8, { state: 'asking' }), part(9, { state: 'asking' })],
        },
      ],
      moves: [
        q(31, 8, [{ key: 'Rework', label: 'Rework it' }]),
        q(32, 9, [{ key: 'Ship', label: 'Ship it', pick: ['anna'] }]),
      ],
    })
    answerAskMock.mockClear()
    menu(b)
    fireEvent.click(screen.getByRole('button', { name: /^Rework it/ }))
    await waitFor(() => expect(answerAskMock).toHaveBeenCalledWith(31, 'Rework', ''))
    expect(screen.queryByRole('button', { name: /^Ship it/ })).toBeNull()
  })

  it('groups by sender, the newest first', () => {
    const b = board()
    b.moves = [message(3, { sender: 'keeper' }), message(2), message(1)]
    expect(group(b, 'GUARD').map(e => e.title)).toEqual(['result 1', 'result 2'])
    expect(group(b, 'KEEPER').map(e => e.title)).toEqual(['result 3'])
  })

  it('shows the unread count in an Inbox row to the user’s Messages tab, which the counter skips', () => {
    const b = board()
    b.moves = [message(2), message(1, { sender: 'keeper' })]
    const [entry] = group(b, 'Inbox')
    expect([entry.title, entry.to]).toEqual(['Messages · 2 unread', '#/team/user#panel-messages'])
    expect(moveCount(moveGroups(b))).toBe(2)
  })

  it('draws no Inbox row without unread messages', () => {
    const b = board()
    b.moves = []
    expect(group(b, 'Inbox')).toEqual([])
  })

  it('shows 5 of six messages and the sixth on Show more 1', () => {
    const b = board()
    b.moves = Array.from({ length: 6 }, (_, i) => message(i + 1))
    expect(moveCount(moveGroups(b))).toBe(6)
    menu(b)
    expect(screen.getAllByText(/^result /)).toHaveLength(5)
    fireEvent.click(screen.getByText('Show more 1'))
    expect(screen.getAllByText(/^result /)).toHaveLength(6)
    expect(screen.queryByText(/^Show more/)).toBeNull()
  })
})

describe('agent asks in Your move', () => {
  const entries = (b = board()) => moveGroups(b).find(([label]) => label === 'Area agents')?.[1] ?? []

  it('counts every ask, the oldest first', () => {
    expect(yourMove(board()).moves.map(m => m.id)).toEqual([1, 2])
    expect(moveCount(moveGroups(board()))).toBe(2)
  })

  it('counts nothing without asks', () => {
    expect(moveCount(moveGroups(testBoard()))).toBe(0)
  })

  it('lists them in the Area agents group with the agent and a link to its page', () => {
    expect(entries().map(e => e.title)).toEqual(['Bash(*) is allowed everywhere', 'Prune the worktrees'])
    expect(entries().map(e => e.to)).toEqual(['#/team/guard', '#/team/keeper'])
    expect(entries().map(e => e.verb)).toEqual(['Do what the agent asks', 'Run the command'])
    expect(entries().map(e => e.tone)).toEqual(['you', 'you'])
    const { container } = render(<>{entries()[1].meta}</>)
    expect(container.textContent).toContain('Integrity')
  })

  it('shows the cd and the command in a block with a Copy button', () => {
    render(<>{entries()[1].below}</>)
    expect(screen.getByText('cd /repo && make prune').tagName).toBe('PRE')
    expect(screen.getByRole('button', { name: 'Copy command' })).toBeTruthy()
  })

  it('shows no command block for an ask without a command', () => {
    const { container } = render(<>{entries()[0].below}</>)
    expect(container.querySelector('pre')).toBeNull()
    expect(screen.getByRole('textbox', { name: 'Reply to ask 1' })).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Reply…' })).toBeNull()
  })

  it('links an ask from a subscription to the Patrol page and shows its name', () => {
    const b = board()
    b.moves = [move({ id: 3, sender: 'subscription', run: 0, text: 'Issue 5 settled' })]
    const entry = entries(b)[0]
    expect(entry.to).toBe('#/patrol')
    const { container } = render(<>{entry.meta}</>)
    expect(container.textContent).toContain('subscription')
  })

  it.each([
    ['Done', 'done'],
    ['Refuse', 'refused'],
  ])('sends %s with area-ask, the id and the verdict', async (name, answer) => {
    render(<>{entries()[1].below}</>)
    fireEvent.click(screen.getByRole('button', { name }))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('area-ask', { id: 2, answer }))
  })
})
