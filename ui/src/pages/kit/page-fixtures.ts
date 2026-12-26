import { WaitFeature } from '../../api/tracker'
import { TEST_NICKS, testArea, testBoard } from '../../fixtures/test-board'
import { AWAY_MS } from '../../lib/board'
import { members } from '../../lib/roster'
import { toSays } from '../../scene/hero'
import { LEADER_PAGE } from '../leader/leader'
import { KIT_CONFIG, KIT_CONFIG_EMPTY, LONG_TEXT, kitRows } from './fixtures'
import { type Fixture } from '../../features/page'

import type { TabReading } from '../../features/app'
import type { ItemView } from '../../api/tracker'
import type { DockerDiskView, DockerUsageView, PowerUnit } from '../../api/docker'
import type { HuntRun, HuntView } from '../../api/errors'
import type { Event } from '../../api/journal'
import type { Run } from '../../api/area'
import type { Member } from '../../api/roster'
import type { Entry, Group, Opened, PoolDiff } from '../../api/profile'
import type { Reading } from '../../api/vitals'
import type {
  AccountUsage,
  Cause,
  CheckRow,
  CleanupClass,
  CommandRow,
  ConfigView,
  DeckLine,
  DeliveryRow,
  DiskClass,
  EndedRow,
  FeatureDuty,
  FeatureRow,
  Job,
  RepoFact,
  ResetPlan,
  Security,
  SubscriptionRow,
} from '../../api/web'
import type { Say } from '../../scene/spots'
import type { Board, InstructionRow, InstructionTarget, InstructionUse, SessionRow } from '../../lib/types'
import type { DirectoryMember } from '../team'

const now = () => Math.floor(Date.now() / 1000)
const minutesAgo = (m: number) => now() - m * 60

const feature = (name: string, live = true, ready = live, holder?: string): FeatureRow => ({
  name,
  live,
  ready,
  holder,
})

const failedCommands = (n: number): CommandRow[] =>
  Array.from({ length: n }, (_, i) => ({
    cmd: 'refresh',
    target: 'job-' + i,
    state: 'failed',
    error: 'timed out',
    at: '1m',
  }))

const SHAPE = { plan: true, review: 'sonnet', rounds: 2, design: '', land: '' }

const flow = (id: number, kind: ItemView['kind'], title: string, over: Partial<ItemView> = {}): ItemView => ({
  id,
  created: minutesAgo(90),
  updated: minutesAgo(5),
  kind,
  category: 'friction',
  origin: 'user',
  title,
  state: 'working',
  waiting: {},
  shape: SHAPE,
  files: [],
  attempt: 1,
  ...over,
})

const { task: KIT_TASK } = kitRows('default')

const running = (name: string, label: string): Job => ({
  name,
  label,
  owner: 'patrol',
  does: [],
  state: 'running',
  every: '1m',
  ran: minutesAgo(1),
})

export const PAGE_CAUSES: Cause[] = [
  {
    id: 'reload',
    kind: 'problem',
    what: 'reload',
    why: 'the new build failed to start',
    since: 1_700_000_050,
    fix: { kind: 'none' },
    journal: 'reload',
    group: 'broken',
    verdict: { kind: 'broken', source: 'mechanic', issues: [812] },
    mechanic: {
      seq: 20,
      at: 1_700_000_060,
      delivery: 'answered',
      run: 37,
      ended: 1_700_000_250,
      result: 'findings',
      note: 'The reload ran a binary that fails on a migration; patrol stays on the old build.',
      broken: true,
      outcome: { issues: [812] },
    },
  },
  {
    kind: 'check',
    what: 'check gitlab',
    why: 'GitLab answers 502',
    since: 1_700_000_000,
    fix: { kind: 'check', name: 'gitlab' },
    group: 'fix',
    verdict: { kind: 'user', source: 'rule', text: 'GitLab answers 502; fix its cause, then Run check re-tests it' },
    items: [
      { kind: 'feature', name: 'tasks' },
      { kind: 'feature', name: 'reviews' },
      { kind: 'job', name: 'mrs', why: 'stopped' },
    ],
  },
  {
    kind: 'disk',
    what: '_work/_items',
    why: '9.1G of 5G',
    fix: { kind: 'panel', name: 'disk' },
    journal: 'disk:item-files',
    group: 'fine',
    verdict: {
      kind: 'fine',
      source: 'mechanic',
      text: 'A part in flight holds the space; the next prune clears it.',
      repeats: 2,
    },
    mechanic: { seq: 30, at: 1_700_000_150, delivery: 'read', run: 39, ended: 1_700_000_350, result: 'clean' },
  },
  {
    kind: 'delivery',
    what: 'delivery 1089 to DEMO-1',
    why: 'not read after 3 attempts (from foreman)',
    fix: { kind: 'row', name: 'delivery', id: 1089 },
    group: 'fix',
    verdict: { kind: 'user', source: 'rule', text: 'Retry queues it again, Cancel ends it' },
  },
  {
    kind: 'action',
    what: 'merge DEMO-101',
    why: 'merge conflict',
    fix: { kind: 'none' },
    journal: 'action:DEMO-101',
    group: 'fix',
    verdict: { kind: 'user', source: 'mechanic', ask: 3, text: 'The branch conflicts with main; rebase it by hand.' },
    mechanic: {
      seq: 33,
      at: 1_700_000_180,
      delivery: 'answered',
      run: 39,
      ended: 1_700_000_380,
      result: 'answer',
      outcome: { asks: [3] },
    },
  },
  {
    id: 'cmux',
    kind: 'problem',
    what: 'cmux',
    why: 'cmux is not reachable',
    fix: { kind: 'none', how: 'Start cmux from the Dock, then run the check.' },
    journal: 'cmux',
    group: 'issue',
    verdict: { kind: 'bug', source: 'mechanic', issues: [799] },
    mechanic: {
      seq: 22,
      at: 1_700_000_100,
      delivery: 'answered',
      run: 38,
      ended: 1_700_000_300,
      result: 'findings',
      outcome: { issues: [799] },
    },
  },
  {
    id: 'backup',
    kind: 'problem',
    what: 'backup',
    why: 'no space left on device',
    fix: { kind: 'none' },
    journal: 'backup',
    group: 'fine',
    verdict: {
      kind: 'fine',
      source: 'mechanic',
      text: 'The volume is full; nothing the code can change.',
      repeats: 3,
    },
    mechanic: {
      seq: 31,
      at: 1_700_000_200,
      delivery: 'answered',
      run: 40,
      ended: 1_700_000_400,
      result: 'clean',
      note: 'The volume is full; nothing the code can change.',
    },
  },
  {
    kind: 'job',
    what: 'Sessions',
    why: 'tmux: no server running',
    fix: { kind: 'none' },
    journal: 'job:sessions',
    group: 'fine',
    verdict: {
      kind: 'fine',
      source: 'rule',
      text: 'reruns by itself in 30s',
      action: { kind: 'refresh', name: 'sessions', does: 'runs the job now' },
    },
  },
]

// Error rows no cause matches: one the mechanic works on, one waiting for it.
const PAGE_ERRORS: Cause[] = [
  {
    kind: 'error',
    what: 'command:session-stop',
    why: 'session-stop: unknown session',
    fix: { kind: 'none' },
    journal: 'command:session-stop',
    group: 'pending',
    verdict: { kind: 'diagnosing' },
    mechanic: { seq: 36, at: 1_700_000_520, delivery: 'delivered', run: 41 },
  },
  {
    kind: 'error',
    what: 'publish',
    why: 'cmux: socket closed',
    fix: { kind: 'none' },
    journal: 'publish',
    group: 'pending',
    verdict: { kind: 'diagnosing' },
    mechanic: { seq: 37, at: 1_700_000_530, delivery: 'queued' },
  },
]

export const ERRORS_GARAGE_BOARD: Board = testBoard({ errors: PAGE_ERRORS.slice(1) })

const SESSIONS: SessionRow[] = [
  { name: 'item:405:coder:1', kind: 'step', state: 'running', busy: true, item: 'coder', epoch: now() },
  { name: 'DEMO-101', kind: 'planner', state: 'running', busy: true, task: 'DEMO-101', epoch: now() },
]

export const HERO_IDLE: Board = testBoard()
export const HERO_BUSY: Board = testBoard({ sessions: SESSIONS, jobs: [running('items', 'Items')] })

