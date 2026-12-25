import { ColMR, ColWork, WaitUserAction } from '../../api/tracker'
import { testBoard } from '../../fixtures/test-board'
import { DEMO_DIFF, KIT_EVENTS, KIT_PROPOSALS, LONG_TEXT, kitRollouts, kitRows } from './fixtures'
import { type Fixture } from '../../features/page'
import { leaderCard } from '../leader/leader'

import type { Ask, ItemView, RouteStep, Step } from '../../api/tracker'
import type { Event } from '../../api/journal'
import type { TaskItem } from '../../api/web'
import type { Board, ChatRow, PlannerAsk, SessionRow, TaskDetail, TaskRow } from '../../lib/types'
import type { TaskData } from '../task/shared'

export const KIT_TASK = 'DEMO-101'

const PART_ROUTE = ['plan', 'code', 'checks', 'review', 'draft', 'ship', 'ci', 'team-review', 'merged']

const ago = (m: number) => Math.floor(Date.now() / 1000) - m * 60

const t = (fixture: Fixture, s: string) => (fixture === 'long' ? s + ' · ' + LONG_TEXT : s)

// The route at step `at`: those before done, those in `skipped` struck; past the end, every step done.
function status(n: number, at: number) {
  if (n < at) return 'done'
  return n === at ? 'current' : 'todo'
}

const route = (at: number, skipped: string[] = []): RouteStep[] =>
  PART_ROUTE.map((step, n) => ({ step, status: skipped.includes(step) ? 'skipped' : status(n, at) }))

const ROLE: Record<string, string> = {
  plan: 'architect',
  code: 'coder',
  checks: 'patrol',
  review: 'reviewer',
  draft: 'editor',
  ship: 'patrol',
  ci: 'patrol',
}

const step = (item: number, id: number, name: string, over: Partial<Step> = {}): Step => ({
  id,
  item,
  attempt: 1,
  step: name,
  round: 1,
  role: ROLE[name] ?? name,
  model: 'sonnet',
  started: ago(60 - id * 5),
  ended: ago(57 - id * 5),
  result: 'done',
  output: {},
  ...over,
})

const PLAN = {
  cause: 'The poster client retries without a budget.',
  files: [{ path: 'client/retry.go', op: 'change' as const, change: 'Retry once within the budget.' }],
  tests: [{ name: 'TestRetryBudget', covers: 'one retry, then the error' }],
}

const SPEC = {
  name: 'pictures',
  repo: 'acme/pictures',
  branch: '',
  title: 'Retry once within the budget',
  items: ['retry once within the budget'],
  done_when: ['a second failure returns the error'],
  size: 'M',
}

const part = (id: number, name: string, title: string, over: Partial<ItemView> = {}): ItemView => ({
  id,
  created: ago(120),
  updated: ago(4),
  kind: 'part',
  category: 'friction',
  origin: 'user',
  task: KIT_TASK,
  name,
  repo: 'acme/' + name,
  branch: KIT_TASK + '-' + name,
  title,
  state: 'working',
  waiting: {},
  shape: { plan: true, review: 'sonnet', rounds: 2, design: '', land: '' },
  files: [],
  attempt: 1,
  column: ColWork,
  ...over,
})

const ask = (item: number, question: string, options: Ask['options']): Ask => ({
  id: item * 10,
  item,
  at: ago(6),
  question,
  options,
})

const SHIP = ask(311, 'The MR is drafted; ship it?', [
  { key: 'Ship', label: 'squash, push and open the MR', action: 'ship', pick: ['anna', 'bob'] },
  { key: 'Rework', label: 'rework the texts', action: 'reply' },
  { key: 'Later', label: 'wait for #N, a task key or Resume', action: 'defer' },
  { key: 'Drop', label: 'drop the part', action: 'drop' },
])

const POST = ask(310, 'Two threads have drafted replies; post them?', [
  { key: 'Post', label: 'post the replies', action: 'post' },
  { key: 'Rework', label: 'rework the fixes', action: 'reply' },
])

