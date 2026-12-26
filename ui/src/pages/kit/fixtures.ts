import {
  ColAuthor,
  ColCommented,
  ColMR,
  ColNew,
  ColPick,
  ColReviewing,
  ColVerdict,
  ColWork,
  LevelApprove,
  LevelComment,
  LevelReview,
} from '../../api/tracker'
import { EndTimeout, KindDeep, KindMessage, ResAnswer, ResClean } from '../../api/area'
import { blockersOf, isResult, span } from '../../lib/cards'
import { leaderCard } from '../leader/leader'
import { stepSaid } from '../steward/shared'
import { TEST_NICKS, testBoard } from '../../fixtures/test-board'
import { newest, type ReadWindow } from '../../ui/windowed-list'
import { type Fixture } from '../../features/page'

import type { Message, Run, StoredAsk } from '../../api/area'
import type { Ask, DocVersion, ItemView, Step } from '../../api/tracker'
import type * as bus from '../../api/bus'
import type { PowerUnit } from '../../api/docker'
import type { AreaReset, BanterEntry, BanterPage, ConfigView, FeedComment } from '../../api/web'
import type { Event } from '../../api/journal'
import type { DevkubeLine, DevkubeRow } from '../../lib/devkube'
import type { Flight } from '../live-spots'
import type {
  Attachment,
  Board,
  Diff,
  Finding,
  IssueRow,
  LeaderCard,
  MRRow,
  Proposal,
  ReleaseRow,
  ReviewDetail,
  RolloutRow,
  RuleRow,
  SessionRow,
  TalkRow,
  TaskCard,
  TaskRow,
} from '../../lib/types'

const LONG = 'Gate env -S arguments across the whole hook chain and report every split the gate cannot read back'

// The summary fields tracker.Summarize fills, from the view's steps, asks and docs.
export function summed<T extends Pick<ItemView, 'attempt' | 'steps' | 'asks' | 'docs'>>(v: T): T {
  const steps = v.steps ?? []
  const asks = v.asks ?? []
  const last = steps.findLast(s => s.attempt === v.attempt)?.started
  const g = v.docs?.groom
  const r = v.docs?.result
  return {
    ...v,
    trail: steps.length
      ? steps.map(({ output, session: _s, pid: _p, tree: _t, base: _b, item: _i, effort: _e, ...h }) => ({
          ...h,
          said: stepSaid(output) || undefined,
          blockers: blockersOf(output).length || undefined,
        }))
      : undefined,
    ask: asks.find(a => !a.answered),
    groom_ask: asks.findLast(a => steps.some(s => s.id === a.step && s.step === 'groom')),
    landing: asks.some(a =>
      a.options.some(
        o =>
          o.action === 'land' && (!a.answered || (o.key === a.answer_key && last !== undefined && a.answered > last)),
      ),
    ),
    cause: typeof g === 'object' && g && 'cause' in g && typeof g.cause === 'string' ? g.cause : undefined,
    result: isResult(r) ? r.lines : undefined,
  }
}

type By<T> = { rest: T; failing: T; waiting: T }

// The rows of the Rows group: one of each kind, shaped by the fixture picked in the filters.
export function kitRows(fixture: Fixture) {
  const long = fixture === 'long'
  const waiting = fixture === 'waiting'
  const failing = fixture === 'failing'
  const key = failing || waiting ? fixture : 'rest'
  const by = <T>(v: By<T>) => v[key]
  const title = long ? LONG : 'Gate env -S arguments'
  const mrTitle = long ? LONG : 'Split env -S in the gate'

  const task: TaskRow = {
    key: 'DEMO-101',
    summary: title,
    status: by({ rest: 'working', failing: 'working', waiting: 'asks you' }),
    line: by({ rest: 'code', failing: 'checks failed', waiting: 'question' }),
    tone: by({ rest: 'work', failing: 'fail', waiting: 'you' }),
    planner: true,
    you: waiting,
    asks: waiting,
    workers: 2,
    ctx: 42,
    repos: ['pictures', 'gate'],
    worktrees: [],
    news: waiting ? ['plan ready for approval'] : [],
    can: { stop: true, card: true },
    runs: [],
  }
  const mr: MRRow = {
    name: 'pictures!92',
    url: '#',
    title: mrTitle,
    key: 'DEMO-101',
    badge: by({ rest: 'approved', failing: 'CI failed', waiting: '2 threads' }),
    tone: by({ rest: 'done', failing: 'fail', waiting: 'you' }),
    sha: 'abc1234',
    approvals: failing ? 0 : 1,
    threads: waiting ? 2 : 0,
    behind: failing ? 3 : 0,
    draft: false,
    can: { rebase: failing, merge: key === 'rest' },
  }
  const release: ReleaseRow = {
    name: 'pictures',
    url: '#',
    title: mrTitle,
    key: 'DEMO-101',
    tag: 'v1.4.2',
    pipeline: 'success',
    stage: failing ? 'failed' : 'success',
    prod: by({ rest: 'running', failing: '', waiting: 'manual' }),
    tone: by({ rest: 'work', failing: 'fail', waiting: 'you' }),
    can: { prod: waiting },
  }
  const since = Math.floor(Date.now() / 1000) - 7200
  const devkube: DevkubeRow = {
    context: 'kind-dev',
    namespace: long ? 'lesson-reconciliation-sandbox-eu-central' : 'pictures',
    holder: 'DEMO-102',
    worktree: '/repos/pictures/.claude/worktrees/DEMO-102',
    repo: 'pictures',
    since,
    stale: failing ? 'planner ended' : undefined,
    chat: waiting ? true : undefined,
    waiting: [
      { task: 'DEMO-105', since: since + 3600 },
      { task: 'DEMO-101', since: since + 4800 },
    ],
  }
  const devkubeLine: DevkubeLine = {
    ns: devkube.namespace,
    repo: 'pictures',
    holder: waiting ? 'DEMO-102' : 'DEMO-101',
    since,
    place: waiting ? 2 : 0,
  }
  return { task, mr, release, devkube, devkubeLine }
}

