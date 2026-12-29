import { ClassIssues, RunStart, RunStop } from '../api/tracker'
import { closed } from '../lib/board'

import type { KindMessage, Run } from '../api/area'
import type { Action, FindingClass, Run as ItemRun } from '../api/tracker'
import type { PowerUnit } from '../api/docker'
import type { Cause, CheckRow, CommandRow, DeliveryRow, FeatureRow } from '../api/web'
import type { Board, Move, SessionRow } from '../lib/types'

const nowSec = () => Math.floor(Date.now() / 1000)

// The offline fixtures: an unreachable site and the Mac locked; held is the features not live and their check.
type Held = { names: string[]; by: string }
const WORK_NET: Held = { names: ['gitlab', 'rollouts', 'tasks', 'reviews'], by: 'work-net' }
type Offline = { why: string; b: Partial<Board>; down?: string; output?: string; held: Held }
const OFFLINE: Record<string, Offline> = {
  unreachable: {
    why: 'gitlab, rollouts, tasks, reviews: work-net',
    b: { pause: 'network checks wait · sessions run' },
    down: 'work-net',
    held: WORK_NET,
  },
  locked: {
    why: 'os, tasks, reviews: unlocked',
    b: { pause: 'network checks wait · sessions run' },
    down: 'unlocked',
    output: 'locked',
    held: { names: ['os', 'tasks', 'reviews'], by: 'unlocked' },
  },
  internet: {
    why: 'issues, tasks, reviews: internet',
    b: { pause: 'network checks wait · sessions run' },
    down: 'internet',
    held: { names: ['issues', 'tasks', 'reviews'], by: 'internet' },
  },
}

const causes = (n: number): Cause[] =>
  Array.from({ length: n }, (_, i) => ({
    id: 'c' + i,
    kind: 'problem',
    what: 'cause ' + (i + 1),
    why: 'a sample cause',
    fix: { kind: 'none' },
  }))

const failedCommands = (n: number): CommandRow[] =>
  Array.from({ length: n }, (_, i) => ({ cmd: 'refresh', target: 'job-' + i, state: 'failed', error: 'timed out' }))

// Two live keys of the sample config whose edit patrol refused: one it cannot write, one in a file changed since.
const refusedEdits = (): CommandRow[] =>
  [
    [
      'issues.parallel',
      'cannot edit the key in config.yml: an anchor or alias on the path of issues.parallel; write by hand under issues: `parallel: 6`',
    ],
    ['tasks.steps.code.parallel', "config.yml changed since the page showed it; the row now shows the file's value"],
  ].map(([target, why]) => ({
    cmd: 'config-set',
    target,
    state: 'failed',
    error: 'nothing written: ' + why,
    ts: nowSec() - 20,
  }))

// The lists the stream leaves out on a page that does not read them.
const sent = ({ groups = [], mrs = [], changes = [] }: Partial<Board>) => ({ groups, mrs, changes })

const CROWD = 9

// More than six spots on Patrol and on Tasks and more than six agents at work in both, with a failed pipeline, a denied
// call and a stuck delivery among them.
function crowd(b: Board): Board {
  const { groups, mrs, changes } = sent(b)
  const now = nowSec()
  const key = groups.flatMap(g => g.tasks).at(0)?.key ?? 'DEMO-101'
  const at = now - 20
  const sessions = Array.from({ length: CROWD }, (_, i): SessionRow => ({
    name: i ? `item:${700 + i}:coder:1` : key,
    kind: i ? 'step' : 'planner',
    item: i ? 'part' : undefined,
    task: key,
    state: 'running',
    busy: true,
    epoch: now - 60 * (i + 1),
  }))
  const names = new Set(sessions.map(s => s.name))
  const delivery = (id: number, stuck: boolean): DeliveryRow => ({
    id,
    recipient: key,
    member: 'planner',
    channel: 'say',
    transport: 'queued',
    sender: 'foreman',
    body: 'Read the card again',
    at,
    attempts: stuck ? 5 : 1,
    limit: 5,
    stuck,
    kind: 'say',
    state: 'queued',
    history: [],
  })
  return {
    ...b,
    sessions: [...sessions, ...b.sessions.filter(s => !names.has(s.name))],
    jobs: b.jobs.map((j, i) => (i < 3 ? { ...j, state: 'running' } : j)),
    commands: [
      { cmd: 'stage', target: key, state: 'running' },
      { cmd: 'merge', target: key, state: 'queued' },
      ...b.commands,
    ],
    power: { units: [{ name: 'docker', on: false, managed: true, moving: 'starting', moved_at: at }] },
    devkubes: [
      {
        context: 'demo',
        namespace: 'demo-1',
        holder: key,
        worktree: '',
        since: at,
        waiting: [{ task: 'DEMO-102', since: at }],
      },
    ],
    deliveries: [delivery(9001, true), { ...delivery(9002, false), held: 'patrol rejected, resets 15:04' }],
    talk: [{ at, session: key, text: 'task ship', answer: 'the part has no review yet', denied: true }],
    mrevents: [{ at, task: key, kind: 'pushed', text: 'pushed 2 commits' }],
    changes: [{ at, text: 'retried the poster export', key, tone: 'done' }, ...changes],
    user_acts: [{ kind: 'comment', target: `task:${key}`, at }],
    mrs: mrs.map((m, i) => (i ? m : { ...m, badge: 'CI failed', tone: 'fail' })),
    leaders: b.leaders?.map(l => ({ ...l, queued: 2 })),
  }
}