// A part in work, one at its ship ask, one waiting for another and a merged one; the fixture shapes them.
export function kitParts(fixture: Fixture): ItemView[] {
  if (fixture === 'empty') return []
  const failing = fixture === 'failing'
  const waiting = fixture === 'waiting'
  const long = fixture === 'long'
  const coding = part(310, long ? 'pictures-lesson-reconciliation-worker' : 'pictures', t(fixture, SPEC.title), {
    docs: { spec: long ? { ...SPEC, items: [LONG_TEXT, ...SPEC.items] } : SPEC },
    route: route(waiting ? 7 : 1),
    steps: failing
      ? [
          step(310, 1, 'plan', { output: { plan: PLAN } }),
          step(310, 2, 'code'),
          step(310, 3, 'checks', { result: 'failed', output: { report: 'go test ./client: TestRetryBudget failed' } }),
          step(310, 4, 'code', { ended: undefined, result: undefined, attempt: 1, round: 2 }),
        ]
      : [
          step(310, 1, 'plan', { output: { plan: PLAN } }),
          step(310, 2, 'code', { ended: undefined, result: undefined }),
        ],
    comments: [{ id: 1, item: 310, at: ago(30), author: 'user', body: t(fixture, 'Keep the old flag for a release.') }],
    ...(waiting && {
      state: 'asking',
      asks: [POST],
      docs: {
        spec: SPEC,
        threads: {
          threads: [
            { id: 'a', fix: true, path: 'client/retry.go', line: 12, author: 'anna', note: 'Name the budget.' },
            { id: 'b', question: true, path: 'client/retry.go', line: 30, author: 'bob', note: 'Why once?' },
          ],
        },
      },
      steps: [
        step(310, 1, 'draft', {
          output: {
            replies: [
              { thread: 'a', body: 'Named it retryBudget.' },
              { thread: 'b', body: 'One retry keeps a slow lesson from doubling the posters.', open: true, skip: true },
            ],
          },
        }),
      ],
    }),
  })
  const shipping = part(311, 'gate', t(fixture, 'Gate the split'), {
    state: failing ? 'working' : 'asking',
    route: route(failing ? 6 : 5, ['review']),
    asks: failing ? [] : [SHIP],
    column: ColMR,
    mr: 'https://git.example/acme/gate/-/merge_requests/17',
    steps: [
      step(311, 5, 'plan'),
      step(311, 6, 'code'),
      step(311, 7, 'checks'),
      step(311, 8, 'draft'),
      ...(failing
        ? [
            step(311, 9, 'ship'),
            step(311, 10, 'ci', {
              result: 'failed',
              output: {
                report: 'lint failed',
                findings: [{ severity: 'blocker', path: 'gate/args.go', line: 12, text: 'unused variable out' }],
              },
            }),
          ]
        : []),
    ],
  })
  const blocked = part(312, 'lesson', t(fixture, 'Read the budget in the lesson'), {
    state: 'waiting',
    waiting: waiting
      ? { reason: WaitUserAction, ref: 'The devkube was lost; resume when it is back.' }
      : { reason: 'dep', ref: '#310' },
    route: route(0),
  })
  const merged = part(313, 'docs', t(fixture, 'Document the retry budget'), {
    state: 'merged',
    route: route(PART_ROUTE.length),
    mr: 'https://git.example/acme/docs/-/merge_requests/8',
    closed: ago(40),
  })
  return [coding, shipping, blocked, merged]
}

const row = (key: string, summary: string, over: Partial<TaskRow> = {}): TaskRow => ({
  key,
  url: 'https://jira.example/browse/' + key,
  summary,
  status: 'In Progress',
  line: 'pictures: code · gate: ship the MR?',
  stage: 'parts',
  tone: 'work',
  planner: true,
  workers: 1,
  ctx: 42,
  repos: ['pictures', 'gate'],
  worktrees: [],
  news: [],
  can: { stop: true, card: true, 'task-chat': true },
  runs: [],
  ...over,
})

const PLANNER_ASK: PlannerAsk = {
  id: 3,
  at: ago(8),
  question: 'Tag now, or wait for the lesson?',
  options: [
    { key: 'tag', label: 'Tag now', action: '' },
    { key: 'wait', label: 'Wait for the lesson', action: '' },
  ],
}