// The boards of the unit rows: both autos on, both off, no reading yet and no unit configured.
export function kitUnits(fixture: Fixture) {
  const now = Math.floor(Date.now() / 1000)
  const failing = fixture === 'failing'
  const docker: PowerUnit = failing
    ? {
        name: 'docker',
        on: true,
        managed: true,
        needs: ['DEMO-101'],
        idle: 1800,
        verb: 'start',
        retry_at: now + 240,
        error: 'start docker: exit 1',
      }
    : { name: 'docker', on: true, managed: true, needs: ['DEMO-101', 'kind'], idle: 1800, containers: 3 }
  const kind: PowerUnit = failing
    ? { name: 'kind', on: true, cluster: 'dev', managed: true, idle: 600 }
    : {
        name: 'kind',
        on: true,
        cluster: 'dev',
        managed: true,
        needs: ['devkube pictures'],
        idle: 600,
        nodes_up: 1,
        nodes: 2,
      }
  const gauge: PowerUnit = {
    name: 'gauge',
    on: true,
    by: 'user',
    at: now - 600,
    managed: false,
    switch: true,
  }
  const unset = (name: string): PowerUnit => ({ name, on: false, managed: false })
  const off = (u: PowerUnit): PowerUnit => ({ ...u, on: false })
  const features = [
    { name: 'docker', live: true, ready: !failing, holder: failing ? 'docker' : undefined },
    { name: 'kind', live: true, ready: false, holder: failing ? 'docker' : 'kind' },
    { name: 'gauge', live: true, ready: true },
  ]
  return {
    on: { jobs: [], features, power: { units: [docker, kind, gauge] } },
    off: { jobs: [], features, power: { units: [off({ ...docker, error: undefined }), off(kind), off(gauge)] } },
    failed: {
      jobs: [],
      features,
      power: {
        units: [docker, kind, { ...gauge, error: 'gauge answered 429; turn the switch off and on to read again' }],
      },
    },
    blank: { jobs: [], features, power: undefined },
    unset: { jobs: [], features, power: { units: [unset('docker'), unset('kind')] } },
  } satisfies Record<string, Pick<Board, 'jobs' | 'power' | 'features'>>
}

// A running step, a refused call and a kind the page has not met.
const AGO = Math.floor(Date.now() / 1000) - 120
export const KIT_EVENTS: Event[] = [
  { seq: 3, at: AGO, kind: 'step.started', actor: 'steward', item: 94, text: 'code' },
  {
    seq: 2,
    at: AGO - 60,
    kind: 'call.denied',
    actor: 'DEMO-101:pictures',
    task: 'DEMO-101',
    text: 'git push origin',
    payload: { reason: 'history is written by patrol' },
  },
  { seq: 1, at: AGO - 120, kind: 'future.thing.failed', actor: 'patrol', text: 'a kind the page has not met' },
]

const proposed = (id: number, over: Partial<Proposal>): Proposal => ({
  id,
  owner: 'issue:94',
  author: 'item:94:coder:2',
  target: 'lane',
  path: 'retry.go',
  why: 'the retry helper is shared',
  state: 'waiting',
  at: AGO,
  current: '',
  ...over,
})

export const KIT_PROPOSALS: Proposal[] = [
  proposed(1, {}),
  proposed(2, { target: 'file', path: '/w/patrol/config.yml', why: 'set the retry budget' }),
  proposed(3, { target: 'file', path: '~/.claude/settings.json', why: 'allow the retry tests', state: 'open' }),
  proposed(4, { target: 'local', path: 'claude/CLAUDE.md', why: 'name the site team', state: 'applied' }),
]

const SVG =
  '<svg xmlns="http://www.w3.org/2000/svg" width="320" height="200"><rect width="320" height="200" fill="#5b6cff"/><circle cx="160" cy="100" r="48" fill="#fff"/></svg>'

// An image, a document and a document still sending.
export const DEMO_ATTACHMENTS: Attachment[] = [
  { kind: 'image', url: 'data:image/svg+xml,' + encodeURIComponent(SVG), name: 'screenshot.svg' },
  { kind: 'doc', url: 'data:text/markdown,' + encodeURIComponent('# Notes\n\nSplit env -S.'), name: 'notes.md' },
  { kind: 'doc', url: '', name: 'report.md', local: true },
]