// No spot and no agent on any desk.
const quiet = (b: Board): Board => ({
  ...calm(b),
  state: 'idle',
  stale: false,
  ahead: undefined,
  power: undefined,
  devkubes: [],
  deliveries: [],
  talk: [],
  mrevents: [],
  changes: [],
  user_acts: [],
  releases: [],
  rollouts: [],
  mrs: sent(b).mrs.map(m => ({ ...m, badge: '', act: undefined })),
  groups: sent(b).groups.map(g => ({ ...g, tasks: g.tasks.map(t => ({ ...t, act: undefined })) })),
  areas: b.areas?.map(a => ({ ...a, runs: a.runs?.filter(r => r.ended) })),
  leaders: calm(b).leaders?.map(l => ({
    ...l,
    queued: 0,
    next: [],
    talk: [],
    triaging: [],
    cards: l.cards.filter(c => c.column !== 'new'),
  })),
  steward: {
    ...b.steward,
    talk: [],
    issues: b.steward.issues.filter(i => i.state !== 'new').map(i => ({ ...i, flow: undefined })),
  },
})

// Nothing wrong and nobody at work: no cause, error, failed command or running job, no word of the Mac, every leader idle.
const calm = (b: Board): Board => ({
  ...b,
  mac: undefined,
  causes: [],
  errors: [],
  mechanic_run: undefined,
  commands: [],
  jobs: b.jobs.map(j => (j.state === 'running' ? { ...j, state: 'ok' } : j)),
  sessions: [],
  leaders: b.leaders?.map(l => ({ ...l, busy: 0, running: false })),
})

const heldFeatures = (b: Board, held: Held) =>
  b.features?.map(f =>
    held.names.includes(f.name)
      ? { ...f, live: false, ready: false, holder: held.by }
      : { ...f, ready: f.live, holder: undefined },
  )

const downCheck = (c: CheckRow, o: Offline): CheckRow => ({
  ...c,
  state: 'down',
  since: nowSec() - 3600,
  output: o.output ?? c.output,
})

const offline = (b: Board, o: Offline): Board => ({
  ...b,
  ...o.b,
  features: heldFeatures(b, o.held),
  checks: b.checks?.map(c => (c.name === o.down ? downCheck(c, o) : c)),
  state: 'held · ' + o.why,
  tone: 'idle',
  next: '',
  jobs: b.jobs.map(j =>
    j.net && o.held.names.includes(j.feature ?? '')
      ? { ...j, state: 'held', due: undefined, error: undefined, paused: true }
      : j,
  ),
})

// The docker and kind feature rows, `asleep` naming the one that sleeps; a kind that is not ready is held by docker while docker is not ready.
const dockerFeatures = (docker: boolean, kind: boolean, asleep?: string): FeatureRow[] => {
  const held = docker ? 'kind' : 'docker'
  return [
    { name: 'docker', live: true, ready: docker, holder: docker ? undefined : 'docker', asleep: asleep === 'docker' },
    { name: 'kind', live: true, ready: kind, holder: kind ? undefined : held, asleep: asleep === 'kind' },
  ]
}