const PAGE_DELIVERIES: DeliveryRow[] = [
  {
    id: 41,
    source: 'delivery',
    recipient: 'steward',
    member: 'steward',
    channel: 'run',
    transport: 'queued',
    sender: 'lead',
    body: '#398 sent back by the lead',
    at: minutesAgo(12),
    attempts: 3,
    limit: 3,
    stuck: true,
    kind: 'message',
    state: 'queued',
    cause: { kind: 'event', id: 3120, label: 'item.state', item: 398 },
    history: [
      { at: minutesAgo(12), state: 'queued', attempts: 0 },
      { at: minutesAgo(10), state: 'delivered', attempts: 0 },
      { at: minutesAgo(8), state: 'queued', attempts: 1 },
      { at: minutesAgo(5), state: 'queued', attempts: 3 },
    ],
  },
  {
    id: 44,
    source: 'delivery',
    recipient: 'DEMO-101',
    member: 'planner',
    channel: 'session',
    transport: 'delivered',
    sender: 'you',
    body: 'check the lesson part first',
    at: minutesAgo(2),
    attempts: 1,
    limit: 3,
    stuck: false,
    kind: 'message',
    state: 'delivered',
    cause: { kind: 'event', id: 3131, label: 'note', task: 'DEMO-101', subscription: 12 },
    history: [
      { at: minutesAgo(2), state: 'queued', attempts: 0 },
      { at: minutesAgo(2), state: 'delivered', attempts: 0 },
      { at: minutesAgo(1), state: 'delivered', attempts: 1 },
    ],
  },
  {
    id: 43,
    source: 'delivery',
    recipient: 'user',
    member: 'user',
    channel: 'note',
    transport: 'delivered',
    sender: 'mechanic',
    body: '3 refusals of glab api in an hour',
    at: minutesAgo(40),
    attempts: 0,
    limit: 3,
    stuck: false,
    kind: 'question',
    state: 'delivered',
    cause: { kind: 'subscription', id: 12 },
    history: [{ at: minutesAgo(40), state: 'delivered', attempts: 0 }],
  },
  {
    id: 40,
    source: 'delivery',
    recipient: 'keeper',
    member: 'keeper',
    channel: 'run',
    transport: 'failed',
    sender: 'patrol',
    body: 'job disk-sweep failed with output its last run did not print',
    at: minutesAgo(190),
    attempts: 3,
    limit: 3,
    stuck: false,
    kind: 'message',
    state: 'failed',
    cause: { kind: 'event', id: 3040, label: 'job.failed' },
    history: [
      { at: minutesAgo(190), state: 'queued', attempts: 0 },
      { at: minutesAgo(120), state: 'failed', attempts: 3 },
    ],
  },
  {
    id: 38,
    source: 'delivery',
    recipient: 'DEMO-101',
    member: 'planner',
    channel: 'session',
    transport: 'read',
    sender: 'foreman',
    body: 'part pictures is in review',
    at: minutesAgo(300),
    attempts: 1,
    limit: 3,
    stuck: false,
    kind: 'message',
    state: 'read',
    cause: { kind: 'command', id: 33 },
    history: [
      { at: minutesAgo(300), state: 'queued', attempts: 0 },
      { at: minutesAgo(299), state: 'delivered', attempts: 0 },
      { at: minutesAgo(298), state: 'read', attempts: 1 },
    ],
  },
  {
    id: 36,
    source: 'delivery',
    recipient: 'inspector',
    member: 'inspector',
    channel: 'run',
    transport: 'read',
    sender: 'user',
    body: 'look at !482 again',
    at: minutesAgo(600),
    attempts: 0,
    limit: 3,
    stuck: false,
    kind: 'message',
    state: 'cancelled',
    reason: 'cancelled',
    closed_by: 'user',
    history: [
      { at: minutesAgo(600), state: 'queued', attempts: 0 },
      { at: minutesAgo(580), state: 'read', attempts: 0 },
    ],
  },
  {
    id: 912,
    source: 'step',
    recipient: 'item:405:coder:912',
    member: 'coder',
    channel: '',
    transport: '',
    sender: 'patrol',
    body: 'code round 1 · item #405',
    at: minutesAgo(6),
    attempts: 0,
    limit: 3,
    stuck: false,
    kind: 'step',
    state: 'running',
    session: 'item:405:coder:912',
    log: '/work/_items/405/steps/1-code-1.jsonl',
    history: [{ at: minutesAgo(6), state: 'started', attempts: 0 }],
  },
  {
    id: 908,
    source: 'step',
    recipient: 'item:398:reviewer:908',
    member: 'reviewer',
    channel: '',
    transport: '',
    sender: 'patrol',
    body: 'review round 2 · item #398',
    at: minutesAgo(30),
    attempts: 0,
    limit: 3,
    stuck: false,
    kind: 'step',
    state: 'findings',
    log: '/work/_items/398/steps/1-review-2.jsonl',
    history: [
      { at: minutesAgo(30), state: 'started', attempts: 0 },
      { at: minutesAgo(18), state: 'ended', attempts: 0 },
    ],
  },
  {
    id: 77,
    source: 'run',
    recipient: 'renovator',
    member: 'renovator',
    channel: '',
    transport: '',
    sender: 'patrol',
    body: 'deep · interval',
    at: minutesAgo(3),
    attempts: 0,
    limit: 3,
    stuck: false,
    kind: 'run',
    state: 'running',
    session: 'area:renovator:77',
    history: [{ at: minutesAgo(3), state: 'started', attempts: 0 }],
  },
]

const PAGE_SUBSCRIPTIONS: SubscriptionRow[] = [
  {
    id: 12,
    subscriber: 'mechanic',
    filter: 'call.denied',
    state: 'open',
    standing: true,
    fixed: false,
    created: minutesAgo(3000),
    fired_count: 18,
    last_fired_at: minutesAgo(40),
    failures: 0,
    kind: 'call.denied',
    text: 'A call of yours was denied: read the refusal, then say whether the rule or the call is wrong.',
    firings: [
      {
        delivery: 4,
        at: minutesAgo(40),
        state: 'delivered',
        event: { kind: 'event', id: 3131, label: 'call.denied', item: 94, item_kind: 'issue', subscription: 12 },
      },
      {
        delivery: 3,
        at: minutesAgo(300),
        state: 'read',
        event: { kind: 'event', id: 3100, label: 'call.denied', task: 'DEMO-101', subscription: 12 },
      },
      { delivery: 2, at: minutesAgo(900), state: 'cancelled' },
    ],
  },
  {
    id: 3,
    subscriber: 'steward',
    filter: 'job.failed match job=bus',
    state: 'open',
    standing: true,
    fixed: true,
    created: minutesAgo(90000),
    fired_count: 240,
    last_fired_at: minutesAgo(7),
    failures: 0,
    kind: 'job.failed',
    match: { job: ['bus'] },
    text: 'A job of yours failed with output its last run did not print.',
    firings: [
      {
        delivery: 9,
        at: minutesAgo(7),
        state: 'read',
        event: { kind: 'event', id: 3140, label: 'job.failed', task: 'DEMO-101', subscription: 3 },
      },
    ],
  },
  {
    id: 21,
    subscriber: 'foreman',
    filter: 'item.state task DEMO-101',
    state: 'failed',
    reason: 'foreman has no open run to take it',
    standing: false,
    fixed: false,
    created: minutesAgo(700),
    closed_at: minutesAgo(120),
    fired_count: 2,
    last_fired_at: minutesAgo(125),
    failures: 5,
    kind: 'item.state',
    task: 'DEMO-101',
    delay: '30s',
    expires_at: minutesAgo(-1440),
    text: 'A part of DEMO-101 changed state: check how the task stands and close the Next item it finished.',
    firings: [{ delivery: 7, at: minutesAgo(125), state: 'failed' }],
  },
  {
    id: 19,
    subscriber: 'user',
    filter: 'at 2026-11-22T09:00:00Z',
    state: 'fired',
    reason: 'fired',
    standing: false,
    fixed: false,
    created: minutesAgo(900),
    closed_at: minutesAgo(180),
    fired_count: 1,
    last_fired_at: minutesAgo(180),
    failures: 0,
    at: minutesAgo(180),
    text: 'Look at the nightly rollout.',
  },
  {
    id: 17,
    subscriber: 'keeper',
    filter: 'step.done item 405',
    state: 'cancelled',
    reason: 'cancelled',
    standing: false,
    fixed: false,
    created: minutesAgo(1000),
    closed_at: minutesAgo(400),
    fired_count: 0,
    failures: 0,
    kind: 'step.done',
    item: 405,
    text: 'Step of #405 done: read its result and move the part on.',
  },
]

export const PAGE_EVENTS: Event[] = [
  {
    seq: 5,
    at: minutesAgo(1),
    kind: 'step.started',
    actor: 'steward',
    item: 94,
    text: 'code',
  },
  {
    seq: 4,
    at: minutesAgo(3),
    kind: 'note',
    actor: 'user',
    task: 'DEMO-101',
    text: 'check the lesson part first',
    payload: { to: 'DEMO-101', attachments: 0 },
    deliveries: [{ id: 41, recipient: 'DEMO-101', channel: 'session', transport: 'delivered', attempts: 1 }],
  },
  {
    seq: 3,
    at: minutesAgo(12),
    kind: 'message',
    actor: 'lead',
    item: 398,
    text: '#398 sent back: waits for #397',
    deliveries: [{ id: 42, recipient: 'steward', channel: 'run', transport: 'queued', attempts: 3 }],
  },
  {
    seq: 2,
    at: minutesAgo(14),
    kind: 'call.denied',
    actor: 'DEMO-101:pictures',
    task: 'DEMO-101',
    text: 'git push origin',
    payload: { reason: 'history is written by patrol' },
  },
  { seq: 1, at: minutesAgo(20), kind: 'future.thing.failed', actor: 'patrol', text: 'a kind the page has not met' },
]

// A job's last 20 runs, newest first: statuses and times cycle over `pattern`.
const recentRuns = (first: number, pattern: [string, number][]): Job['recent'] =>
  Array.from({ length: 20 }, (_, i) => {
    const [status, took] = pattern[i % pattern.length]
    return { id: first - i, status, took }
  })

const RUNS_OK = recentRuns(900, [
  ['ok', 120],
  ['ok', 140],
  ['ok', 130],
])
const RUNS_MIXED = recentRuns(800, [
  ['ok', 800],
  ['ok', 1200],
  ['fail', 300],
  ['ok', 4500],
  ['timeout', 60000],
  ['ok', 900],
  ['lost', 0],
  ['ok', 2500],
])
const RUNS_FAILED = recentRuns(700, [
  ['fail', 2000],
  ['fail', 2400],
  ['fail', 2200],
])

const STATE_JOBS: Job[] = [
  {
    name: 'plugins',
    label: 'Plugins',
    owner: 'patrol',
    does: ['checks the plugins against their marketplaces'],
    state: 'error',
    every: '1h',
    error: 'timed out after 2m0s',
    feature: 'plugins',
    ran: minutesAgo(14),
    recent: RUNS_FAILED,
  },
  {
    name: 'mrs',
    label: 'MRs',
    owner: 'patrol',
    does: ['reads the MRs of the open tasks'],
    state: 'held',
    every: '5m',
    paused: true,
    net: true,
    feature: 'tasks',
    ran: minutesAgo(12),
  },
  { ...running('items', 'Items'), feature: 'app', recent: RUNS_MIXED },
  {
    name: 'disk',
    label: 'Disk',
    owner: 'keeper',
    does: ['samples the disk classes'],
    state: 'ok',
    every: '1h',
    feature: 'app',
    ran: minutesAgo(31),
    recent: RUNS_OK,
  },
  {
    name: 'npm-outdated',
    label: 'npm outdated',
    owner: 'curator',
    does: ['lists the outdated npm packages'],
    state: 'ok',
    every: '24h',
    feature: 'issues',
    ran: minutesAgo(360),
  },
]