const shot = (caption: string, fill: string, width: number): Attachment => {
  const height = width < 600 ? width * 2 : width / 2
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="${width}" height="${height}"><rect width="100%" height="100%" fill="${fill}"/><text x="24" y="48" font-size="32" fill="#fff">${caption} · ${width}</text></svg>`
  return {
    kind: 'image',
    url: 'data:image/svg+xml,' + encodeURIComponent(svg),
    name: `${caption} · issues-${width}.svg`,
    caption,
    view: 'issues',
    width,
    row: 1,
  }
}

// One view's shots at two widths.
export const DEMO_SHOTS: Attachment[] = [1280, 390].flatMap(width => [
  shot('Before', '#5a5f73', width),
  shot('Variant A', '#3d4a8f', width),
  shot('Variant B', '#3f6b4a', width),
])

const PATCH = [
  'diff --git a/gate/args.go b/gate/args.go',
  'index 1a2b3c4..5d6e7f8 100644',
  '--- a/gate/args.go',
  '+++ b/gate/args.go',
  '@@ -10,5 +10,6 @@ func split(env string) []string {',
  '     parts := strings.Fields(env)',
  '-    return parts',
  '+    out := parts[:0]',
  '+    return out',
  ' }',
  ' ',
  'diff --git a/gate/args_test.go b/gate/args_test.go',
  'new file mode 100644',
  'index 0000000..9f8e7d6',
  '--- /dev/null',
  '+++ b/gate/args_test.go',
  '@@ -0,0 +1,3 @@',
  '+package gate',
  '+',
  '+func TestSplit(t *testing.T) {}',
  '',
].join('\n')

export const DEMO_DIFF: Diff = {
  repo: 'gate',
  branch: 'demo-101-split-env',
  base: 'main',
  scope: 'branch',
  commits: [{ sha: 'abc1234', author: 'steward', at: AGO, subject: 'Split env -S in the gate' }],
  dirty: false,
  untracked: [],
  patch: PATCH,
}

export const KIT_CONFIG: ConfigView = {
  file: '/w/patrol/config.yml',
  routes: [
    { sessions: 'planner, chat', profile: 'work', dir: '' },
    { sessions: 'item:*', profile: 'worker', dir: '~/.claude-seconder' },
  ],
  sections: [
    {
      name: 'kube',
      rows: [
        { key: 'contexts.stage', value: 'stage-ctx', set: true, builtin: 'kind-patrol' },
        { key: 'timeout', value: '30s', set: false },
      ],
    },
    { name: 'network', rows: [{ key: 'hosts', value: '[]', set: false }] },
  ],
}

// Nothing set in the file: the `set` view shows its empty state.
export const KIT_CONFIG_EMPTY: ConfigView = { ...KIT_CONFIG, routes: [], sections: [] }

// A command with the directory it runs from, long enough to wrap.
export const DEMO_COMMAND = {
  command: 'scripts/patrol worktree prune --apply --repo group/pictures --older-than 14d --keep-dirty',
  dir: '/Users/demo/projects/repos/pictures-worktrees/DEMO-1234-a-long-branch-name/app/internal/store',
}

// A message holding every block type; its meta lists six files, so the footer shows one +6 files chip.
export const DEMO_BLOCKS: bus.Blocks = {
  text: { markdown: 'Pruned **five** worktrees of purged tasks; the lesson one still holds a branch.' },
  refs: [
    { kind: 'item', id: '1387' },
    { kind: 'task', id: 'DEMO-101' },
  ],
  facts: { pruned: '5', kept: '1' },
  commands: [DEMO_COMMAND],
  meta: {
    at: Math.floor(Date.now() / 1000) - 3420,
    model: 'opus',
    tokens: 41000,
    minutes: 12,
    branch: 'steward-i1387-draw-message-blocks-with-one-component',
    files: ['app/a.go', 'app/b.go', 'app/c.go', 'app/d.go', 'ui/e.tsx', 'ui/f.tsx'],
  },
}

export const DEMO_QUESTION: bus.QuestionBlock = {
  text: 'Tag the pictures service for prod now, or wait for the lesson part?',
  free: true,
  options: [
    { key: 'now', label: 'Tag now' },
    { key: 'wait', label: 'Wait for the lesson' },
    { key: 'other', label: 'Something else', action: 'reply' },
  ],
}

// An agent's open ask with a command, and one that asks for nothing to run.
export const DEMO_ASK: StoredAsk = {
  id: 7,
  agent: 'keeper',
  run: 31,
  at: Math.floor(Date.now() / 1000) - 1500,
  text: 'Five worktrees of purged tasks wait in REPOS; prune the clean ones.',
  ...DEMO_COMMAND,
  state: 'open',
  answer: '',
  answered_at: 0,
}

export const DEMO_ASK_TEXT: StoredAsk = {
  ...DEMO_ASK,
  id: 8,
  text: 'Decide whether the nightly job may keep its retry budget at 5.',
  command: '',
  dir: '',
}

export const DEMO_ISSUE_ASK: StoredAsk = {
  ...DEMO_ASK,
  id: 9,
  agent: 'steward',
  item: 94,
  bind: 'before:code',
  text: 'Run the migration on stage before the code starts.',
}

export const DEMO_ISSUE_ASK_LAND: StoredAsk = {
  ...DEMO_ISSUE_ASK,
  id: 10,
  bind: 'after:land',
  text: 'Check the landed change on stage.',
}

export const DEMO_APPROVAL_ASK: StoredAsk = {
  ...DEMO_ISSUE_ASK,
  id: 13,
  text: 'Approve the plan of #94 before its code: approve, rework with what to change, or wontfix with why.',
  command: '',
  dir: '',
}

// Asks about how the page looks: its URL with one command-less ask, and its shots.
export const DEMO_ASK_URL: StoredAsk = {
  ...DEMO_ASK_TEXT,
  id: 11,
  text: 'Does the pipeline row read at 430px?',
  url: 'http://localhost:5173/?mode=sidebar#/patrol/feature/page/ui-kit/components/controls/very/long/route/of/the/step',
}

export const DEMO_ASK_SHOTS: StoredAsk = { ...DEMO_ASK_URL, id: 12, url: undefined, shots: 3 }

export const DEMO_ASK_DECISION: StoredAsk = {
  ...DEMO_ASK_TEXT,
  id: 14,
  agent: 'designer',
  text: 'The Board groups issues by state now. Which grouping stays?',
  url: 'http://localhost:5173/#/patrol/issues',
  options: [
    { key: 'state', label: 'By state' },
    { key: 'level', label: 'By level' },
    {
      key: 'both',
      label:
        'By state, with a switch in the head row that groups the same rows by level and keeps the choice across visits',
    },
  ],
  pick: 'state',
}

// Inline pictures for the shots of DEMO_ASK_SHOTS: the kit reads no stored files.
export const demoShotUrl = (_id: number, n: number) =>
  'data:image/svg+xml,' +
  encodeURIComponent(
    `<svg xmlns="http://www.w3.org/2000/svg" width="320" height="180"><rect width="320" height="180" fill="#27272a"/>` +
      `<rect x="16" y="16" width="288" height="28" rx="6" fill="#3f3f46"/><rect x="16" y="60" width="200" height="12" rx="4" fill="#52525b"/>` +
      `<rect x="16" y="82" width="${120 + n * 40}" height="12" rx="4" fill="#52525b"/></svg>`,
  )

export const LONG_TEXT = LONG

const ago = (m: number) => Math.floor(Date.now() / 1000) - m * 60

// The steward's stages the leader blocks draw; the live board's registry names them.
export const KIT_STAGES = ['plan', 'code', 'checks', 'review', 'land']

const SHAPE: ItemView['shape'] = { plan: true, review: 'sonnet', rounds: 2, design: '', land: '' }

const item = (id: number, kind: ItemView['kind'], title: string, over: Partial<ItemView> = {}): ItemView =>
  summed({
    id,
    created: ago(90),
    updated: ago(5),
    kind,
    category: 'friction',
    origin: 'user',
    title,
    state: 'working',
    waiting: {},
    shape: SHAPE,
    files: [],
    attempt: 1,
    steps: [],
    ...over,
  })

const ROLE: Record<string, string> = { plan: 'architect', code: 'coder', checks: 'patrol', review: 'reviewer' }

const step = (item: number, id: number, name: string, over: Partial<Step> = {}): Step => ({
  id,
  item,
  attempt: 1,
  step: name,
  round: 1,
  role: ROLE[name] ?? name,
  model: 'sonnet',
  started: ago(40 - id * 5),
  ended: ago(36 - id * 5),
  result: 'done',
  output: {},
  ...over,
})

const running = (item: number, id: number, name: string) =>
  step(item, id, name, { ended: undefined, result: undefined })

// A final ask as the runner writes it: its fixed phrases between zero-width marks, the agent's text plain.
const LEAD = String.fromCharCode(0x2064)
const LABEL = String.fromCharCode(0x2063)
const ASK_TEXT = [
  `${LEAD}The scope names two repos; which one goes first?${LEAD}`,
  `${LABEL}The last step reports:${LABEL}`,
  'The plan touches both:\n\n- `gate`: split `env -S` ([#405](#/issues/issue/405))\n- `pictures`: retry on a stale rate',
  '## Check\n\n```sh\nscripts/patrol make check\n```',
  `${LABEL}Land merges it into main, Rework sends it back with your comment, Drop discards it.${LABEL}`,
].join('\n\n')

const question = (id: number, text: string): Ask => ({
  id,
  item: id,
  at: ago(12),
  question: text,
  options: [
    { key: 'a', label: 'gate first', action: '' },
    { key: 'b', label: 'pictures first', action: '' },
  ],
})

const STATE: Record<IssueRow['state'], ItemView['state']> = {
  new: 'new',
  open: 'groomed',
  working: 'working',
  asking: 'asking',
  landed: 'landed',
  done: 'done',
  wontfix: 'wontfix',
  split: 'done',
  merged: 'merged',
}

const issue = (
  id: number,
  text: string,
  state: IssueRow['state'],
  flow: Partial<ItemView> = {},
  over: Partial<IssueRow> = {},
): IssueRow => ({
  id,
  category: 'friction',
  text,
  source: 'user',
  age: '1h',
  at: ago(60),
  state,
  flow: item(id, 'issue', text, { state: STATE[state], banter: 2, ...flow }),
  ...over,
})

// A reviewed issue whose preview patrol builds before the design step.
export const kitPreparingIssue = () =>
  issue(
    427,
    'Keep room for the mini strip',
    'working',
    {
      preparing: 'design',
      wait: 'builds the preview before the design step',
      steps: [
        step(427, 1, 'plan'),
        step(427, 2, 'code'),
        step(427, 3, 'checks', { result: 'passed' }),
        step(427, 4, 'review', { result: 'clean' }),
      ],
    },
    { stage: 'design' },
  )

// The steward's issues: in work, asking, new and landed; the fixture adds stuck, waiting and failed ones.
export function kitIssues(fixture: Fixture): IssueRow[] {
  if (fixture === 'empty') return []
  const t = (s: string) => (fixture === 'long' ? s + ' · ' + LONG : s)
  const ask = (id: number, text: string, approvals?: ItemView['approvals']) =>
    issue(
      id,
      t(text),
      'asking',
      { waiting: { reason: 'plan: two repos named' }, approvals },
      {
        stage: 'plan',
        ask: question(id, t(ASK_TEXT)),
      },
    )
  const working = issue(
    405,
    t('Split env -S in the gate'),
    'working',
    {
      next_step: 'code',
      steps: [step(405, 1, 'plan'), running(405, 2, 'code')],
      approvals: [
        { bind: 'after:groom', by: 'guard', asked: 4051, step: 'groom', ask: 301, answer: 'approve' },
        { bind: 'before:plan', by: 'guard', asked: 4051, step: 'groom', ask: 302, answer: 'rework' },
        { bind: 'before:code', by: 'guard', asked: 4051, step: 'plan', ask: 303, open: true },
        { bind: 'before:review', by: 'user' },
      ],
    },
    { stage: 'code' },
  )
  const asked: ItemView['approvals'] = [
    { bind: 'after:groom', by: 'guard', asked: 4061, step: 'groom', ask: 304 },
    { bind: 'before:code', by: 'user', asked: 4061, step: 'plan', ask: 305, open: true },
    { bind: 'before:review', by: 'guard' },
  ]
  const fresh = issue(407, t('Keep the rollout row after a retry'), 'new')
  const landed = issue(
    401,
    t('Show the deploy checks on the part card'),
    'done',
    {
      closed: ago(30),
      approvals: [
        { bind: 'before:plan', by: 'guard', asked: 4011, step: 'groom', ask: 306, answer: 'approve' },
        { bind: 'before:code', by: 'user', asked: 4011, step: 'plan', ask: 307, answer: 'wontfix' },
        { bind: 'before:checks', by: 'guard', asked: 4011, step: 'code', ask: 308, answer: 'rework' },
        { bind: 'before:review', by: 'guard', asked: 4011, step: 'code', ask: 309 },
        { bind: 'before:design', by: 'user' },
      ],
    },
    {
      closed: '30m',
      closed_at: ago(30),
      note: 'abc1234def5678',
      result: 'Show the deploy checks on the part card',
      result_plain: t('- the part card lists each check with its mark') + '\n- a failed check reads in red',
    },
  )
  switch (fixture) {
    case 'failing':
      return [
        issue(
          405,
          t('Split env -S in the gate'),
          'working',
          {
            steps: [
              step(405, 1, 'plan'),
              step(405, 2, 'code'),
              step(405, 3, 'checks', { result: 'failed' }),
              running(405, 4, 'code'),
            ],
          },
          { stage: 'code' },
        ),
        issue(
          408,
          t('Retry the flaky lint'),
          'working',
          {
            held: 'checks failed three times',
            steps: [step(408, 1, 'plan'), step(408, 2, 'checks', { result: 'failed' })],
          },
          { stage: 'checks' },
        ),
        issue(
          409,
          t('Show the queue on the act line'),
          'working',
          { state: 'waiting', waiting: { reason: 'dep', ref: '#405' }, wait: 'waits for #405 to land' },
          { stage: 'plan' },
        ),
        landed,
      ]
    case 'waiting':
      return [
        working,
        ask(406, 'Name the waiting task in the act line', asked),
        ask(410, 'Split the deploy checks by env'),
        ask(411, 'Mark a stale devkube'),
        ask(412, 'Group the MR events by task'),
        ask(413, 'Keep the pick after a reload'),
        fresh,
      ]
  }
  return [working, ask(406, 'Name the waiting task in the act line', asked), fresh, landed]
}

type AskKind = 'triage' | 'groom' | 'mockup' | 'mockup-only' | 'cap' | 'wontfix' | 'land'

const DROP = { key: 'Drop', label: 'Close the issue without a fix', action: 'drop' }
const MOCKUP = [
  { key: 'Approve', label: 'Approve the mockup and write the code', action: 'approve' },
  { key: 'Rework', label: 'Redraw the mockup as the reply box says', action: 'reply' },
  DROP,
]

// The options app/internal/flow/state.go gives each ask; land's are finalOptions without the switch.
const ASK_OPTIONS: Record<AskKind, Ask['options']> = {
  triage: [{ key: 'Answer', label: "Reply: the reply box goes back to the issue's triage", action: 'reply' }, DROP],
  groom: [
    { key: 'Go', label: 'Do it as the groom proposes', action: 'approve' },
    {
      key: 'Rework',
      label: 'Rework the card: the reply box holds your answers, a question or the changes',
      action: 'reply',
    },
    DROP,
  ],
  mockup: MOCKUP,
  'mockup-only': [{ ...MOCKUP[0], label: 'Approve the mockup and close the issue' }, ...MOCKUP.slice(1)],
  cap: [
    { key: 'Continue', label: 'Go on with the rounds: the count starts anew', action: 'continue' },
    {
      key: 'Skip to Land',
      label: 'Stop review and design: the findings go to a new issue, you tap Land, then the full checks run',
      action: 'accept',
    },
  ],
  wontfix: [
    { key: 'Close', label: 'Close it: there is nothing to fix', action: 'drop' },
    { key: 'Plan', label: 'Plan it anyway: the reply box says what to do', action: 'reply' },
  ],
  land: [
    { key: 'Land', label: 'Land the change as it is', action: 'land' },
    { key: 'Rework', label: 'Send it back to the coder: the reply box is the new brief', action: 'reply' },
    DROP,
  ],
}

const ASK_STEP: Record<AskKind, string> = {
  triage: 'triage',
  groom: 'groom',
  mockup: 'design',
  'mockup-only': 'design',
  cap: 'review',
  wontfix: 'plan',
  land: 'review',
}

const ASK_TEXT_OF: Record<AskKind, [string, string]> = {
  triage: ['Show the queue on the act line', 'Triage declined the comment: it reads as a question, not a change.'],
  groom: ['Split the deploy checks by env', 'The groom proposes one repo and size M; go?'],
  mockup: ['Draw the rollout row as a card', 'The mockup is ready.'],
  'mockup-only': ['Sketch the Power widget', 'The mockup is ready; the issue asks for the mockup alone.'],
  cap: ['Keep the pick after a reload', 'Review ran two rounds and still has findings.'],
  wontfix: ['Mark a stale devkube', 'The plan finds nothing to fix: the devkube is already marked.'],
  land: ['Hold new work while patrol reloads', 'This change needs your decision.'],
}

// An issue asking the user at one kind of ask, its ask bound to the step that raised it; land takes the reload switch.
export function kitAskIssue(id: number, kind: AskKind, reload?: 'off' | 'on' | 'required'): IssueRow {
  const name = ASK_STEP[kind]
  const raised = step(id, id * 10, name, { started: ago(20), ended: ago(15) })
  const switched = { key: 'Land and reload', label: 'Reload patrol right after the land', action: 'land', switch: true }
  const options = ASK_OPTIONS[kind].flatMap(o =>
    kind === 'land' && reload && o.key === 'Land'
      ? [o, { ...switched, on: reload !== 'off', required: reload === 'required' }]
      : [o],
  )
  const [title, text] = ASK_TEXT_OF[kind]
  return issue(
    id,
    title,
    'asking',
    { waiting: { reason: name + ': needs your tap' }, steps: [raised] },
    { stage: kind === 'land' ? 'land' : name, ask: { ...question(id, text), step: raised.id, options } },
  )
}

// The parts of the foreman's tasks, one in work and one at its MR.
const PARTS: ItemView[] = [
  item(310, 'part', 'Retry once within the budget', {
    task: 'DEMO-101',
    name: 'pictures',
    repo: 'acme/pictures',
    column: ColMR,
    mr: 'https://git.example/acme/pictures/-/merge_requests/92',
  }),
  item(311, 'part', 'Gate the split', { task: 'DEMO-101', name: 'gate', repo: 'acme/gate', column: ColWork }),
]

export function kitTasks(fixture: Fixture): TaskCard[] {
  if (fixture === 'empty') return []
  const t = (s: string) => (fixture === 'long' ? s + ' · ' + LONG : s)
  return [
    { key: 'DEMO-101', summary: t('Gate env -S arguments'), stage: 'parts', planner: false, parts: PARTS },
    {
      key: 'DEMO-105',
      summary: t('Split the gate into two parts'),
      stage: 'design',
      design: fixture === 'waiting',
      planner: fixture !== 'waiting',
      parts: [],
    },
  ]
}

const review = (id: number, title: string, column: string, over: Partial<ItemView> = {}): ItemView =>
  item(id, 'review', title, {
    origin: 'mr',
    category: 'bug',
    repo: 'acme/core',
    mr: `https://git.example/acme/core/-/merge_requests/${id - 500}`,
    column,
    extra: { author: 'anna' },
    ...over,
  })