// The Docker section's states: units to show, in docker, kind order, each with its own auto, and the two features.
const dockerUnits = (now: number): Record<string, { units: PowerUnit[]; features: FeatureRow[] }> => {
  const docker = (u: Partial<PowerUnit>): PowerUnit => ({
    name: 'docker',
    on: true,
    managed: true,
    idle: 1800,
    ...u,
  })
  const kind = (u: Partial<PowerUnit>): PowerUnit => ({
    name: 'kind',
    on: true,
    cluster: 'dev',
    managed: true,
    idle: 600,
    nodes_up: 2,
    nodes: 2,
    ...u,
  })
  const down = { nodes_up: 0 }
  return {
    armed: {
      units: [
        docker({ on: false, needs: ['DEMO-101', 'kind'], containers: 3 }),
        kind({ on: false, needs: ['devkube pictures'] }),
      ],
      features: dockerFeatures(true, true),
    },
    'docker-off': {
      units: [docker({ on: false, needs: ['DEMO-101'], containers: 3 }), kind({ ...down, on: false })],
      features: dockerFeatures(true, false),
    },
    'docker-failed': {
      units: [
        docker({
          needs: ['DEMO-101'],
          verb: 'start',
          retry_at: now + 240,
          error: 'start docker: not settled in time within 3m0s',
        }),
        kind({ nodes_up: 0, nodes: 0 }),
      ],
      features: dockerFeatures(false, false),
    },
    'docker-starting': {
      units: [
        docker({ moving: 'starting', needs: ['DEMO-101'], moved_at: now - 60 }),
        kind({ nodes_up: 0, nodes: 0, needs: ['devkube pictures'] }),
      ],
      features: dockerFeatures(false, false),
    },
    'docker-stopping': {
      units: [docker({ stop_at: now + 22 * 60 }), kind({ moving: 'stopping', moved_at: now - 60 })],
      features: dockerFeatures(true, true),
    },
    'docker-partial': {
      units: [docker({ containers: 2 }), kind({ needs: ['devkube pictures'], nodes_up: 1 })],
      features: dockerFeatures(true, false),
    },
    'docker-none': {
      units: [docker({}), kind({ nodes_up: 0, nodes: 0 })],
      features: dockerFeatures(true, false),
    },
    'docker-asleep': {
      units: [docker({ containers: 2 }), kind({ nodes_up: 0 })],
      features: dockerFeatures(true, false, 'kind'),
    },
    'docker-unset': {
      units: [docker({ on: false, managed: false }), kind({ on: false, managed: false })],
      features: dockerFeatures(true, true),
    },
  }
}

const LOADED = nowSec()

// The questions the deputy waits to take, with their minute counted from the page's load.
const withDue = (b: Board): Board => {
  const issues = b.steward.issues.map(i => {
    if (!i.flow?.judge_due) return i
    const ask = i.ask && { ...i.ask, at: LOADED }
    return { ...i, ask, flow: { ...i.flow, ask, judge_due: LOADED + 60 } }
  })
  return { ...b, steward: { ...b.steward, issues } }
}

// The preview's issue asks: a before:code one on the first working issue, an after:land check of the steward on the next open issue.
const withIssueAsks = (b: Board): Board => {
  const working = b.steward.issues.find(i => i.state === 'working')
  const next = b.steward.issues.find(i => i.id !== working?.id && !closed(i))
  const ask = (item: { id: number; state: string }): Move => ({
    id: 9001,
    kind: 'action',
    sender: 'steward',
    item: item.id,
    item_kind: 'issue',
    item_state: item.state,
    bind: 'before:code',
    at: nowSec() - 900,
    text: 'Run the migration on stage before the code starts.',
    command: 'make migrate',
    dir: '/repos/lesson',
  })
  const check: Action = {
    id: 9002,
    at: nowSec() - 900,
    text: 'Check the landed change on stage.',
    command: 'make migrate',
    dir: '/repos/lesson',
    bind: 'after:land',
    state: 'open',
    agent: 'steward',
    delay: '24h',
  }
  const issues = b.steward.issues.map(i =>
    i.id === next?.id && i.flow ? { ...i, flow: { ...i.flow, actions: [...(i.flow.actions ?? []), check] } } : i,
  )
  return { ...b, moves: [...(b.moves ?? []), ...(working ? [ask(working)] : [])], steward: { ...b.steward, issues } }
}