const STATE_CHECKS: CheckRow[] = [
  {
    name: 'internet',
    type: 'tcp',
    target: 'api.example:443',
    state: 'up',
    since: minutesAgo(4320),
    at: minutesAgo(0),
    every: 30,
    features: ['issues'],
  },
  {
    name: 'claude',
    type: 'cmd',
    target: 'claude --version',
    state: 'up',
    since: minutesAgo(4320),
    at: minutesAgo(3),
    every: 300,
    features: ['issues'],
    output: '2.1.0 (Claude Code)',
  },
  {
    name: 'work-net',
    type: 'tcp',
    target: 'gitlab.example:443',
    state: 'down',
    since: minutesAgo(12),
    at: minutesAgo(1),
    every: 30,
    features: ['tasks', 'reviews'],
  },
  {
    name: 'kind',
    type: 'cmd',
    target: 'kubectl wait node',
    state: 'down',
    since: minutesAgo(40),
    every: 60,
    features: ['kind'],
  },
  { name: 'old-vpn', type: 'tcp', target: 'vpn.example:443', state: 'up', since: minutesAgo(12960), every: 60 },
  {
    name: 'plugins',
    type: 'job',
    state: 'down',
    since: minutesAgo(30),
    features: ['plugins'],
    output: 'example-rules 1.5.0 -> 1.6.0 (acme-marketplace, patrol, work)',
  },
]

const STATE_FEATURES: FeatureRow[] = [
  { name: 'app', live: true, ready: true, since: minutesAgo(4320) },
  { name: 'page', live: true, ready: true, needs: ['app'], since: minutesAgo(4320) },
  {
    name: 'issues',
    live: true,
    ready: true,
    needs: ['app', 'page'],
    needs_added: ['page'],
    need_roles: { app: 'database' },
    live_checks: ['internet', 'claude'],
    since: minutesAgo(4320),
  },
  {
    name: 'tasks',
    live: false,
    ready: false,
    holder: 'work-net',
    needs: ['app'],
    live_checks: ['internet', 'work-net'],
    since: minutesAgo(12),
  },
  {
    name: 'reviews',
    live: false,
    ready: false,
    holder: 'work-net',
    needs: ['app'],
    live_checks: ['work-net'],
    since: minutesAgo(12),
  },
  {
    name: 'kind',
    live: true,
    ready: false,
    holder: 'kind',
    hand: true,
    needs: ['app'],
    ready_checks: ['kind'],
    since: minutesAgo(40),
  },
  {
    name: 'plugins',
    live: true,
    ready: false,
    holder: 'plugins',
    action: 'plugins',
    needs: ['app'],
    live_checks: ['internet'],
    ready_checks: ['plugins'],
    since: minutesAgo(30),
  },
]

// The rows with the jobs and needed_by the backend sends, from the fixture's job features and needs.
const withManifest = (rows: FeatureRow[], jobs: Job[]): FeatureRow[] =>
  rows.map(f => ({
    ...f,
    jobs: jobs.filter(j => j.feature === f.name).map(j => j.name),
    needed_by: rows.filter(x => x.needs?.includes(f.name)).map(x => x.name),
  }))

// Now: a command and a running job; Deliveries and Engine read the same board.
const ACTIVITY_BOARD: Board = testBoard({
  commands: [{ cmd: 'home', target: 'DEMO-101', state: 'running', ts: minutesAgo(1) }],
  jobs: STATE_JOBS,
  features: withManifest(STATE_FEATURES, STATE_JOBS),
  checks: STATE_CHECKS,
  areas: [testArea('keeper'), testArea('curator')],
})

const duty = (agent: string, text: string, to: Partial<FeatureDuty> = {}): FeatureDuty => ({ agent, text, ...to })
const seatDuty = (agent: string, commands: number) =>
  duty(agent, commands ? `uses ${commands} commands` : 'seat, no commands', { seat: true })

const ENGINE_CREWS: Record<string, Pick<FeatureRow, 'lead' | 'expert' | 'team' | 'seats' | 'duties'>> = {
  app: {
    team: ['architect', 'coder', 'designer', 'lead', 'reviewer'],
    seats: [
      { agent: 'architect', verbs: ['audit', 'log'] },
      { agent: 'coder', verbs: ['worktree mv', 'worktree rm', 'tests touched'] },
      { agent: 'designer', verbs: ['sidebar shot', 'ui shot'] },
      { agent: 'lead' },
      { agent: 'reviewer', verbs: ['audit', 'log'] },
    ],
    duties: [
      seatDuty('architect', 2),
      seatDuty('coder', 3),
      seatDuty('designer', 2),
      seatDuty('lead', 0),
      seatDuty('reviewer', 2),
    ],
  },
  page: { expert: 'designer' },
  issues: {
    lead: 'steward',
    expert: 'steward',
    team: ['lead', 'architect', 'designer', 'coder', 'reviewer'],
    duties: [
      duty('steward', 'leads its issues'),
      duty('lead', 'grooms its issues'),
      duty('architect', 'plans its issues'),
      duty('designer', 'designs its issues'),
      duty('coder', 'codes its issues'),
      duty('reviewer', 'reviews its issues'),
    ],
  },
  tasks: {
    lead: 'foreman',
    expert: 'foreman',
    team: ['architect', 'coder', 'reviewer', 'tester', 'editor', 'planner'],
    duties: [
      duty('foreman', 'leads its parts'),
      duty('architect', 'plans its parts'),
      duty('coder', 'codes its parts'),
      duty('reviewer', 'reviews its parts'),
      duty('tester', 'tests its parts'),
      duty('editor', 'drafts its parts'),
      duty('planner', 'plans its tasks'),
    ],
  },
  reviews: {
    lead: 'inspector',
    expert: 'inspector',
    team: ['reviewer', 'editor'],
    duties: [
      duty('inspector', 'leads its reviews'),
      duty('reviewer', 'writes its reviews'),
      duty('editor', 'drafts its reviews'),
    ],
  },
  docker: {},
  kind: { team: ['tester'], seats: [{ agent: 'tester' }], duties: [seatDuty('tester', 0)] },
}

const ENGINE_WHATS: Record<string, string> = {
  app: 'The app itself: its loop, jobs and database',
  page: 'The page: its views, widgets and kit',
  issues: "The steward's work on patrol's own issues",
  tasks: "The foreman's work on Jira tasks: planner, parts, MRs and rollouts",
  reviews: "The inspector's reviews of other people's MRs",
  docker: 'The docker daemon that checks and tests run in',
  kind: "The kind cluster whose devkube namespaces a part's test step leases",
  plugins: 'Plugin versions of the Claude profiles, tracked from their marketplaces',
}

const ENGINE_WORK: Record<string, Pick<FeatureRow, 'settings' | 'publishes' | 'hears' | 'now'>> = {
  app: {
    settings: [
      { key: 'job_output', value: '4096' },
      { key: 'job_handover_wait', value: '30s' },
      { key: 'job_run_keep', value: '200' },
    ],
    publishes: [{ kind: 'app.*' }, { kind: 'say' }, { kind: 'job.failed', keys: ['exit', 'job', 'owner'] }],
    hears: [{ kind: 'job.failed', match: ['owner'], by: 'agents' }],
    now: ['engine-refresh', 'item:405:coder:1'],
  },
  issues: {
    settings: [{ key: 'issue_keep', value: '30d' }],
    publishes: [{ kind: 'item.state', keys: ['from', 'to'] }, { kind: 'issue.*' }],
    hears: [{ kind: 'item.state', match: ['to'], by: 'unblocks' }],
    now: ['item:405:coder:1'],
  },
  tasks: {
    settings: [
      { key: 'queued_grace', value: '90s' },
      { key: 'delivery_attempts', value: '5' },
    ],
    publishes: [{ kind: 'task.phase' }, { kind: 'part.*' }],
    now: ['DEMO-101'],
  },
}

const ENGINE_FEATURES: FeatureRow[] = [
  ...STATE_FEATURES.map(f => ({
    ...f,
    what: ENGINE_WHATS[f.name],
    needs: f.name === 'kind' ? ['docker'] : f.needs,
    ...ENGINE_CREWS[f.name],
    ...ENGINE_WORK[f.name],
  })),
  {
    name: 'docker',
    what: ENGINE_WHATS.docker,
    live: true,
    ready: true,
    needs: ['app'],
    since: minutesAgo(600),
    ...ENGINE_CREWS.docker,
  },
  {
    name: 'dotfiles',
    class: 'custom',
    what: 'Syncs the user dotfiles',
    live: false,
    ready: false,
    off_by: 'dotfiles',
    switch: true,
    needs: ['app'],
    since: minutesAgo(30),
  },
  {
    name: 'dotfiles-sync',
    class: 'custom',
    what: 'Pushes the notes to the backup',
    live: false,
    ready: false,
    off_by: 'dotfiles',
    switch: true,
    needs: ['dotfiles'],
    since: minutesAgo(30),
  },
]

// Patrol's own jobs, one failing: what the page of a live feature lists.
const PATROL_JOBS: Job[] = ['refresh', 'sessions', 'journal', 'usage', 'repos', 'prune', 'backup'].map((name, i) => ({
  name: 'engine-' + name,
  label: name[0].toUpperCase() + name.slice(1),
  owner: 'patrol',
  does: ['runs ' + name],
  state: i === 2 ? 'error' : 'ok',
  error: i === 2 ? 'journal locked' : undefined,
  every: '5m',
  feature: 'app',
  ran: minutesAgo(i + 1),
}))

// The sessions that ended lately for the kit's features, newest first.
export const FEATURE_ENDED: EndedRow[] = [
  { name: 'item:403:coder:1', kind: 'step', item: 'issue', at: minutesAgo(8) },
  { name: 'DEMO-100', kind: 'planner', task: 'DEMO-100', at: minutesAgo(95) },
  { name: 'area:keeper:3', kind: 'step', at: minutesAgo(310) },
  { name: 'item:398:reviewer:2', kind: 'step', item: 'review', at: minutesAgo(700) },
]

const INSTRUCTION_USE: InstructionUse[] = [
  {
    agent: 'steward',
    nick: TEST_NICKS.steward,
    kind: 'steward',
    roles: ['steward', 'leader'],
    used: 1200,
    limit: 8192,
  },
  { agent: 'reviewer', kind: 'reviewer', roles: ['reviewer', 'step'], used: 8600, limit: 8192, over: true },
  { agent: 'editor', kind: 'editor', roles: ['editor', 'step'], used: 3100, limit: 8192 },
]