const PICK: Ask['options'] = [
  { key: 'Post', label: 'Post the picked findings as comments on the MR', action: 'post' },
  { key: 'Again', label: 'Review it again: the reply box says what to look at', action: 'reply' },
  { key: 'Done', label: 'Post nothing; go to the verdict', action: 'drop' },
]

// Review 520's open pick with the options of app/internal/flow/review.go; without Again, Post nothing stands alone.
const pickAsk = (again: boolean): Ask => ({
  id: 5200,
  item: 520,
  at: ago(10),
  question:
    'Needs work: the retry loop can drop a poster.\n\nThe change batches lesson writes, and one blocker and two shoulds stand. ' +
    'The batch commits before the retry budget is checked.\nA failed batch leaves its entries half written.',
  options: again ? PICK : PICK.filter(o => o.key !== 'Again'),
})

// The inspector's reviews, one per column; rule-acted ones too.
export function kitReviews(fixture: Fixture): ItemView[] {
  if (fixture === 'empty') return []
  const t = (s: string) => (fixture === 'long' ? s + ' · ' + LONG : s)
  const failing = fixture === 'failing'
  return [
    review(520, t('Add the lesson export'), ColPick, {
      state: 'asking',
      asks: [pickAsk(true)],
      findings: { blocker: 1, should: 2, nit: 1 },
      extra: { author: 'anna', pipeline: failing ? 'failed' : 'success' },
    }),
    review(521, t('Bump the client'), ColReviewing, { extra: { author: 'bob', pipeline: 'running' } }),
    review(522, t('Rename the poster states'), ColNew, { state: 'new', extra: { author: 'anna', draft: true } }),
    review(523, t('Log the retry budget'), ColCommented, {
      state: 'waiting',
      extra: { author: 'bob', commented: true, unseen: true },
    }),
    review(524, t('Drop the old client'), ColAuthor, { state: 'waiting', extra: { author: 'carol' } }),
    review(525, t('Fix a typo in the docs'), ColVerdict, {
      state: 'done',
      closed: ago(20),
      extra: { author: 'anna', auto: true, unseen: true },
    }),
    review(526, t('Tidy the lesson tests'), ColVerdict, {
      state: 'done',
      closed: ago(90),
      extra: { author: 'bob' },
    }),
  ]
}