// The task the scene draws, as the board holds it.
export function kitTaskRow(fixture: Fixture): TaskRow {
  const tree = (repo: string) => ({
    repo,
    dir: '/repos/' + repo,
    branch: KIT_TASK + '-' + repo,
    path: '/repos/' + repo + '/.claude/worktrees/' + KIT_TASK,
  })
  const base = row(KIT_TASK, t(fixture, 'Retry the poster within a budget'), {
    worktrees: fixture === 'empty' ? [] : [tree('pictures'), tree('gate')],
    events: fixture === 'empty' ? [] : [{ text: 'pictures!92 approved', ts: ago(5), fresh: true }],
    can: { stop: true, card: true, seen: true, 'task-chat': true },
  })
  switch (fixture) {
    case 'long':
      return { ...base, line: LONG_TEXT }
    case 'failing':
      return { ...base, tone: 'fail', line: 'gate: ci failed' }
    case 'waiting':
      return { ...base, tone: 'you', you: true, asks: true, line: 'question' }
    case 'empty':
      return { ...base, planner: false, workers: 0, stage: 'research', line: 'idle', repos: [], can: { start: true } }
  }
  return base
}

const CHATS: ChatRow[] = [
  { name: 'chat-12', title: 'Why does the gate split env -S twice?' },
  { name: 'chat-13', title: 'Sketch the lesson export', parked: true },
]

const session = (name: string, over: Partial<SessionRow>): SessionRow => ({
  name,
  kind: 'step',
  state: 'running',
  busy: true,
  epoch: ago(5),
  ...over,
})

// The board the task blocks draw on: DEMO-101 in work with its parts, sessions, MRs and deploys, the other tasks and
// chats of the lists; shaped by the fixture.
export function kitTaskBoard(fixture: Fixture): Board {
  const empty = fixture === 'empty'
  const failing = fixture === 'failing'
  const main = kitTaskRow(fixture)
  const { mr, release, devkube } = kitRows(fixture)
  const parts = kitParts(fixture)
  const others = [
    row('DEMO-105', t(fixture, 'Split the gate into two parts'), {
      stage: 'design',
      tone: 'you',
      you: true,
      line: 'design ready',
      planner: false,
      workers: 0,
    }),
    row('DEMO-102', t(fixture, 'Tag the lesson release'), {
      stage: 'release',
      tone: 'done',
      line: 'released',
      planner: false,
      workers: 0,
      runs: [{ service: 'lesson', stage: 'v2.0.1', prod: 'v2.0.0' }],
      change: { at: ago(20), text: 'stage deploy done', tone: 'done' },
    }),
  ]
  const failed: ChatRow = {
    name: 'chat-14',
    title: 'Rebase the lesson',
    act: { cmd: 'focus', state: 'failed', error: 'no workspace' },
  }
  const chats = failing ? [...CHATS, failed] : CHATS
  return testBoard({
    groups: empty
      ? []
      : [
          { name: 'In Progress', open: true, tasks: [main, ...others] },
          {
            name: 'To Do',
            open: true,
            tasks: [
              row('DEMO-110', t(fixture, 'Drop the old client'), {
                status: 'To Do',
                planner: false,
                workers: 0,
                stage: '',
                can: { begin: true },
              }),
            ],
          },
          {
            name: 'Backlog',
            open: false,
            tasks: [
              row('DEMO-111', 'Log the retry budget', { status: 'Backlog', planner: false, workers: 0, stage: '' }),
            ],
          },
        ],
    tasks: [{ key: KIT_TASK, summary: main.summary, stage: main.stage ?? 'parts', planner: main.planner, parts }],
    moves:
      fixture === 'waiting'
        ? [
            {
              id: PLANNER_ASK.id,
              at: PLANNER_ASK.at,
              kind: 'question',
              sender: KIT_TASK,
              task: KIT_TASK,
              text: PLANNER_ASK.question,
              options: PLANNER_ASK.options,
            },
          ]
        : [],
    sessions: empty
      ? []
      : [
          session(KIT_TASK, { kind: 'planner', task: KIT_TASK, busy: fixture !== 'waiting' }),
          session('item:310:coder:1', { task: KIT_TASK, repo: 'pictures' }),
          session('DEMO-102', { kind: 'planner', task: 'DEMO-102', busy: false }),
          session('chat-DEMO-103', { kind: 'chat', task: 'DEMO-103' }),
          session('chat-12', { kind: 'chat' }),
        ],
    chats: empty ? [] : chats,
    // No files: the viewer would read them with a fetch of its own.
    research: empty
      ? []
      : [{ slug: 'gate-split', title: t(fixture, 'How the gate splits env -S'), at: ago(300), files: [] }],
    mrs: empty ? [] : [mr, { ...mr, name: 'tools!7', url: '#tools-7', key: undefined, title: 'Bump the linter' }],
    releases: empty ? [] : [release],
    rollouts: kitRollouts(fixture),
    devkubes: empty ? [] : [{ ...devkube, waiting: [{ task: KIT_TASK, since: ago(30) }] }],
    alerts: failing ? [{ text: 'GitLab answers 502' }] : [],
    registry: {
      roles: testBoard().registry.roles,
      steps: [],
      stages: [],
      routes: [{ kind: 'part', steps: PART_ROUTE }],
      moved: {},
    },
  })
}