const INSTRUCTION_TARGETS: InstructionTarget[] = [
  {
    id: 'issues.triage',
    title: 'Issue triage',
    does: 'The steward reads it when it triages a new patrol issue or a message',
    repos: 'none',
    readers: ['steward'],
    reads: [
      { agent: 'steward', at: 'issue triage' },
      { agent: 'steward', at: 'message run' },
    ],
  },
  {
    id: 'issues.review',
    title: 'Issue review',
    does: 'The reviewer reads it when it reviews the code of a patrol issue',
    repos: 'none',
    readers: ['reviewer'],
    reads: [{ agent: 'reviewer', at: 'issue review' }],
  },
  {
    id: 'errors.triage',
    title: 'Error triage',
    does: 'The mechanic reads it when it answers a message and in its deep pass',
    repos: 'none',
    readers: ['mechanic'],
    reads: [
      { agent: 'mechanic', at: 'message run' },
      { agent: 'mechanic', at: 'deep run' },
    ],
  },
  {
    id: 'tasks.request',
    title: 'Work request',
    does: 'Work asked of a repo: the foreman reads it in its deep pass',
    repos: 'required',
    request: true,
    readers: ['foreman'],
    reads: [{ agent: 'foreman', at: 'deep run' }],
  },
  {
    id: 'tasks.guide',
    title: 'Design guide',
    does: 'A small improvement of a repo: the planner reads it when it designs a task there',
    repos: 'required',
    request: true,
    readers: ['planner'],
    reads: [{ agent: 'planner', at: 'session' }],
  },
  {
    id: 'tasks.texts',
    title: 'Team texts',
    does: "The editor reads it when it drafts a part's MR texts and replies",
    repos: 'optional',
    readers: ['editor'],
    reads: [{ agent: 'editor', at: 'session' }],
  },
  {
    id: 'tasks.review',
    title: 'Part review',
    does: 'The reviewer reads it when it reviews a part of our own task',
    repos: 'optional',
    readers: ['reviewer'],
    reads: [{ agent: 'reviewer', at: 'part review' }],
  },
  {
    id: 'reviews.review',
    title: 'MR review',
    does: "The reviewer reads it when it reviews another person's MR, the inspector in its deep pass",
    repos: 'optional',
    readers: ['reviewer', 'inspector'],
    reads: [
      { agent: 'reviewer', at: 'review pass' },
      { agent: 'inspector', at: 'deep run' },
    ],
  },
]

const INSTRUCTION_ROWS: InstructionRow[] = [
  {
    id: 41,
    text: 'Name every config key a change adds in the MR description',
    target: 'tasks.texts',
    source: 'user',
    state: 'on',
  },
  {
    id: 44,
    text: 'Read the steward board before you file an issue: most are already open',
    detail: 'List `patrol issue list` first, then file only what no open issue covers.',
    target: 'issues.triage',
    source: 'area:steward',
    state: 'proposed',
    ask_off: true,
    asker: 'area:steward',
    reason: '4 duplicates filed this week',
  },
  {
    id: 37,
    text: 'Drop the legacy health endpoint once every caller moved',
    target: 'tasks.request',
    source: 'user',
    state: 'off-asked',
    ask_off: true,
    asker: 'coder',
    repo: 'lesson',
    reason: 'done in lesson !26',
    marks: [
      { repo: 'lesson', done: true, mr: 'https://git.example/lesson/-/merge_requests/26' },
      { repo: 'pictures', task: 'DEMO-101' },
    ],
  },
  {
    id: 39,
    text: 'Use ages, never clock times, in rows',
    target: '',
    source: 'user',
    state: 'off',
    rejected: 'it has no target',
  },
  {
    id: 29,
    text: 'Ask before a migration that rewrites a table',
    target: 'tasks.review',
    source: 'user',
    state: 'on',
    over: true,
    marks: [{ repo: 'lesson' }],
  },
]

const steward = testArea('steward')
const stewardArea = { ...steward, area: { ...steward.area, name: TEST_NICKS.steward } }

const member = (m: Partial<Member> & Pick<Member, 'role' | 'kind' | 'title'>): Member => ({
  what: '',
  roles: [],
  ...m,
})

const sessionOf = (name: string, item?: string): SessionRow => ({
  name,
  kind: 'step',
  state: 'running',
  busy: true,
  item,
})

export const DIRECTORY: DirectoryMember[] = [
  {
    ...member({
      role: 'steward',
      kind: 'steward',
      nick: TEST_NICKS.steward,
      title: 'Steward',
      what: 'Triages each new issue',
      roles: ['leader', 'area', 'step'],
    }),
    runs: [{ session: sessionOf('item:405:lead:1', '405'), text: 'grooms #405' }],
    inbox: 3,
    garage: 1,
  },
  {
    ...member({
      role: 'foreman',
      kind: 'pelican',
      nick: TEST_NICKS.foreman,
      title: 'Foreman',
      what: 'Runs the tasks',
      roles: ['leader', 'area'],
    }),
    runs: [],
    inbox: 0,
    garage: 0,
  },
  {
    ...member({
      role: 'planner',
      kind: 'planner',
      title: 'Planner',
      what: 'Researches and designs',
      roles: ['planner'],
    }),
    runs: [
      { session: sessionOf('DEMO-101'), text: 'DEMO-101' },
      { session: sessionOf('DEMO-102'), text: 'DEMO-102' },
    ],
    inbox: 0,
    garage: 0,
  },
  {
    ...member({
      role: 'keeper',
      kind: 'squirrel',
      title: 'Keeper',
      what: 'Watches the disk',
      roles: ['area', 'expert'],
    }),
    runs: [],
    inbox: 1,
    garage: 2,
  },
  {
    ...member({
      role: 'reconciler',
      kind: 'owl',
      nick: 'Reconciliation-worker-of-the-lesson-sandbox',
      title: 'Reconciler',
      what: 'Matches lesson entries with the printed plans, flags drift past the tolerance, files a finding per mismatch, retries stuck comparisons and keeps the sandbox lesson tidy',
      roles: ['area', 'expert', 'step'],
    }),
    runs: [],
    inbox: 2,
    garage: 1,
  },
  {
    ...member({ role: 'coder', kind: 'coder', title: 'Coder', what: 'Codes an issue or a part', roles: ['step'] }),
    runs: [
      { session: sessionOf('item:405:coder:1', '405'), text: '#405 code' },
      { session: sessionOf('item:391:coder:1', '391'), text: '#391 code' },
      { session: sessionOf('item:392:coder:1', '392'), text: '#392 code' },
    ],
    inbox: 0,
    garage: 0,
  },
  {
    ...member({ role: 'sage', kind: 'sage', title: 'Sage', what: 'Gives a second opinion', roles: ['expert'] }),
    runs: [],
    inbox: 0,
    garage: 0,
  },
  {
    ...member({ role: 'chat', kind: 'chat', title: 'Chat', what: 'A conversation with you', roles: ['chat'] }),
    runs: [],
    inbox: 0,
    garage: 0,
  },
]

const DISK: DiskClass[] = [
  { name: 'items', owner: 'keeper', bytes: 9_100_000_000, files: 4200, budget: 5_000_000_000, retention: '30d' },
  { name: 'logs', owner: 'keeper', bytes: 400_000_000, files: 90, budget: 2_000_000_000 },
]

const ago = (m: number) => now() - m * 60

const LONG_NAME = 'lesson-reconciliation-sandbox-eu-central'
const blank = (f: Fixture) => f === 'empty' || f === 'loading'

const LONG_CHECK: CheckRow = {
  name: 'work-net-gitlab-eu-central-through-the-office-vpn',
  type: 'tcp',
  target: 'gitlab.eu-central.internal.example:443 through vpn-gateway-02.office.example',
  state: 'down',
  since: minutesAgo(25),
  every: 30,
  features: ['tasks', 'reviews', LONG_NAME],
  output: LONG_TEXT,
}

const LONG_FEATURE: FeatureRow = {
  name: LONG_NAME,
  live: false,
  ready: false,
  holder: LONG_CHECK.name,
  needs: ['app', 'tasks'],
  live_checks: [LONG_CHECK.name],
  since: minutesAgo(25),
}

const LONG_JOB: Job = {
  name: 'lesson-reconciliation',
  label: 'Lesson reconciliation across every sandbox namespace',
  owner: 'keeper',
  does: [LONG_TEXT],
  state: 'error',
  every: '30m',
  error: LONG_TEXT,
  output: LONG_TEXT,
  feature: LONG_NAME,
  ran: minutesAgo(20),
}

const POWER_JOB: Job = {
  name: 'power',
  label: 'Power',
  owner: 'patrol',
  does: ['reads docker and the kind cluster'],
  state: 'ok',
  every: '30s',
  feature: 'app',
  ran: minutesAgo(1),
}

