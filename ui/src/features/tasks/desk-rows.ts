import {
  allTasks,
  FOREMAN,
  isUserMessage,
  leaderRuns,
  match,
  mrAnchor,
  mrState,
  mrTitle,
  releaseAnchor,
  releaseState,
  rolloutAnchor,
  rolloutChoosing,
  rolloutState,
  runGroups,
  unlinked,
  viewRows,
} from '../../sdk'
import { movingTasks, shipTasks, type ShipTask } from './asks'
import { epicState, rank, type EpicChildRow } from './epics'
import { tileLine, waitsOnUser } from './foreman'
import { jiraGroups, ledEpicRows, openEpicRows, queueRows } from './tasks'

import type { Board, DeskGroup, DeskItem, DeskViewRows, MRRow, ReleaseRow, RolloutRow, TaskRow, Tone } from '../../sdk'

export type DeskView = 'jira' | 'local' | 'research' | 'log'

type DeskKind = 'task' | 'queue' | 'epic' | 'chat' | 'mr' | 'release' | 'rollout' | 'research' | 'run'

export type TaskItem = DeskItem<DeskKind> & {
  anchor?: string
  epic?: string // the led epic it belongs to
}

type Groups = DeskGroup<TaskItem>[]

export const taskKeyOf = (key: string) => 'task:' + key

const isLocal = (key: string) => key.startsWith('NOTASK-')

const wordsOf = (t: ShipTask) => [t.key, t.summary, t.row?.line, t.row?.status, ...(t.row?.repos ?? [])]

const rowWords = (t: TaskRow) => [t.key, t.summary, t.line, t.status, ...t.repos]

// Why a task no tile line explains waits: its release, the check pick or a message.
function waitLine(b: Board, t: ShipTask) {
  if (t.row?.can.release) return 'release'
  if (b.rollouts.some(r => r.key === t.key && rolloutChoosing(r))) return 'pick checks'
  return (b.moves ?? []).some(m => m.task === t.key && isUserMessage(m.kind)) ? 'message' : 'your move'
}

function taskItem(b: Board, t: ShipTask, yours: boolean): TaskItem {
  const line = tileLine(t)
  const loud = line && (line.tone === 'you' || line.tone === 'fail')
  const said = yours && !loud ? { text: waitLine(b, t), tone: 'you' as const } : line
  return {
    key: taskKeyOf(t.key),
    kind: t.row?.epic ? 'epic' : 'task',
    of: t.key,
    ref: t.key,
    title: t.summary,
    state: said?.text ?? t.row?.status ?? '',
    tone: said?.tone ?? 'idle',
    at: t.stage_at,
    yours,
    epic: t.row?.in_epic?.key,
  }
}

const rowItem = (t: TaskRow, state = t.status): TaskItem => ({
  key: taskKeyOf(t.key),
  kind: 'task',
  of: t.key,
  ref: t.key,
  title: t.summary,
  state: t.act?.state === 'failed' ? t.act.cmd + ' failed' : state,
  tone: t.act?.state === 'failed' ? 'fail' : 'idle',
  yours: !!t.you,
  epic: t.in_epic?.key,
})

const mrItem = (m: MRRow): TaskItem => ({
  key: 'mr:' + m.url,
  kind: 'mr',
  of: m.url,
  ref: m.name,
  title: mrTitle(m),
  state: mrState(m),
  tone: m.tone,
  yours: m.tone === 'you',
  anchor: mrAnchor(m),
})

const releaseItem = (r: ReleaseRow): TaskItem => ({
  key: 'rel:' + r.url,
  kind: 'release',
  of: r.url,
  ref: r.name,
  title: r.title,
  state: r.prod === 'manual' ? 'ready for prod' : releaseState(r),
  tone: r.prod === 'manual' ? 'you' : r.tone,
  yours: r.prod === 'manual',
  anchor: releaseAnchor(r),
})

const rolloutItem = (r: RolloutRow): TaskItem => ({
  key: 'ro:' + r.id,
  kind: 'rollout',
  of: String(r.id),
  ref: r.service,
  title: `${r.env} ${r.ref}`,
  state: rolloutState(r),
  tone: rolloutChoosing(r) ? 'you' : r.tone,
  at: r.ts,
  due: ['done', 'stopped', 'choosing'].includes(r.status) ? undefined : r.checks.find(c => c.due)?.due,
  yours: rolloutChoosing(r),
  anchor: rolloutAnchor(r),
})