const finding = (n: number, severity: string, text: string, over: Partial<Finding> = {}): Finding => ({
  n,
  severity,
  path: 'gate/args.go',
  line: 10 + n,
  text,
  comment: '',
  status: 'open',
  posted: false,
  ...over,
})

// A review's findings: one of each severity, a dropped and a posted one.
export function kitFindings(fixture: Fixture): Finding[] {
  if (fixture === 'empty' || fixture === 'loading') return []
  const t = (s: string) => (fixture === 'long' ? s + ' ' + LONG + '.' : s)
  return [
    finding(1, 'blocker', t('The split loses a quoted argument.'), { confidence: 95, verified: true, picked: true }),
    finding(2, 'should', t('Log the refused call.'), { picked: true }),
    finding(3, 'question', t('Why parse twice?')),
    finding(4, 'nit', t('Name the helper after what it returns.')),
    finding(5, 'should', t('Test the empty string.'), { status: 'dropped' }),
    finding(6, 'should', t('Keep the old flag.'), { posted: true }),
  ]
}

// The inspector's rules; failing has one naming a developer the config lacks.
export function kitRules(fixture: Fixture): RuleRow[] {
  if (fixture === 'empty') return []
  const long = fixture === 'long'
  return [
    { id: 1, authors: ['anna'], repos: [], level: LevelReview, created: ago(600), matched: 4 },
    {
      id: 2,
      authors: long ? ['anna', 'bob', 'carol', 'dana-the-second'] : [],
      repos: long ? ['acme/pictures-lesson-reconciliation-worker', 'acme/core'] : ['acme/core'],
      level: LevelComment,
      created: ago(300),
      matched: 1,
    },
    {
      id: 3,
      authors: ['bob'],
      repos: ['acme/lesson'],
      level: LevelApprove,
      created: ago(60),
      matched: 0,
      notes: fixture === 'failing' ? ['bob is not in team.developers'] : undefined,
    },
  ]
}