const RUNTIME_READING: Reading = {
  at: '2026-01-01T12:00:00Z',
  uptime_s: 3 * 3600 + 120,
  goroutines: 412,
  funcs: [
    { name: 'patrol.(*Patrol).ServeJiraReads', count: 118 },
    { name: 'net/http.(*conn).serve', count: 64 },
    { name: 'database/sql.(*DB).connectionOpener', count: 38 },
    { name: 'scheduler.(*Scheduler).run', count: 31 },
    { name: 'runtime.gopark', count: 22 },
    { name: 'web.(*Server).stream', count: 14 },
    { name: 'cmux.(*Client).listen', count: 9 },
  ],
  features: [
    { name: 'items', goroutines: 150 },
    { name: 'commands', goroutines: 110 },
    { name: 'web', goroutines: 60 },
    { name: '-', goroutines: 40 },
    { name: 'sessions', goroutines: 25 },
    { name: 'jobs', goroutines: 18 },
    { name: 'runner', goroutines: 9 },
  ],
  pools: {
    writer: { max: 1, open: 1, in_use: 1, idle: 0, waits: 3, wait_ms: 12 },
    read: { max: 8, open: 6, in_use: 2, idle: 4, waits: 0, wait_ms: 0 },
  },
  queries: {
    writer: [
      { label: 'items.claim', count: 1840, total_us: 9_200_000, longest_us: 410_000 },
      { label: 'tracker.Save', count: 960, total_us: 4_100_000, longest_us: 260_000 },
      { label: 'journal.Append', count: 5200, total_us: 2_600_000, longest_us: 38_000 },
      { label: 'subscription.Deliver', count: 410, total_us: 900_000, longest_us: 54_000 },
      { label: 'sessions.Touch', count: 2300, total_us: 640_000, longest_us: 9_000 },
      { label: 'mr.Snapshot', count: 120, total_us: 310_000, longest_us: 41_000 },
    ],
    read: [
      { label: 'web.(*Server).board', count: 3100, total_us: 14_800_000, longest_us: 220_000 },
      { label: 'items.List', count: 6400, total_us: 5_300_000, longest_us: 87_000 },
      { label: 'tasks.Get', count: 910, total_us: 700_000, longest_us: 22_000 },
    ],
  },
  heap_live: 38 * 1024 * 1024,
  alloc_rate: 2.1 * 1024 * 1024,
  gc_cpu: 0.014,
  busy: ['items', 'online-state'],
  writer: [
    { label: 'items.claim', age_ms: 2300, at: '2026-01-01T12:00:00Z', open: true },
    { label: 'tracker.Save', age_ms: 640, at: '2026-01-01T11:58:12Z', open: false },
    { label: 'mr.Sync', age_ms: 410, at: '2026-01-01T11:41:03Z', open: false },
    { label: 'items.claim', age_ms: 180, at: '2026-01-01T11:30:47Z', open: false },
  ],
  streams: [
    {
      routes: ['*'],
      open: 2,
      opens: 12,
      bytes: 48 * 1024 * 1024,
      first_bytes: 7 * 1024 * 1024,
      patched_opens: 8,
      patched_bytes: 600 * 1024,
      open_s: 7200,
      per_min: 349 * 1024,
      patch_bytes: 180 * 1024 * 1024,
      keys: [
        { key: 'tasks', bytes: 90 * 1024 * 1024 },
        { key: 'areas', bytes: 60 * 1024 * 1024 },
        { key: 'leaders', bytes: 14 * 1024 * 1024 },
        { key: 'issues', bytes: 9 * 1024 * 1024 },
        { key: 'reviews', bytes: 3 * 1024 * 1024 },
      ],
      wire: [
        { key: 'tasks', bytes: 40 * 1024 * 1024, sends: 2100 },
        { key: 'areas/guard', bytes: 22 * 1024 * 1024, sends: 1400 },
        { key: 'leaders/steward/812', bytes: 8 * 1024 * 1024, sends: 960 },
        { key: 'leaders', bytes: 6 * 1024 * 1024, sends: 1800 },
        { key: 'features/mr', bytes: 2 * 1024 * 1024, sends: 310 },
      ],
    },
    {
      routes: ['engine', 'mrs'],
      open: 1,
      opens: 1,
      bytes: 900 * 1024,
      first_bytes: 300 * 1024,
      patched_opens: 0,
      patched_bytes: 0,
      open_s: 3600,
      per_min: 10 * 1024,
      patch_bytes: 2 * 1024 * 1024,
      keys: [{ key: 'leaders', bytes: 2 * 1024 * 1024 }],
      wire: [{ key: 'leaders/steward/812', bytes: 2 * 1024 * 1024, sends: 90 }],
    },
  ],
  stream_per_min: 710 * 1024,
  builds: {
    count: 214,
    last: { took_us: 38_000, at: '2026-01-01T11:58:00Z' },
    worst: {
      took_us: 1_039_000,
      at: '2026-01-01T11:20:00Z',
      sections: [
        { name: 'areas', took_us: 878_000 },
        { name: 'issues', took_us: 96_000 },
        { name: 'encode', took_us: 400 },
      ],
    },
  },
}

const holdAt = (label: string, age_ms: number, minutes: number): Reading['writer'][number] => ({
  label,
  age_ms,
  at: new Date(Date.parse('2026-01-01T12:00:00Z') - minutes * 60000).toISOString(),
  open: false,
})

function tabSections(...rows: [commits: number, perCommit: number][]): TabReading['commits']['sections'] {
  return (['issues', 'tasks', 'reviews', 'patrol', 'shell'] as const).map((id, i) => ({
    id,
    commits: rows[i]?.[0] ?? 0,
    perCommit: rows[i]?.[1] ?? 0,
  }))
}

const RUNTIME_TAB: TabReading = {
  commits: {
    perMin: 14,
    commits: 60,
    top: [
      ['Age', 412],
      ['Row', 236],
      ['Critter', 118],
      ['Tile', 64],
      ['Section', 31],
      ['Cmd', 12],
    ],
    sections: tabSections([214, 18.4], [96, 7.2], [0, 0], [742, 11], [1038, 9.6]),
  },
  unsent: 2,
  drafts: { count: 3, bytes: 1.4 * 1024 * 1024 },
}

// The tab's own numbers for each fixture: made up, never read from this browser.
export function patrolTab(f: Fixture): TabReading {
  if (f === 'empty') {
    const commits = { perMin: 0, commits: 0, top: [], sections: tabSections() }
    return { commits, unsent: 0, drafts: { count: 0, bytes: 0 } }
  }
  if (f !== 'long') return RUNTIME_TAB
  return {
    commits: {
      perMin: 12480.5,
      commits: 60,
      top: RUNTIME_TAB.commits.top.map(([name, n]) => [LONG_NAME + '.' + name, n * 100]),
      sections: tabSections([748830, 1240.5], [128400, 980.2], [96000, 812.4], [748830, 2048.9], [748830, 4096.1]),
    },
    unsent: 128,
    drafts: { count: 1024, bytes: 3.2 * 1024 * 1024 * 1024 },
  }
}

// What the Runtime body draws for each fixture: no reading yet, a refused read, or a reading shaped by it.
export function patrolRuntime(f: Fixture): { reading: Reading | null; err: string } {
  const r = RUNTIME_READING
  switch (f) {
    case 'loading':
      return { reading: null, err: '' }
    case 'failing':
      return { reading: null, err: '503 Service Unavailable' }
    case 'empty':
      return {
        reading: {
          ...r,
          writer: [],
          busy: [],
          streams: [],
          stream_per_min: 0,
          builds: { count: 0 },
          funcs: r.funcs.slice(0, 3),
          features: [
            { name: 'items', goroutines: 20 },
            { name: '-', goroutines: 10 },
          ],
          goroutines: 30,
          queries: { writer: [], read: [] },
        },
        err: '',
      }
    case 'long':
      return {
        reading: {
          ...r,
          writer: [
            {
              label: LONG_NAME + '.reconcileEverySandboxNamespaceAndWaitForTheLesson',
              age_ms: 41000,
              at: '2026-01-01T11:59:19Z',
              open: true,
            },
            holdAt(LONG_NAME + '.syncEveryMergeRequestSnapshot', 12400, 4),
            holdAt('tracker.Save', 8700, 9),
            holdAt('items.claim', 2300, 15),
            holdAt('mr.Sync', 1100, 22),
            holdAt('tracker.Save', 640, 31),
            holdAt('items.claim', 410, 47),
            holdAt('mr.Sync', 180, 58),
          ],
          busy: ['items', 'online-state', 'mr-flows', 'release-rows', LONG_NAME],
          streams: [
            ...r.streams,
            ...['tasks', 'patrol', 'mrs', 'releases', 'reviews', 'knowledge'].map((route, i) => ({
              routes: [LONG_NAME + '/' + route, 'patrol'],
              open: 0,
              opens: i + 1,
              bytes: (i + 1) * 64 * 1024,
              first_bytes: (i + 1) * 4 * 1024,
              patched_opens: i,
              patched_bytes: i * 2 * 1024,
              open_s: 600,
              per_min: (i + 1) * 6 * 1024,
              patch_bytes: (i + 1) * 128 * 1024,
              keys: [{ key: LONG_NAME, bytes: (i + 1) * 128 * 1024 }],
              wire: [{ key: 'features/' + LONG_NAME, bytes: (i + 1) * 128 * 1024, sends: (i + 1) * 40 }],
            })),
          ],
          funcs: r.funcs.map(x => ({ ...x, name: 'github.example/lesson/' + LONG_NAME + '.' + x.name })),
          queries: Object.fromEntries(
            Object.entries(r.queries).map(([pool, list]) => [
              pool,
              list.map(q => ({ ...q, label: 'github.example/lesson/' + LONG_NAME + '.' + q.label })),
            ]),
          ),
          builds: {
            ...r.builds,
            worst: {
              took_us: 41_000_000,
              at: '2026-01-01T11:20:00Z',
              sections: ['areas', 'issues', 'tasks', 'reviews', 'events', 'encode', 'unmarshal'].map((name, i) => ({
                name: LONG_NAME + '.' + name,
                took_us: (7 - i) * 3_000_000,
              })),
            },
          },
          heap_live: 2.4 * 1024 * 1024 * 1024,
          alloc_rate: 640 * 1024 * 1024,
          gc_cpu: 0.38,
        },
        err: '',
      }
    case 'waiting':
      return {
        reading: {
          ...r,
          pools: {
            writer: { max: 1, open: 1, in_use: 1, idle: 0, waits: 1840, wait_ms: 96000 },
            read: { max: 8, open: 8, in_use: 8, idle: 0, waits: 212, wait_ms: 5400 },
          },
          writer: [
            { label: 'tracker.Save', age_ms: 8700, at: '2026-01-01T11:59:51Z', open: true },
            holdAt('items.claim', 5200, 6),
          ],
        },
        err: '',
      }
    default:
      return { reading: r, err: '' }
  }
}

const captureAt = (i: number) => new Date(Date.UTC(2026, 0, 1, 12, 0) - i * 26 * 60_000).toISOString()
const captureName = (i: number) => captureAt(i).replace(/[-:]/g, '').slice(0, 15) + 'Z-slow-board'

const CAPTURE_POOLS: PoolDiff[] = [
  { pool: 'read', field: 'InUse', cur: 2, prev: 1, delta: 1 },
  { pool: 'read', field: 'WaitCount', cur: 5, prev: 3, delta: 2 },
  { pool: 'writer', field: 'InUse', cur: 1, prev: 1, delta: 0 },
  { pool: 'writer', field: 'WaitCount', cur: 25, prev: 10, delta: 15 },
  { pool: 'writer', field: 'WaitDuration', cur: 9_000_000_000, prev: 2_000_000_000, delta: 7_000_000_000 },
]

const captureGroups = (long: boolean): Group[] => [
  {
    count: 14,
    wait: 'select',
    db_wait: true,
    stack: [
      'database/sql.(*DB).conn',
      '\t/usr/local/go/src/database/sql/sql.go:1371',
      long
        ? 'github.example/lesson/' + LONG_NAME + '.reconcileEverySandboxNamespace'
        : 'patrol/internal/tracker.(*Store).Save',
      '\t/app/internal/tracker/store.go:204',
      'created by net/http.(*Server).Serve',
    ],
  },
  {
    count: 31,
    wait: 'chan receive',
    db_wait: false,
    stack: ['patrol/internal/scheduler.(*Scheduler).run', '\t/app/scheduler.go:88'],
  },
  { count: 9, wait: 'IO wait', db_wait: false, stack: ['net.(*netFD).Read', '\t/usr/local/go/src/net/fd_posix.go:55'] },
]