// The tasks of a view by whose move they are; `local` takes the ones without a Jira key.
function taskGroups(b: Board, q: string, local: boolean): Groups {
  const moving = new Set(movingTasks(b).map(t => t.key))
  const tasks = shipTasks(b).filter(t => isLocal(t.key) === local && match(q, ...wordsOf(t)))
  const waits = (t: ShipTask) => waitsOnUser(t) || moving.has(t.key) || !!t.row?.you
  const rest = tasks.filter(t => !waits(t))
  const other = jiraGroups(b.groups, t => isLocal(t.key) === local && match(q, ...rowWords(t)))
    .flatMap(g => g.tasks)
    .filter(t => !tasks.some(x => x.key === t.key))
  return [
    {
      id: 'yours',
      title: 'Your move',
      tone: 'you',
      empty: 'All clear.',
      rows: [
        ...tasks.filter(waits).map(t => taskItem(b, t, true)),
        ...other.filter(t => t.you).map(t => rowItem(t, t.line)),
      ],
    },
    { id: 'work', title: 'In work', tone: 'work', rows: rest.filter(t => t.stage).map(t => taskItem(b, t, false)) },
    {
      id: 'queued',
      title: 'Not started',
      rows: [
        ...rest.filter(t => !t.stage).map(t => taskItem(b, t, false)),
        ...other.filter(t => !t.you).map(t => rowItem(t)),
      ],
    },
  ]
}

function jiraRows(b: Board, q: string): Groups {
  const groups = taskGroups(b, q, false)
  const shown = new Set(groups.flatMap(g => g.rows.map(r => r.of)))
  const queue = queueRows(b, q)
    .filter(r => !shown.has(r.key))
    .map((r): TaskItem => ({
      key: taskKeyOf(r.key),
      kind: 'queue',
      of: r.key,
      ref: r.key,
      title: r.summary,
      state: r.status,
      tone: 'idle',
      at: r.updated ?? r.created,
      yours: false,
      epic: r.in_epic?.key,
    }))
  return [...groups, { id: 'queue', title: 'Queue', rows: queue }]
}

function localRows(b: Board, q: string): Groups {
  const [yours, ...tasks] = taskGroups(b, q, true)
  const loose = unlinked(b)
  const rows = [
    ...loose.mrs.filter(m => match(q, m.name, m.title, m.key, m.badge)).map(mrItem),
    ...loose.rel.filter(r => match(q, r.name, r.title, r.key, r.tag)).map(releaseItem),
    ...loose.ro.filter(r => match(q, r.service, r.env, r.ref, r.key, r.status)).map(rolloutItem),
  ]
  const chats = (b.chats ?? [])
    .filter(s => match(q, s.name, s.title))
    .map((s): TaskItem => ({
      key: 'chat:' + s.name,
      kind: 'chat',
      of: s.name,
      ref: s.name,
      title: s.title,
      state: s.parked ? 'parked' : 'running',
      tone: s.parked ? 'idle' : 'work',
      yours: false,
    }))
  return [
    { ...yours, rows: [...yours.rows, ...rows.filter(r => r.yours)] },
    ...tasks,
    { id: 'chats', title: 'Chats', rows: chats },
    { id: 'loose', title: 'Not linked to a task', rows: rows.filter(r => !r.yours) },
  ]
}

const researchRows = (b: Board, q: string): Groups => [
  {
    id: 'research',
    title: 'Research reports',
    empty: 'No report.',
    rows: (b.research ?? [])
      .filter(r => match(q, r.slug, r.title))
      .map(r => ({
        key: 'research:' + r.slug,
        kind: 'research',
        of: r.slug,
        ref: r.slug,
        title: r.title,
        state: '',
        tone: 'idle',
        at: r.at,
        yours: false,
      })),
  },
]

function runRows(b: Board, q: string): Groups {
  const runs = leaderRuns(b, FOREMAN).filter(r => match(q, r.item.ref, r.item.title, r.item.state))
  const rollouts = b.rollouts
    .map(r => ({
      r,
      item: { ...rolloutItem(r), ref: 'deploy', title: `${r.service} · ${r.env} ${r.ref}`, log: true },
      ended: r.status === 'done' || r.status === 'stopped',
    }))
    .filter(({ r, item }) => match(q, item.ref, item.title, item.state, r.key, r.status))
  return runGroups<TaskItem>([...rollouts, ...runs], 'running and planned')
}