type EpicChild = NonNullable<TaskRow['epic']>['children'][number]

const child = (key: string, summary: string, over: Partial<EpicChild> = {}): EpicChild => ({
  key,
  url: 'https://jira.example/browse/' + key,
  summary,
  status: 'To Do',
  assignee: '',
  blocked_by: [],
  ...over,
})

const EPIC = 'DEMO-200'

// The task board as the desk shows it: a led epic with a task in every state, an epic not taken, the Jira queue, a task
// without Jira and the foreman's runs.
export function kitDeskBoard(fixture: Fixture): Board {
  const b = kitTaskBoard(fixture)
  if (fixture === 'empty') return b
  const idle = { planner: false, workers: 0, tone: 'idle' as const, line: '' }
  const ready = (key: string, summary: string) =>
    row(key, summary, { ...idle, status: 'To Do', stage: '', can: { begin: true } })
  const epic = row(EPIC, t(fixture, 'Rework the lessons'), {
    ...idle,
    epic: {
      done: 1,
      total: 6,
      children: [
        child('DEMO-105', 'Split the gate into two parts', {
          status: 'In Progress',
          mine: true,
          working: true,
          card: true,
        }),
        child('DEMO-121', 'Backfill the old lessons', { mine: true }),
        child('DEMO-122', 'Show the lesson per customer'),
        child('DEMO-123', 'Drop the old lesson table', { assignee: 'alice', blocked_by: ['DEMO-105', 'DEMO-121'] }),
        child('DEMO-124', 'Count the lessons', { assignee: 'alice' }),
        child('DEMO-115', 'Add the lesson index', { status: 'Released', mine: true, done: true }),
      ],
    },
  })
  const [progress, todo, ...groups] = b.groups
  return {
    ...b,
    groups: [
      { name: 'Epics', open: true, tasks: [epic] },
      {
        ...progress,
        tasks: [
          ...progress.tasks,
          row('NOTASK-3', t(fixture, 'Tidy the local scripts'), { url: '', no_card: true, planner: false, workers: 0 }),
        ],
      },
      {
        ...todo,
        tasks: [
          ...todo.tasks,
          ready('DEMO-121', 'Backfill the old lessons'),
          ready('DEMO-122', 'Show the lesson per customer'),
        ],
      },
      ...groups,
    ],
    open_epics: [
      { key: 'DEMO-210', summary: 'Poster limits per customer', status: 'To Do', can: { start: true } },
      {
        key: 'DEMO-211',
        summary: 'Lesson archive',
        status: 'Backlog',
        can: {},
        url: 'https://jira.example/browse/DEMO-211',
      },
    ],
    task_queue: [
      {
        key: 'DEMO-130',
        url: 'https://jira.example/browse/DEMO-130',
        summary: t(fixture, 'Raise the poster limit'),
        status: 'To Do',
        priority: 'High',
        updated: ago(7200),
        card: false,
      },
      { key: 'DEMO-131', summary: 'Log the skipped posters', status: 'Backlog', updated: ago(12000), card: false },
    ],
    areas: [
      {
        ...leaderCard(b, 'foreman'),
        runs: [
          {
            id: 31,
            area: 'foreman',
            kind: 'deep',
            started: ago(130),
            ended: ago(120),
            result: fixture === 'failing' ? 'timeout' : 'clean',
            output: { result: 'clean', report: t(fixture, 'Every task moves; none waits longer than a day.') },
            outcome: {},
          },
        ],
      },
    ],
    leaders: [
      {
        role: 'foreman',
        name: 'Foreman',
        intake: true,
        slots: 4,
        used: 2,
        busy: 1,
        cards: [],
        next: [
          { kind: 'job', name: 'stuck tasks', does: 'Looks for a task that stopped moving', at: ago(-12) },
          { kind: 'deep', name: 'deep pass', does: 'Reads its zone and reports what is off', at: ago(-90) },
        ],
      },
    ],
  }
}