const rollout = (id: number, over: Partial<RolloutRow>): RolloutRow => ({
  id,
  service: 'pictures',
  env: 'stage',
  ref: 'v1.2.4',
  status: 'deploying',
  tone: 'work',
  key: 'DEMO-101',
  ts: ago(2),
  checks: [],
  can: {},
  ...over,
})

// Rollouts: deploying, choosing its checks, running them; failing has a failed check.
export function kitRollouts(fixture: Fixture): RolloutRow[] {
  if (fixture === 'empty') return []
  const long = fixture === 'long'
  const service = long ? 'pictures-lesson-reconciliation-worker' : 'pictures'
  const ref = long ? 'DEMO-105-retry-budget-for-the-poster-client-with-backoff' : 'v1.2.4'
  const choosing = rollout(2, {
    service,
    ref,
    status: 'choosing',
    tone: 'you',
    can: { run: true, skip: true },
    offer: ['0m', '30m', '1h'],
    pick: ['0m', '30m'],
  })
  const checks = rollout(3, {
    service: 'gate',
    status: 'running',
    tone: fixture === 'failing' ? 'fail' : 'work',
    checks: [
      {
        name: 'now',
        mark: '✓',
        tone: 'done',
        ...(long && { text: LONG, report: `- pods: ${LONG}\n- metrics: p95 120ms\n- logs: 0 ERROR` }),
      },
      fixture === 'failing'
        ? { name: '30m', mark: '✕', tone: 'fail', text: 'error rate 4%' }
        : { name: '30m', mark: '…', tone: 'work' },
    ],
    ...(long && { verdict: LONG + '. ' + LONG }),
  })
  if (fixture === 'waiting') return [choosing]
  return [rollout(1, { service, ref }), choosing, checks]
}