// The desk's left views, each with its groups in order, how many of its rows wait for the user and how many it holds.
export const deskViews = (b: Board, q: string): Record<DeskView, DeskViewRows<TaskItem>> => ({
  jira: viewRows(jiraRows(b, q)),
  local: viewRows(localRows(b, q)),
  research: viewRows(researchRows(b, q)),
  log: viewRows(runRows(b, q)),
})

export type EpicPane = { epic: TaskItem; done: number; work: number; total: number; rows: TaskItem[] }

type ChildState = 'work' | 'ready' | 'blocked' | 'done'

const CHILD_TONE: Record<ChildState, Tone> = { work: 'work', ready: 'accent', blocked: 'fail', done: 'done' }
const CHILD_ORDER: ChildState[] = ['work', 'ready', 'blocked', 'done']

export function childState(c: EpicChildRow): ChildState {
  if (c.done) return 'done'
  if (c.working) return 'work'
  return c.blocked_by.length ? 'blocked' : 'ready'
}

// The led epics with their tasks: those that wait for the user first, then in work, ready, blocked and done. The
// filter keeps an epic whole when its own words match, else its matching tasks.
export function epicPanes(b: Board, q: string): EpicPane[] {
  const ships = new Map(shipTasks(b).map(t => [t.key, t]))
  const moving = new Set(movingTasks(b).map(t => t.key))
  const known = new Set(allTasks(b).map(t => t.key))
  const listed = new Set<string>()
  // A task two epics list has a row in each.
  const own = (r: TaskItem): TaskItem => {
    const key = listed.has(r.key) ? `${r.key}@${r.epic}` : r.key
    listed.add(key)
    return { ...r, key }
  }
  const childItem = (c: EpicChildRow, epic: string): TaskItem => {
    const ship = ships.get(c.key)
    const state = childState(c)
    const yours = !!ship && (waitsOnUser(ship) || moving.has(c.key))
    const live = !!ship && (yours || state === 'work')
    if (live) return { ...taskItem(b, ship, yours), epic }
    return {
      key: taskKeyOf(c.key),
      kind: known.has(c.key) || c.card ? 'task' : 'queue',
      of: c.key,
      ref: c.key,
      title: c.summary,
      state: state === 'work' ? 'in work' : state,
      tone: CHILD_TONE[state],
      yours,
      epic,
    }
  }
  return [...ledEpicRows(b)]
    .sort((a, z) => rank(a) - rank(z))
    .flatMap((t): EpicPane[] => {
      const all = t.epic?.children ?? []
      const whole = match(q, ...rowWords(t))
      const children = whole ? all : all.filter(c => match(q, c.key, c.summary, c.status, c.assignee))
      if (!whole && !children.length) return []
      const said = epicState(t)
      const ready = startable(b, t).length
      const rows = CHILD_ORDER.flatMap(s => children.filter(c => childState(c) === s)).map(c =>
        own(childItem(c, t.key)),
      )
      const waits = t.tone === 'you' || !!t.can.release || moving.has(t.key)
      return [
        {
          epic: {
            key: taskKeyOf(t.key),
            kind: 'epic',
            of: t.key,
            ref: t.key,
            title: t.summary,
            state: said?.text ?? (ready ? `${ready} ready` : ''),
            tone: said?.tone ?? 'accent',
            yours: waits,
          },
          done: t.epic?.done ?? 0,
          work: all.filter(c => childState(c) === 'work').length,
          total: t.epic?.total ?? 0,
          rows: [...rows.filter(r => r.yours), ...rows.filter(r => !r.yours)],
        },
      ]
    })
}

export const openEpicItems = (b: Board, q: string): TaskItem[] =>
  openEpicRows(b, q).map(e => ({
    key: taskKeyOf(e.key),
    kind: 'epic',
    of: e.key,
    ref: e.key,
    title: e.summary,
    state: e.status,
    tone: 'idle',
    yours: false,
  }))

// The epic's tasks `a` starts: open, unblocked, the user's own or nobody's, and patrol offers their start.
export function startable(b: Board, epic: TaskRow): string[] {
  const rows = new Map(allTasks(b).map(t => [t.key, t]))
  return (epic.epic?.children ?? [])
    .filter(c => {
      const t = rows.get(c.key)
      return childState(c) === 'ready' && (c.mine || !c.assignee) && !!t?.can.begin && !t.stopped
    })
    .map(c => c.key)
}