// The preview's held work: every intake off; the first open item waits, the next one and a task carry the user's run.
const withFrozen = (b: Board): Board => {
  const started: ItemRun = RunStart
  const stopped: ItemRun = RunStop
  const open = (x: { state: string }) => !['done', 'wontfix', 'merged'].includes(x.state)
  const nth = <T extends { state: string }>(list: T[], at: number, mark: (x: T) => T) => {
    const k = list.map((x, n) => (open(x) ? n : -1)).filter(n => n >= 0)[at]
    return list.map((x, n) => (n === k ? mark(x) : x))
  }
  const first = <T extends { state: string }>(list: T[], mark: (x: T) => T) => nth(list, 0, mark)
  const issues = nth(
    first(b.steward.issues, i => (i.flow ? { ...i, flow: { ...i.flow, frozen: 'checks' } } : i)),
    1,
    i => (i.flow ? { ...i, flow: { ...i.flow, run: started } } : i),
  )
  const stopTask = b.groups.find(g => g.name !== 'Epics' && g.tasks.length > 0)?.tasks[0]?.key
  const groups = b.groups.map(g => ({
    ...g,
    tasks: g.tasks.map(t => (t.key === stopTask ? { ...t, run: 'stop' } : t)),
  }))
  const parts = first(
    b.tasks.flatMap(t => t.parts),
    p => ({ ...p, frozen: 'checks' }),
  )
  const frozenPart = parts.find(p => p.frozen)?.id
  const tasks = b.tasks.map(t => ({
    ...t,
    parts: t.parts.map(p => (p.id === frozenPart ? { ...p, frozen: 'checks' } : p)),
  }))
  const leaders = b.leaders?.map(l => ({
    ...l,
    intake: false,
    cards:
      l.role === 'inspector'
        ? nth(
            first(l.cards, c => ({ ...c, frozen: 'post' })),
            1,
            c => ({ ...c, run: stopped }),
          )
        : l.cards,
  }))
  return { ...b, tasks, groups, leaders, steward: { ...b.steward, held: true, issues } }
}

// The deputy with every summary read: the next one is being written, or can be asked for.
function withSummary(b: Board, writing: boolean): Board {
  if (!b.deputy) return b
  const summaries = (b.deputy.summaries ?? []).map(s => ({ ...s, read: true }))
  if (!writing) return { ...b, deputy: { ...b.deputy, summaries, summary_off: undefined } }
  const at = nowSec() - 20
  const next = { id: 9003, since: at - 4 * 3600, until: at, cause: 'return', at, writing }
  return { ...b, deputy: { ...b.deputy, summaries: [next, ...summaries], summary_off: 'one is being written' } }
}

const HUNT_STATES = ['hunt-queued', 'hunt-failed', 'hunt-first', 'hunt-all']

// The bug hunt queued, failed, not yet run on any package, or due again with every package checked.
function withHunt(b: Board, state: string): Board {
  if (!b.hunt) return b
  const { open, last, checked, unchecked } = b.hunt
  if (state === 'hunt-queued')
    return { ...b, hunt: { ...b.hunt, open: open && { ...open, state: 'queued', started: undefined, run: undefined } } }
  if (state === 'hunt-failed') return { ...b, hunt: { ...b.hunt, open: undefined } }
  if (state === 'hunt-first') {
    const fresh = checked.map(p => ({ ...p, read: 0, hunt: undefined }))
    return { ...b, hunt: { limit: b.hunt.limit, last: [], checked: [], unchecked: [...fresh, ...unchecked] } }
  }
  const done = last.filter(h => h.state === 'done')
  const all = [...checked, ...unchecked].map(p => ({ ...p, read: p.files, hunt: p.hunt ?? done[0] }))
  return { ...b, hunt: { ...b.hunt, open: undefined, last: done, checked: all, unchecked: [] } }
}

const DEPUTY_STATES = ['deputy-unset', 'deputy-off', 'deputy-1', 'deputy-3', 'deputy-empty']

// The deputy with no level chosen, asleep, at level 1 or 3 with nothing to judge, or with no record at all.
function withDeputy(b: Board, state: string): Board {
  if (!b.deputy) return b
  const what = state.slice('deputy-'.length)
  const deputy = { ...b.deputy, level: what === 'unset' ? '' : what, judging: undefined }
  if (what !== 'empty') return { ...b, deputy }
  const levels = b.deputy.levels.map(l => ({ ...l, tokens: undefined, measured: undefined }))
  return { ...b, deputy: { level: '2', levels, today_tokens: 0 } }
}

type Recheck = NonNullable<NonNullable<Board['deputy']>['recheck']>
type Rechecked = NonNullable<Recheck['rows']>[number]