// What the leaders say to patrol: a call answered, one refused, a message in.
export function kitTalk(fixture: Fixture): TalkRow[] {
  if (fixture === 'empty') return []
  const long = fixture === 'long'
  const call = long ? 'issue list --state open --kind bug --repo acme/pictures --since 14d' : 'issue list --state open'
  const rows: TalkRow[] = [
    { at: ago(1), session: 'area:steward:4', text: call, answer: long ? LONG : '3 open issues' },
    {
      at: ago(2),
      session: 'area:steward:4',
      text: 'git push origin',
      answer: 'history is written by patrol',
      denied: true,
    },
    { at: ago(3), session: 'area:steward:4', in: true, from: 'patrol', text: 'Check the result of #405.' },
  ]
  if (fixture === 'failing') return [rows[1], rows[0], rows[2]]
  if (fixture === 'waiting') return [{ at: ago(1), session: 'area:steward:4', text: call }, ...rows]
  if (fixture === 'loading') return [rows[2], ...rows.slice(0, 2)]
  return rows
}

const run = (id: number, over: Partial<Run>): Run => ({
  id,
  area: 'steward',
  kind: KindMessage,
  started: ago(26),
  ended: ago(25),
  result: ResAnswer,
  output: { result: ResAnswer, report: 'Filed #405.' },
  outcome: {},
  tokens: 18_000,
  minutes: 1,
  ...over,
})

// A leader's banter: messages and runs, shaped by the fixture.
export function kitBanter(fixture: Fixture): { messages: Message[]; runs: Run[]; resets: AreaReset[] } {
  if (fixture === 'empty') return { messages: [], runs: [], resets: [] }
  const long = fixture === 'long'
  const messages: Message[] = [
    { id: 1, area: 'steward', at: ago(30), author: 'user', body: long ? LONG : 'File the retry helper issue first.' },
    { id: 2, area: 'steward', at: ago(25), author: 'area:steward', body: 'Filed #405; it waits for #397.', run: 11 },
  ]
  const runs: Run[] = [
    run(11, {}),
    run(12, {
      kind: KindDeep,
      started: ago(90),
      ended: ago(80),
      result: ResClean,
      output: { result: ResClean, report: long ? LONG + '. ' + LONG : 'Nothing stale.' },
    }),
  ]
  if (fixture === 'failing')
    runs.push(run(13, { started: ago(10), ended: ago(5), result: EndTimeout, output: { result: '', report: '' } }))
  if (fixture === 'waiting' || fixture === 'loading')
    runs.push(run(14, { started: ago(1), ended: undefined, result: undefined, output: { result: '', report: '' } }))
  return { messages, runs, resets: [{ at: ago(60), by: 'user' }] }
}

const leader = (role: keyof typeof TEST_NICKS, over: Partial<LeaderCard> = {}): LeaderCard => ({
  role,
  name: TEST_NICKS[role],
  intake: true,
  slots: 2,
  used: 0,
  busy: 0,
  cards: [],
  ...over,
})

// The coder's open chat, in the waiting fixture: the Issues hero's Worktree chat and the Tasks hero's Repos chat go inert.
export const CODER_CHAT: SessionRow = { name: 'chat-agent-coder', kind: 'chat', state: 'running', epoch: ago(12) }

// The board the leader blocks draw on: issues, tasks, reviews, rules and deploys shaped by the fixture.
export function kitLeaderBoard(fixture: Fixture): Board {
  const issues = kitIssues(fixture)
  const reviews = kitReviews(fixture)
  const banter = kitBanter(fixture)
  const work = issues.filter(i => i.state === 'working').length
  const { mr, release } = kitRows(fixture)
  const board = testBoard({
    leaders: [
      leader('steward', {
        busy: work,
        used: work,
        talk: kitTalk(fixture),
      }),
      leader('foreman', { cards: PARTS, busy: fixture === 'empty' ? 0 : 1 }),
      leader('inspector', { cards: reviews, busy: reviews.length ? 1 : 0, asking: fixture === 'waiting' ? 1 : 0 }),
    ],
    steward: {
      issues,
      cards: issues.flatMap(i => (i.flow ? [i.flow] : [])),
      working: work,
      asking: issues.filter(i => i.state === 'asking').length,
      talk: kitTalk(fixture),
    },
    tasks: kitTasks(fixture),
    rules: kitRules(fixture),
    rollouts: kitRollouts(fixture),
    releases: fixture === 'empty' ? [] : [release],
    mrs: fixture === 'empty' ? [] : [mr],
    developers: ['anna', 'bob', 'carol'],
    repos: ['acme/core', 'acme/lesson', 'acme/pictures'],
    ...(fixture === 'waiting' && { sessions: [CODER_CHAT] }),
  })
  const steward = { ...leaderCard(board, 'steward'), messages: banter.messages, runs: banter.runs }
  return { ...board, areas: [steward] }
}

// The leader board with a session of review 520 running: its review chat, or a review step that makes Chat inert.
export function kitReviewChatBoard(fixture: Fixture, at: 'chat' | 'step'): Board {
  const b = kitLeaderBoard(fixture)
  const row: SessionRow =
    at === 'chat'
      ? { name: 'chat-review-520', kind: 'chat', state: 'running', epoch: ago(5) }
      : { name: 'item:520:reviewer:1', kind: 'step', state: 'running', busy: true, epoch: ago(2) }
  return { ...b, sessions: [...b.sessions, row] }
}