// What the captures block draws for each fixture: loading, a refused read, none, one without a diff, or several.
export function patrolCaptures(f: Fixture): { list: Entry[] | null; opened: Opened | null; err: string } {
  const entry = (i: number, reason = 'slow-board'): Entry => ({ name: captureName(i), at: captureAt(i), reason })
  const open = (i: number, over: Partial<Opened> = {}): Opened => ({
    ...entry(i),
    against: entry(i + 1, f === 'long' ? 'slow-board ' + LONG_NAME : 'slow-board'),
    pools: CAPTURE_POOLS,
    groups: captureGroups(f === 'long'),
    ...over,
  })
  switch (f) {
    case 'loading':
      return { list: null, opened: null, err: '' }
    case 'failing':
      return { list: null, opened: null, err: '503 Service Unavailable' }
    case 'empty':
      return { list: [], opened: null, err: '' }
    case 'waiting':
      return {
        list: [entry(0)],
        opened: open(0, { against: undefined, pools: CAPTURE_POOLS.map(p => ({ ...p, prev: 0, delta: 0 })) }),
        err: '',
      }
    case 'long':
      return {
        list: Array.from({ length: 8 }, (_, i) => entry(i, i % 2 ? 'slow-board ' + LONG_NAME : 'slow-board')),
        opened: open(0),
        err: '',
      }
    default:
      return { list: [entry(0), entry(1), entry(2)], opened: open(0), err: '' }
  }
}

function patrolChecks(f: Fixture): CheckRow[] {
  if (blank(f)) return []
  if (f === 'long') return [...STATE_CHECKS, LONG_CHECK]
  if (f === 'failing')
    return STATE_CHECKS.map(c => ({
      ...c,
      state: 'down',
      since: minutesAgo(6),
      output: c.output ?? (c.target ?? c.name) + ': connection refused',
    }))
  if (f === 'waiting') return STATE_CHECKS.map(c => (c.state === 'down' ? { ...c, resting: minutesAgo(3) } : c))
  return STATE_CHECKS
}

const dockerFeature = (ready: boolean, over: Partial<FeatureRow> = {}): FeatureRow => ({
  name: 'docker',
  live: true,
  ready,
  needs: ['app'],
  since: minutesAgo(90),
  ...over,
})

function patrolFeatures(f: Fixture): FeatureRow[] {
  if (blank(f)) return []
  if (f === 'long') return [...STATE_FEATURES, dockerFeature(true), LONG_FEATURE]
  if (f === 'failing')
    return [
      ...STATE_FEATURES.map(x =>
        x.name === 'app' || x.name === 'page'
          ? x
          : { ...x, live: false, ready: false, holder: x.live_checks?.at(-1) ?? x.ready_checks?.[0] ?? x.holder },
      ),
      dockerFeature(false, { holder: 'docker' }),
    ]
  if (f === 'waiting')
    return [
      ...STATE_FEATURES.map(x =>
        x.name === 'app' || x.name === 'page' || x.name === 'issues'
          ? x
          : { ...x, live: true, ready: false, holder: x.holder ?? 'work-net' },
      ),
      dockerFeature(false, { asleep: true }),
    ]
  return [...STATE_FEATURES, dockerFeature(true)]
}

function patrolJobs(f: Fixture): Job[] {
  const jobs = [...STATE_JOBS, POWER_JOB]
  if (blank(f)) return []
  if (f === 'long') return [...jobs, LONG_JOB]
  if (f === 'failing')
    return jobs.map((j): Job => ({
      ...j,
      state: 'error',
      paused: false,
      error: j.error ?? j.label + ': exit status 1',
    }))
  if (f === 'waiting')
    return jobs.map((j): Job => (j.state === 'running' ? j : { ...j, state: 'held', paused: true, net: true }))
  return jobs
}

const LONG_CAUSE: Cause = {
  kind: 'check',
  what: 'check ' + LONG_CHECK.name,
  why: LONG_TEXT,
  since: minutesAgo(25),
  fix: { kind: 'check', name: LONG_CHECK.name, how: LONG_TEXT },
  items: [{ kind: 'feature', name: LONG_NAME, why: LONG_TEXT }],
}

function patrolCauses(f: Fixture): Cause[] {
  if (blank(f)) return []
  if (f === 'long') return [LONG_CAUSE, ...PAGE_CAUSES]
  if (f === 'waiting') return PAGE_CAUSES.slice(0, 1)
  if (f === 'failing')
    return [
      ...PAGE_CAUSES,
      {
        id: 'docker',
        kind: 'problem',
        what: 'docker',
        why: 'start docker: exit 1',
        fix: { kind: 'none', how: 'Start Docker Desktop, then turn auto on.' },
      },
    ]
  return PAGE_CAUSES
}

function patrolCommands(f: Fixture): CommandRow[] {
  const home: CommandRow = { cmd: 'home', target: 'DEMO-101', state: 'running', ts: minutesAgo(1) }
  if (blank(f)) return []
  if (f === 'long') return [{ ...home, cmd: 'refresh', target: LONG_NAME }]
  if (f === 'failing') return [home, ...failedCommands(2)]
  if (f === 'waiting')
    return [
      home,
      { cmd: 'refresh', target: 'mrs', state: 'queued', ts: now() },
      { cmd: 'reset', state: 'running', detail: 'Dropping classes · 3 of 5', ts: now() },
    ]
  return [home]
}

const NAMESPACES = [
  { name: 'pictures', pods: 4, not_ready: 0 },
  { name: 'scratch', pods: 1, not_ready: 1 },
]

const USAGE: DockerUsageView = {
  up: true,
  at: minutesAgo(1),
  running: 3,
  stopped: 1,
  foreign: [{ name: 'redis-dev', image: 'redis:7', since: minutesAgo(240) }],
  cpu: 12.5,
  mem: 1_300_000_000,
  mem_limit: 8_000_000_000,
  kind_cpu: 4.2,
  kind_mem: 650_000_000,
  kind_nodes: 2,
  namespaces: { state: 'up', rows: NAMESPACES },
}

const DOCKER_DISK: DockerDiskView = {
  up: true,
  at: minutesAgo(10),
  rows: [
    { type: 'images', size: 12_400_000_000, reclaimable: 3_100_000_000, percent: 25, active: 9, total: 14 },
    { type: 'containers', size: 220_000_000, reclaimable: 0, percent: 0, active: 3, total: 4 },
    { type: 'local volumes', size: 2_600_000_000, reclaimable: 900_000_000, percent: 34, active: 2, total: 5 },
    { type: 'build cache', size: 5_000_000_000, reclaimable: 5_000_000_000, active: 0, total: 61 },
  ],
}

type Power = Pick<Board, 'power' | 'docker_usage' | 'docker_disk' | 'devkubes'>

// Docker and the kind cluster: awake, failing to start, waking with the cluster waiting on it, not configured, not read.
function patrolPower(f: Fixture): Power {
  const { devkube } = kitRows(f)
  const docker: PowerUnit = {
    name: 'docker',
    on: true,
    managed: true,
    needs: ['DEMO-101', 'kind'],
    idle: 1800,
    containers: 3,
  }
  const kind: PowerUnit = {
    name: 'kind',
    on: true,
    cluster: 'dev',
    managed: true,
    needs: ['devkube pictures'],
    idle: 600,
    nodes_up: 1,
    nodes: 2,
  }
  const unset = (name: string): PowerUnit => ({ name, on: false, managed: false })
  const gauge: PowerUnit = {
    name: 'gauge',
    on: true,
    managed: false,
    switch: true,
    by: 'user',
    at: minutesAgo(10),
  }
  switch (f) {
    case 'failing':
      return {
        power: {
          units: [
            {
              ...docker,
              needs: ['DEMO-101'],
              containers: undefined,
              verb: 'start',
              retry_at: now() + 240,
              error: 'start docker: exit 1',
            },
            { ...kind, needs: [], nodes_up: 0 },
            { ...gauge, error: 'gauge answered 429; turn the switch off and on to read again' },
          ],
        },
        docker_usage: {
          ...USAGE,
          use_error: 'docker stats: exit 1',
          error: 'docker ps: permission denied',
          namespaces: { state: 'down', error: 'kubectl get ns: connection refused' },
        },
        docker_disk: { up: true, at: minutesAgo(5), error: 'docker system df: timed out after 30s' },
        devkubes: [devkube],
      }
    case 'waiting':
      return {
        power: {
          units: [
            { ...docker, moving: 'starting', moved_at: minutesAgo(1) },
            { ...kind, nodes_up: 0 },
            { ...gauge, on: false },
          ],
        },
        docker_usage: { ...USAGE, up: false },
        docker_disk: { up: false },
        devkubes: [devkube],
      }
    case 'long':
      return {
        power: {
          units: [
            { ...docker, needs: ['DEMO-101', 'DEMO-105', 'DEMO-106', 'kind'] },
            {
              ...kind,
              cluster: LONG_NAME,
              needs: ['devkube ' + devkube.namespace, 'devkube pictures', 'devkube lesson'],
            },
            gauge,
          ],
        },
        docker_usage: {
          ...USAGE,
          foreign: [
            {
              name: LONG_NAME + '-postgres',
              image: 'registry.example/lesson/reconciliation-postgres:16.4-alpine-with-extensions',
              since: minutesAgo(300),
            },
          ],
          namespaces: { state: 'up', rows: [...NAMESPACES, { name: LONG_NAME, pods: 12, not_ready: 3 }] },
        },
        docker_disk: DOCKER_DISK,
        devkubes: [devkube],
      }
    case 'empty':
      return {
        power: { units: [unset('docker'), unset('kind'), { ...unset('gauge'), switch: true }] },
        devkubes: [],
      }
    case 'loading':
      return {}
  }
  return { power: { units: [docker, kind, gauge] }, docker_usage: USAGE, docker_disk: DOCKER_DISK, devkubes: [devkube] }
}

// The critical pending reloads Hold draws: one naming the issue whose land asked for it, one without.
export const HOLD_RELOADS: NonNullable<Board['reload']>[] = [
  { since: ago(10), issue: 405, critical: true },
  { since: ago(10), critical: true },
]