const LOST = 2 // issues guard never answered in deputy-check-lost

const unanswered = ({ item, title, answer }: Rechecked): Rechecked => ({ item, title, answer })

// The recheck before its first batch, sent and not answered, left without the last answers, or with a widening found.
const RECHECKS: Record<string, (r: Recheck, rows: Rechecked[]) => Recheck> = {
  'deputy-check-counted': r => ({ counted: r.counted, of: r.of }),
  'deputy-check-waiting': (r, rows) => ({
    counted: 0,
    of: r.of,
    waiting: rows.length,
    sent: nowSec() - 240,
    rows: rows.map(unanswered),
  }),
  'deputy-check-lost': (r, rows) => {
    const [told, lost] = [rows.slice(0, -LOST), rows.slice(-LOST)]
    return { ...r, checked: told.length, lost: lost.length, rows: [...told, ...lost.map(unanswered)] }
  },
  'deputy-check-widened': (r, rows) => {
    const why = 'The new grant lets coder run one more script'
    return { ...r, widened: 1, rows: rows.map((x, n) => (n ? x : { ...x, widened: true, why, filed: 108 })) }
  },
}

function withRecheck(b: Board, state: string): Board {
  const recheck = b.deputy?.recheck
  if (!b.deputy || !recheck) return b
  return { ...b, deputy: { ...b.deputy, recheck: RECHECKS[state](recheck, recheck.rows ?? []) } }
}

const rare = (c: FindingClass) => c.state === 'counted' && !c.count_only && c.issues < ClassIssues