// The leader board with review 520's pick offering no Again.
export function kitPickBoard(fixture: Fixture): Board {
  const b = kitLeaderBoard(fixture)
  const leaders = b.leaders?.map(l =>
    l.role === 'inspector'
      ? { ...l, cards: l.cards.map(c => (c.id === 520 ? summed({ ...c, asks: [pickAsk(false)] }) : c)) }
      : l,
  )
  return { ...b, leaders }
}

// Patrol's commands in flight on the leader's items.
export const kitFlights = (fixture: Fixture): Flight[] =>
  fixture === 'empty'
    ? []
    : [
        { key: 'a', act: { cmd: 'stage', state: 'running' }, on: 'pictures!92' },
        {
          key: 'b',
          act: { cmd: 'merge', state: 'queued' },
          on: fixture === 'long' ? 'pictures-lesson!1204' : 'gate!17',
        },
      ]

// The detail and activity of the review at your pick.
export function kitReviewDetail(fixture: Fixture): { detail: ReviewDetail; events: Event[]; docs: DocVersion[] } {
  const long = fixture === 'long'
  const summary = long ? LONG + '.\n\n' + LONG + '.' : 'Adds the lesson export and a test for an empty lesson.'
  const at = Math.floor(Date.now() / 1000)
  const doc = (version: number, text: string): DocVersion => ({
    version,
    at: at - (3 - version) * 3600,
    actor: 'patrol',
    body: text,
  })
  return {
    docs:
      fixture === 'empty'
        ? []
        : [
            doc(1, 'Adds the lesson export.'),
            doc(2, long ? LONG + '.' : 'Adds the lesson export and its empty-lesson test.'),
          ],
    detail: {
      id: '520',
      url: 'https://git.example/acme/core/-/merge_requests/20',
      repo: 'acme/core',
      worktree: '',
      args: null,
      state: fixture === 'failing' ? 'failed' : 'asking',
      sha: 'abc1234',
      head: 'abc1234',
      reviewed_sha: 'abc1234',
      verdict: fixture === 'failing' ? 'needs work' : '',
      summary: fixture === 'empty' ? '' : summary,
      findings: kitFindings(fixture),
    },
    events: fixture === 'empty' ? [] : KIT_EVENTS.map(e => ({ ...e, item: 520, task: undefined })),
  }
}

// The MRs of the CI spot: failed ones as chips, else the running ones.
export const kitMrs = (fixture: Fixture): { failed: MRRow[]; running: MRRow[] } => {
  if (fixture === 'empty') return { failed: [], running: [] }
  const { mr } = kitRows(fixture === 'failing' ? 'failing' : 'default')
  const many = (n: number, badge: string) =>
    Array.from({ length: n }, (_, i) => ({ ...mr, url: mr.url + i, name: `pictures!${92 + i}`, badge }))
  return fixture === 'failing'
    ? { failed: many(6, 'CI failed'), running: [] }
    : { failed: [], running: many(fixture === 'long' ? 4 : 2, 'CI running') }
}

type ReadBanter = ReadWindow<BanterEntry, BanterPage>

const banters = new WeakMap<ItemView, ReadBanter>()

const KIT_LEADER: Record<ItemView['kind'], string> = { issue: 'steward', part: 'foreman', review: 'inspector' }

const lines = (...parts: unknown[]) => parts.filter(Boolean).join('\n')

// A kit step's row text: main's head for the fields kit steps hold, then its report.
function kitStepText(s: Step): string {
  const blockers = (s.output.findings ?? []).filter(f => f.severity === 'blocker').length
  const head = [s.round > 1 && `round ${s.round}`, s.result ?? 'running', blockers && `${blockers} blocker`, s.model]
  return lines(head.filter(Boolean).join(' · '), s.output.report)
}

// An item's banter from its fixture card in one window, each entry with main's row for what kit cards hold and the
// filing pinned; one reader per card, as the route pages them.
export function cardBanter(c?: ItemView): ReadBanter {
  const held = c && banters.get(c)
  if (held) return held
  const say = (
    kind: string,
    id: number,
    ts: number,
    row: Omit<FeedComment, 'id' | 'ts'>,
    over?: Partial<BanterEntry>,
  ): BanterEntry => ({ key: `${kind}:${id}`, ts, kind, id, ...over, row: { id, ts, ...row } })
  const who = KIT_LEADER[c?.kind ?? 'issue']
  const entries = [
    ...(c?.comments ?? []).map(m =>
      say('comment', m.id, m.at, { who: m.author, kind: m.kind || 'comment', text: m.body }, { comment: m }),
    ),
    ...(c?.asks ?? []).map(a =>
      say('ask', a.id, a.at, { who, kind: 'asked', text: lines(a.question, a.options.map(o => o.label).join(' · ')) }),
    ),
    ...(c?.actions ?? [])
      .filter(a => a.state !== 'open' && !a.agent)
      .flatMap(a => {
        const at = a.answered_at ?? 0
        const text = lines(`${a.state} · waited ${span(at - a.at)}`, a.answer)
        return [
          say('action', a.id, a.at, { who, kind: 'asked', text: a.text }, { action: a }),
          say('action-reply', a.id, at, { who: 'user', kind: 'answered', text }, { action: a }),
        ]
      }),
    ...(c?.steps ?? []).map(s =>
      say('step', s.id, s.ended || s.started, {
        who: s.role,
        kind: s.step,
        text: kitStepText(s),
        model: s.model,
        anchor: 'step-' + s.id,
        tone: ['stopped', 'failed', 'lost'].includes(s.result ?? '') ? 'fail' : undefined,
      }),
    ),
  ].sort(newest)
  const filed = c && { id: -c.id, ts: c.created, who: c.origin, kind: 'filed', text: c.body || c.title }
  const page: BanterPage = { entries, total: entries.length, window: 20, filed }
  const read: ReadBanter = () => Promise.resolve(page)
  if (c) banters.set(c, read)
  return read
}