// An hour of samples with a gap, the processes now and at the worst minute; none sampled yet.
function patrolMachine(f: Fixture): Board['machine'] {
  if (f === 'loading') return undefined
  if (blank(f)) return { samples: [], now: [] }
  const gib = 1 << 30
  const samples = Array.from({ length: 60 }, (_, i) => {
    const at = now() - (59 - i) * 60
    if (i === 31) return { at, host: false }
    const w = (Math.sin(i / 6) + 1) / 2
    return {
      at,
      host: true,
      tiers: [
        { label: 'P', active: 0.15 + 0.7 * w },
        { label: 'S', active: 0.1 + 0.2 * w },
      ],
      ram_used: (20 + 4 * w) * gib,
      ram_total: 32 * gib,
      swap_used: (1 + w) * gib,
      swap_total: 4 * gib,
      cpu_temp: 48 + 22 * w,
      sys_power: 9 + 30 * w,
    }
  })
  const procs = [
    { pid: 88, cpu: 4, rss: 3 * gib, footprint: 19 * gib, over: true, command: '/usr/libexec/fseventsd' },
    {
      pid: 4120,
      cpu: 182,
      rss: 3 * gib,
      footprint: 7 * gib,
      command: 'node /w/node_modules/.bin/vitest run',
      owner: 'item',
      item: 2087,
      step: 'checks',
    },
    { pid: 811, cpu: 61, rss: gib / 2, footprint: gib, command: 'patrol run', owner: 'patrol' },
    { pid: 3002, cpu: 12, rss: gib / 4, command: '/Applications/Slack.app/Contents/MacOS/Slack' },
  ]
  return { samples, now: procs, worst: { at: now() - 1500, cpu: 87, procs: procs.slice(0, 3) } }
}

// The disk classes: past budget, a long name, a report-only one, none sampled yet.
function patrolDisk(f: Fixture): DiskClass[] {
  if (blank(f)) return []
  if (f === 'long')
    return [
      ...DISK,
      {
        name: 'items-' + LONG_NAME,
        owner: 'keeper',
        bytes: 1_200_000_000,
        files: 120_000,
        budget: 5_000_000_000,
        retention: '30d',
        growth: 40_000_000,
      },
    ]
  if (f === 'failing') return DISK.map(c => ({ ...c, bytes: c.budget * 2, growth: 600_000_000 }))
  if (f === 'waiting')
    return [
      ...DISK,
      {
        name: 'transcripts',
        owner: 'keeper',
        bytes: 3_000_000_000,
        files: 900,
        budget: 1_000_000_000,
        report_only: true,
        growth: -20_000_000,
      },
    ]
  return DISK.map(c => ({ ...c, growth: c.name === 'items' ? 120_000_000 : 0 }))
}

const CLEANUP: CleanupClass[] = [
  {
    feature: 'issues',
    class: 'issues',
    what: 'settled issues with their rows',
    count: 38,
    bytes: 42_000_000,
    settled: true,
  },
  { feature: 'reviews', class: 'reviews', what: 'settled reviews with their rows', count: 0, bytes: 0, settled: true },
  { feature: 'tasks', class: 'tasks', what: 'done or dropped tasks', count: 3, bytes: 8_000_000, on_request: true },
]

// The reclaim classes: counted, one empty, none counted yet.
function patrolCleanup(f: Fixture): CleanupClass[] {
  return blank(f) ? [] : CLEANUP
}

// What a fresh start drops and keeps; none counted yet when blank.
function patrolReset(f: Fixture): ResetPlan | undefined {
  if (blank(f)) return undefined
  return {
    classes: CLEANUP,
    stays: [
      { what: 'tasks', count: 4 },
      { what: 'open issues', count: 11 },
      { what: 'open reviews', count: 6 },
      { what: 'open Next items', count: 9 },
      { what: 'worktrees of open issues, parts and reviews', count: 5 },
    ],
    snapshot: '/work/_tasks/backup/patrol-fresh-2026-11-17.db',
    copies: 3,
  }
}

const SECURITY_ROWS: Security['results'] = [
  { id: 'gitleaks', area: 'guard', what: 'No secret in the tracked files', ok: true },
  {
    id: 'settings-deny',
    area: 'guard',
    what: 'The settings deny every write to .claude/',
    ok: false,
    detail: '.claude/settings.json allows Write(.claude/**)',
  },
  {
    id: 'netrc',
    area: 'guard',
    what: 'No token sits in a plain file',
    ok: false,
    global: true,
    detail: '~/.netrc holds a token',
  },
]

function patrolSecurity(f: Fixture): Security {
  if (blank(f)) return { ok: 0, failed: 0, global: 0, results: [] }
  let results = SECURITY_ROWS
  if (f === 'long') results = SECURITY_ROWS.map(r => ({ ...r, what: r.what + ' · ' + LONG_TEXT, detail: LONG_TEXT }))
  if (f === 'failing')
    results = SECURITY_ROWS.map(r => ({ ...r, ok: false, detail: r.detail ?? 'a secret in docs/setup.md' }))
  const bad = results.filter(r => !r.ok)
  return {
    ts: minutesAgo(30),
    ok: results.length - bad.length,
    failed: bad.filter(r => !r.global).length,
    global: bad.filter(r => r.global).length,
    results,
  }
}

const hoursOn = (h: number) => now() + h * 3600

const WORK_ACCOUNT: AccountUsage = {
  profile: 'work',
  account: '3f2a9c1e-0b7d-4c55-9a1e-6d2f8b4c7e90',
  state: 'ok',
  threshold: 80,
  windows: [
    { name: '5h', percent: 42, resets_at: hoursOn(3) },
    { name: '7d', percent: 61, resets_at: hoursOn(70) },
  ],
}

const OWN_ACCOUNT: AccountUsage = {
  profile: 'patrol',
  account: 'dir:/Users/dev/.claude-patrol-profile/accounts/primary',
  state: 'near',
  threshold: 80,
  windows: [
    { name: '5h', percent: 84, resets_at: hoursOn(1) },
    { name: '7d', percent: 55, seen_at: hoursOn(-3) },
    { name: 'opus', percent: 70, resets_at: hoursOn(-1), reset: true },
  ],
}

// The accounts: under their threshold, near it, rejected with the work it holds, a long name, none seen yet.
function patrolAccounts(f: Fixture): AccountUsage[] {
  if (blank(f)) return []
  if (f === 'failing')
    return [
      {
        ...WORK_ACCOUNT,
        state: 'rejected',
        rejected_until: hoursOn(2),
        windows: [{ name: '5h', percent: 100, status: 'rejected', resets_at: hoursOn(2) }, WORK_ACCOUNT.windows[1]],
        held: [
          { feature: 'tasks', steps: 3 },
          { feature: 'issues', steps: 1 },
        ],
      },
      OWN_ACCOUNT,
    ]
  if (f === 'waiting') return [OWN_ACCOUNT, { ...WORK_ACCOUNT, state: 'near', windows: [{ name: '5h', percent: 81 }] }]
  if (f === 'long')
    return [
      { ...WORK_ACCOUNT, profile: 'work-' + LONG_NAME },
      { ...OWN_ACCOUNT, windows: [...OWN_ACCOUNT.windows, { name: 'opus-weekly-shared', percent: 12 }] },
      { profile: 'fresh', state: 'ok', threshold: 0, windows: [] },
    ]
  return [WORK_ACCOUNT, OWN_ACCOUNT]
}

const daysAgo = (d: number) => minutesAgo(d * 24 * 60)

const HUNT_FOUND: HuntRun = {
  id: 3,
  state: 'done',
  packages: ['app/internal/bus'],
  lines: 4000,
  head: 'a4b2e01c55',
  at: daysAgo(5),
  ended: daysAgo(5),
  run: 2790,
  result: 'findings',
  tokens: 184_000,
  issues: [212, 214],
}
const HUNT_CLEAN: HuntRun = {
  id: 2,
  state: 'done',
  packages: ['app/features/pins'],
  lines: 1180,
  head: '91c0d3e2fa',
  at: daysAgo(12),
  ended: daysAgo(12),
  run: 2641,
  result: 'clean',
  tokens: 96_000,
}

const unread = (name: string, n: number) => ({ name, files: 4 + n, lines: 640 + n * 310, read: 0 })

// The mechanic's bug hunt: none yet, one running, one failed, one queued, else the next one due.
function patrolHunt(f: Fixture): HuntView {
  const names = ['area', 'gate', 'store', 'jobs', 'roster', 'session', 'tracker', 'vitals', 'web', 'cli', 'icon']
  const unchecked = names.map((n, i) => unread('app/internal/' + n, i))
  if (blank(f)) return { limit: 4000, last: [], checked: [], unchecked }
  const view: HuntView = {
    limit: 4000,
    next: hoursOn(48),
    last: [HUNT_FOUND, HUNT_CLEAN],
    checked: [
      { name: 'app/internal/bus', files: 14, lines: 9200, read: 6, hunt: HUNT_FOUND },
      { name: 'app/features/pins', files: 3, lines: 1180, read: 3, hunt: HUNT_CLEAN },
    ],
    unchecked,
  }
  const packages = ['app/internal/area']
  const open: HuntRun = { id: 4, state: 'queued', packages, lines: 3870, head: 'c81d9f04b7', at: minutesAgo(6) }
  if (f === 'failing')
    return {
      ...view,
      last: [
        { ...open, state: 'failed', ended: daysAgo(2), run: 2831, result: 'timeout', tokens: 41_000 },
        ...view.last,
      ],
    }
  if (f === 'waiting') return { ...view, open }
  if (f === 'long') {
    const name = 'ui/src/features/' + LONG_NAME
    return {
      ...view,
      open: { ...open, state: 'running', started: minutesAgo(5), run: 2831, packages: [name, ...packages] },
      checked: [{ ...view.checked[0], name }, ...view.checked],
      unchecked: [unread(name + '-next', 9), ...unchecked],
    }
  }
  return view
}

// The tasks feature's usage check reads the work account: rejected, it holds two steps and a part waits on the feature.
export const ENGINE_BOARD: Board = {
  ...ACTIVITY_BOARD,
  features: withManifest(
    ENGINE_FEATURES.map(f => (f.name === 'tasks' ? { ...f, profile: 'work' } : f)),
    [...STATE_JOBS, ...PATROL_JOBS],
  ),
  jobs: [...STATE_JOBS, ...PATROL_JOBS],
  sessions: SESSIONS.slice(0, 1),
  power: {
    units: [
      { name: 'docker', on: true, managed: true, containers: 3 },
      { name: 'kind', on: true, managed: true, cluster: 'dev' },
    ],
  },
  tasks: [
    {
      key: 'DEMO-101',
      summary: KIT_TASK.summary,
      stage: 'parts',
      parts: [
        flow(312, 'part', 'Retry the poster', { state: 'waiting', waiting: { reason: WaitFeature, ref: 'tasks' } }),
      ],
    },
  ],
  accounts: [
    {
      ...WORK_ACCOUNT,
      state: 'rejected',
      rejected_until: hoursOn(2),
      windows: [{ name: '5h', percent: 100, status: 'rejected', resets_at: hoursOn(2) }, WORK_ACCOUNT.windows[1]],
      held: [{ feature: 'tasks', steps: 2 }],
    },
  ],
}