const CARD = [
  '# DEMO-101 Retry the poster within a budget',
  '',
  'status: In Progress',
  '<!-- /patrol -->',
  '',
  '## Scope',
  '',
  'The poster client retries **without a budget**; a slow lesson doubles every poster.',
  '',
  '- retry once within the budget',
  '- a second failure returns the error',
  '',
  '## Design',
  '',
  'Two parts: pictures, then gate.',
].join('\n')

const NEXT: TaskItem[] = [
  { id: 1, kind: 'plain', text: 'Check the retry budget on stage', state: 'open' },
  { id: 2, kind: 'plain', text: 'Ask the lesson owners about the proto', state: 'done', closed_by: 'user' },
]

const at = ago(15)

const CALL: Partial<Record<Fixture, string>> = { empty: '', waiting: 'waiting' }

// The task's detail, its file texts, a pushed diff and its journal, shaped by the fixture.
export function kitTaskData(fixture: Fixture): TaskData {
  const empty = fixture === 'empty'
  const long = fixture === 'long'
  const waiting = fixture === 'waiting'
  const settled = empty ? 'research' : 'parts'
  const card = long
    ? CARD.replace('## Design', LONG_TEXT + '.\n\n' + (LONG_TEXT + '. ').repeat(8) + '\n\n## Design')
    : CARD
  const detail: TaskDetail = {
    key: KIT_TASK,
    card: empty ? '' : card,
    files: empty
      ? []
      : [
          { name: 'task.md', size: 900, at },
          { name: 'plan-DEMO-101.md', size: 400, at: ago(40) },
          { name: 'notes-gate.txt', size: 120, at: ago(50) },
        ],
    journal: empty
      ? []
      : [
          { at: ago(30), kind: 'comment', text: t(fixture, 'Keep the old flag for a release.') },
          { at: ago(25), kind: 'share', text: 'The plan is in plan-DEMO-101.md.', who: 'planner' },
        ],
    trees: empty
      ? []
      : [
          { dir: '/repos/pictures', branch: KIT_TASK + '-pictures', adds: 42, dels: 7 },
          { dir: '/repos/gate', branch: KIT_TASK + '-gate', adds: 12, dels: 3 },
        ],
    proposals: waiting ? [{ ...KIT_PROPOSALS[0], owner: 'task:' + KIT_TASK, author: KIT_TASK }] : [],
    stage: waiting ? 'design' : settled,
    parts: kitParts(fixture),
    design: waiting ? { parts: [SPEC], file: ['pictures'], amend: [311] } : undefined,
    planner: { steps: 3, tokens: 120_000, minutes: 14 },
    waiting: waiting ? 2 : 0,
    call: CALL[fixture] ?? 'running',
    asks: waiting ? [{ ...PLANNER_ASK }] : [],
    items: empty ? [] : NEXT,
    can_edit_items: true,
  }
  const plan = '# Plan\n\n' + t(fixture, 'Retry once within the budget') + '\n\n- `client/retry.go`: count the tries'
  const events: Event[] = empty
    ? []
    : KIT_EVENTS.map(e => ({ ...e, task: KIT_TASK, text: long ? e.text + ' · ' + LONG_TEXT : e.text }))
  return {
    detail,
    err: fixture === 'failing' ? 'GET /patrol/api/task/DEMO-101: 502 Bad Gateway' : undefined,
    files: {
      'task.md': card,
      'plan-DEMO-101.md': plan,
      'notes-gate.txt': 'gate splits env -S once\nthe hook reads it back',
    },
    diff: empty ? undefined : { ...DEMO_DIFF, pushed: 'abc1234' },
    events,
  }
}