// The board the preview shows for ?state=STATE; a state with no overlay keeps the board as it is.
export function withState(state: string, b: Board): Board {
  if (DEPUTY_STATES.includes(state)) return withDeputy(b, state)
  if (state in RECHECKS) return withRecheck(b, state)
  if (HUNT_STATES.includes(state)) return withHunt(b, state)
  if (state === 'classes-empty') return { ...b, areas: b.areas?.map(c => ({ ...c, classes: undefined })) }
  if (state === 'classes-rare') return { ...b, areas: b.areas?.map(c => ({ ...c, classes: c.classes?.filter(rare) })) }
  if (state === 'summary-writing' || state === 'summary-ready') return withSummary(b, state === 'summary-writing')
  const off: Offline | undefined = OFFLINE[state]
  if (off) return offline(b, off)
  if (state === 'docker-blank') return { ...b, power: undefined }
  if (state === 'mac-off') {
    const mac = b.mac && { ...b.mac, holders: b.mac.holders?.filter(h => h.cause !== 'mode') }
    return { ...b, mac, awake: { ...b.awake, mode: undefined, until: undefined, locked: false, display_off: false } }
  }
  if (state === 'mac-unread') return { ...b, awake: undefined, mac: undefined }
  if (state === 'mac-runs') {
    const holders = b.awake?.holders?.filter(h => h.cause === 'patrol')
    const awake = { ...b.awake, low_power: true, mode: undefined, until: undefined, holders }
    return { ...b, awake, mac: { low_power: true, sleep: 'runs' } }
  }
  if (state === 'mac-battery') {
    const awake = { ...b.awake, low_power: false, mode: undefined, until: undefined, holders: [] }
    return { ...b, awake, mac: { battery: { percent: 18, left: 25 } } }
  }
  if (state === 'mac-alone') {
    const since = nowSec() - 36 * 60
    const name = 'cmux Keep Mac Awake'
    const holder = { pid: 700, process: 'cmux', name, cause: 'cmux', kinds: ['PreventUserIdleSystemSleep'], since }
    const awake = { ...b.awake, low_power: false, mode: undefined, until: undefined, holders: [holder] }
    return { ...quiet(b), awake, mac: { holders: [{ process: 'cmux', name, cause: 'cmux', since }] } }
  }
  if (state === 'mac-free' || state === 'mac-screen' || state === 'mac-failed') {
    const screen = { pid: 421, process: 'player', kinds: ['PreventUserIdleDisplaySleep'], since: nowSec() - 90 }
    const holders = state === 'mac-screen' ? [screen] : undefined
    const error = state === 'mac-failed' ? 'pmset: signal: killed' : undefined
    const free = { low_power: true, mode: undefined, until: undefined, holders, error }
    const mac = { low_power: true, sleep: state === 'mac-free' ? 'may' : undefined }
    return { ...b, mac, awake: { ...b.awake, ...free, locked: false, display_off: false } }
  }
  if (state === 'mac-error') return { ...b, awake: { ...b.awake, error: 'ioreg: signal: killed' } }
  const docker: { units: PowerUnit[]; features: FeatureRow[] } | undefined = dockerUnits(nowSec())[state]
  if (docker) {
    const { features, units } = docker
    const rest = (b.features ?? []).filter(f => f.name !== 'docker' && f.name !== 'kind')
    return { ...b, power: { units }, features: [...rest, ...features] }
  }
  if (state === 'stale') {
    const built_at = nowSec() - 4.5 * 86400
    const pending = b.steward.issues.filter(i => i.state === 'done' && (i.closed_at ?? 0) > built_at).map(i => i.id)
    return { ...b, stale: true, built_at, steward: { ...b.steward, pending } }
  }
  if (state === 'new') return { ...b, stale: false, ahead: undefined }
  if (state === 'seen') return { ...b, stale: false, ahead: undefined, built_at: nowSec() }
  if (state === 'held') return { ...b, steward: { ...b.steward, held: true } }
  if (state === 'calm') return calm(b)
  if (state === 'crowd') return crowd(b)
  if (state === 'quiet') return quiet(b)
  if (state === 'epics-open') return { ...b, groups: b.groups.filter(g => g.name !== 'Epics') }
  if (state === 'config-refused') return { ...b, commands: [...b.commands, ...refusedEdits()] }
  if (state === 'capped') return { ...b, causes: causes(140), commands: [...b.commands, ...failedCommands(140)] }
  if (state === 'intake-off')
    return {
      ...b,
      features: b.features?.map(f => (f.name === 'reviews' ? { ...f, live: true, ready: true, holder: undefined } : f)),
      leaders: b.leaders?.map(l => (l.role === 'inspector' ? { ...l, intake: false } : l)),
    }
  if (state === 'issue-ask') return withIssueAsks(b)
  if (state === 'deputy-due') return withDue(b)
  if (state === 'frozen') return withFrozen(b)
  if (state === 'stopping') return { ...b, state: 'stopping', tone: 'idle' }
  if (state === 'asks') return { ...b, rollouts: [], releases: [], mrs: b.mrs.filter(m => m.tone !== 'fail') }
  if (state === 'query')
    return {
      ...b,
      commands: b.commands.filter(c => c.state !== 'running'),
      jobs: b.jobs.map(j => ({ ...j, state: 'running' })),
    }
  if (state === 'you')
    return {
      ...b,
      user_acts: [
        { kind: 'answer', target: 'ask:11', at: nowSec() },
        { kind: 'review-verdict', target: 'review:7', at: nowSec() },
        { kind: 'comment', target: 'task:DEMO-101', at: nowSec() },
      ],
    }
  if (state === 'leaders') {
    const open: Run = {
      id: 900,
      area: 'steward',
      kind: 'message' satisfies typeof KindMessage, // a value import splits api/area into a chunk the kit imports too
      started: nowSec() - 30,
      output: { result: '', report: '' },
      outcome: {},
    }
    return {
      ...b,
      leaders: b.leaders?.map(l => (l.role === 'inspector' ? { ...l, queued: 3, running: false } : l)),
      areas: b.areas?.map(a => (a.area.agent === 'steward' ? { ...a, runs: [...(a.runs ?? []), open] } : a)),
      user_acts: [
        { kind: 'comment', target: 'area:inspector', at: nowSec() },
        { kind: 'comment', target: 'area:foreman', at: nowSec() },
      ],
    }
  }
  if (state === 'code') {
    const issues = b.steward.issues.map(i => (i.id === 94 ? { ...i, stage: 'code' } : i))
    return { ...b, steward: { ...b.steward, issues } }
  }
  if (state === 'land') {
    const moves = ['rebasing onto main', 'fast-forwarding main']
    let n = 0
    const issues = b.steward.issues.map(i => {
      const land_move = i.state === 'working' ? moves[n++] : undefined
      return land_move && i.flow ? { ...i, stage: 'land', flow: { ...i.flow, land_move } } : i
    })
    return { ...b, steward: { ...b.steward, issues } }
  }
  if (state === 'alone') {
    const issues = b.steward.issues.map(i => (i.state === 'working' ? { ...i, state: 'open' as const } : i))
    return { ...b, steward: { ...b.steward, issues } }
  }
  return b
}