const fact = (repo: string, over: Partial<RepoFact> = {}): RepoFact => ({
  repo,
  path: '/w/repos/' + repo,
  default: 'main',
  branch: 'main',
  dirty: false,
  off_default: false,
  behind: 0,
  registered: true,
  kind: 'service',
  tags: ['go'],
  description: 'The ' + repo + ' service',
  limits: [],
  worktrees: [],
  depends: [],
  at: minutesAgo(3),
  ...over,
})

const REPO_FACTS: RepoFact[] = [
  fact('acme/pictures', {
    depends: ['acme/lesson'],
    worktrees: [
      {
        path: '/w/repos/acme/pictures/.claude/worktrees/DEMO-101',
        branch: 'DEMO-101',
        owner: 'DEMO-101',
        ref: '',
        task: 'DEMO-101',
        devkube: 'pictures',
      },
    ],
  }),
  fact('patrol', { kind: 'tool', tags: ['go', 'ts'] }),
  fact('acme/lesson', { behind: 2 }),
  fact('acme/gateway', { kind: '', tags: [], description: '' }),
]

// The repos: synced, behind, dirty, off default, an error, no checkout, a long name and more than a page of them.
function patrolRepos(f: Fixture): RepoFact[] {
  if (blank(f)) return []
  if (f === 'long')
    return [
      fact('acme/' + LONG_NAME + '-service', {
        branch: 'DEMO-105-retry-budget-for-the-poster-client-with-backoff',
        off_default: true,
        description: LONG_TEXT,
        tags: ['go', 'grpc', 'postgres', 'kafka', 'pictures', 'lesson'],
        limits: [LONG_TEXT],
      }),
      ...REPO_FACTS,
      ...Array.from({ length: 6 }, (_, i) => fact('acme/service-' + (i + 1))),
    ]
  if (f === 'failing')
    return [
      fact('acme/pictures', { error: 'git status: not a git repository' }),
      fact('acme/lesson', { no_checkout: true }),
      fact('acme/gateway', { dirty: true, off_default: true, branch: 'hotfix', behind: 4 }),
      fact('patrol', { kind: 'tool' }),
    ]
  if (f === 'waiting') return REPO_FACTS.map(r => ({ ...r, behind: r.behind + 3, dirty: r.repo === 'acme/pictures' }))
  return REPO_FACTS
}

function patrolInstructions(f: Fixture): Pick<Board, 'instructions' | 'instruction_use' | 'instruction_targets'> {
  const board = {
    instructions: INSTRUCTION_ROWS,
    instruction_use: INSTRUCTION_USE,
    instruction_targets: INSTRUCTION_TARGETS,
  }
  if (blank(f)) return { ...board, instructions: [], instruction_use: [] }
  if (f === 'long')
    return {
      ...board,
      instructions: [
        {
          ...INSTRUCTION_ROWS[0],
          id: 51,
          text: LONG_TEXT,
          detail: LONG_TEXT,
          marks: [{ repo: 'acme/' + LONG_NAME }],
        },
        ...INSTRUCTION_ROWS,
      ],
    }
  if (f === 'failing')
    return { ...board, instruction_use: INSTRUCTION_USE.map(u => ({ ...u, used: 9000, over: true })) }
  if (f === 'waiting') return { ...board, instructions: INSTRUCTION_ROWS.filter(w => w.state !== 'on') }
  return board
}

const areaAs = (agent: string, kind: string) => {
  const a = testArea(agent)
  return { ...a, area: { ...a.area, critter: { kind, name: agent } } }
}

const PATROL_AREAS = [areaAs('keeper', 'squirrel'), areaAs('curator', 'owl'), stewardArea]

const OPEN_DELIVERIES = PAGE_DELIVERIES.filter(d => d.state === 'queued' || d.state === 'delivered')

// The open deliveries: one stuck, all stuck at their limit, all queued, none, and null while loading.
export function patrolDeliveries(f: Fixture): DeliveryRow[] | null {
  if (f === 'loading') return null
  if (f === 'empty') return []
  if (f === 'long')
    return OPEN_DELIVERIES.map(d => ({ ...d, recipient: d.recipient + '-' + LONG_NAME, body: LONG_TEXT }))
  if (f === 'failing')
    return OPEN_DELIVERIES.map(d => ({ ...d, stuck: true, attempts: d.limit, transport: 'queued', state: 'queued' }))
  if (f === 'waiting') return OPEN_DELIVERIES.map(d => ({ ...d, transport: 'queued', state: 'queued' }))
  return OPEN_DELIVERIES
}

// The Deliveries page's rows: the open ones and those settled, failed and cancelled in the last day; null while loading.
export function pageDeliveries(f: Fixture): DeliveryRow[] | null {
  if (f === 'loading') return null
  if (f === 'empty') return []
  if (f === 'long')
    return Array.from({ length: 6 }, (_, k) =>
      PAGE_DELIVERIES.map(d => ({
        ...d,
        id: d.id + 100 * k,
        recipient: d.recipient + '-' + LONG_NAME,
        body: LONG_TEXT,
      })),
    ).flat()
  return PAGE_DELIVERIES
}

// The page's rows repeated with distinct ids until they pass the 30-row cap.
const pastCap = <T extends { id: number }>(rows: T[]): T[] =>
  Array.from({ length: Math.floor(30 / rows.length) + 1 }, (_, k) =>
    rows.map(r => ({ ...r, id: r.id + 100 * k })),
  ).flat()

export const manyDeliveries = (): DeliveryRow[] => pastCap(PAGE_DELIVERIES)

export const manySubscriptions = (): SubscriptionRow[] => pastCap(PAGE_SUBSCRIPTIONS)

// The Subscriptions page's rows: open, fixed, failed and closed ones; null while loading.
export function pageSubscriptions(f: Fixture): SubscriptionRow[] | null {
  if (f === 'loading') return null
  if (f === 'empty') return []
  if (f === 'long')
    return Array.from({ length: 7 }, (_, k) =>
      PAGE_SUBSCRIPTIONS.map(s => ({
        ...s,
        id: s.id + 100 * k,
        subscriber: s.subscriber + '-' + LONG_NAME,
        filter: LONG_TEXT,
      })),
    ).flat()
  return PAGE_SUBSCRIPTIONS
}

// The config view; null while it loads or when it fails.
export function patrolConfig(f: Fixture): ConfigView | null {
  if (f === 'loading' || f === 'failing') return null
  if (f === 'empty') return KIT_CONFIG_EMPTY
  if (f === 'long')
    return {
      ...KIT_CONFIG,
      file: '/Users/demo/projects/' + LONG_NAME + '/patrol/config.yml',
      sections: [
        ...KIT_CONFIG.sections,
        {
          name: 'features.' + LONG_NAME,
          rows: [
            { key: 'power.start', value: LONG_TEXT, set: true },
            { key: 'checks.' + LONG_CHECK.name, value: '30s', set: false },
          ],
        },
      ],
    }
  return KIT_CONFIG
}

const KIT_FACT: DeckLine = { text: '2 runs today' }
const KIT_TIP: DeckLine = {
  text: 'A groomed issue with a size and a done-when list lands in one round instead of three',
  sub: 'tip',
}

// A deck of a fact and a tip, the fact first or the tip first; an away or off scene says the first line.
export const KIT_DECK: Say[] = toSays([KIT_FACT, KIT_TIP])
export const KIT_DECK_TIP: Say[] = toSays([KIT_TIP, KIT_FACT])

const BOARDS = new Map<string, Board>()

// The board Patrol's blocks draw on, one per fixture and roster: the roster's first role has a deck.
export function patrolBoard(f: Fixture): Board {
  const role = members()[0]?.role ?? ''
  const key = f + ':' + role
  const known = BOARDS.get(key)
  if (known) return known
  const b = { ...baseBoard(f), decks: role ? { [role]: [KIT_FACT, KIT_TIP] } : undefined }
  BOARDS.set(key, b)
  return b
}

// The board of `role`'s page in a scene: idle ended a minute ago, away past AWAY_MS, off with its feature not live.
export function memberBoard(f: Fixture, role: string, scene: 'idle' | 'away' | 'off'): Board {
  const b = patrolBoard(f)
  const card = b.areas?.find(a => a.area.agent === role) ?? testArea(role)
  const ended = now() - (scene === 'away' ? AWAY_MS / 1000 + 60 : 60)
  const output = { result: 'clean', report: '' }
  const run: Run = { id: 1, area: role, kind: 'deep', started: ended - 60, ended, result: 'clean', output, outcome: {} }
  const page = LEADER_PAGE[role] ?? role
  return {
    ...b,
    areas: [...(b.areas ?? []).filter(a => a !== card), { ...card, runs: [run] }],
    features: [...(b.features ?? []).filter(x => x.name !== page), ...(scene === 'off' ? [feature(page, false)] : [])],
    sessions: [],
    decks: { [role]: scene === 'idle' ? [KIT_FACT, KIT_TIP] : [KIT_TIP, KIT_FACT] },
  }
}

function baseBoard(f: Fixture): Board {
  const facts = patrolRepos(f)
  return testBoard({
    features: withManifest(patrolFeatures(f), patrolJobs(f)),
    checks: patrolChecks(f),
    jobs: patrolJobs(f),
    causes: patrolCauses(f),
    commands: patrolCommands(f),
    ...patrolPower(f),
    disk: patrolDisk(f),
    machine: patrolMachine(f),
    cleanup: patrolCleanup(f),
    reset: patrolReset(f),
    security: patrolSecurity(f),
    accounts: patrolAccounts(f),
    hunt: patrolHunt(f),
    repo_facts: facts,
    repos: facts.map(r => r.repo),
    mrs: blank(f) ? [] : [{ ...kitRows(f).mr, repo: 'acme/pictures' }],
    ...patrolInstructions(f),
    areas: blank(f) ? [] : PATROL_AREAS,
    sessions: blank(f) ? [] : SESSIONS,
  })
}
