import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from 'react'

import { flushUnsent, run } from './api'
import { routeOf, streamRoutes } from './hash'
import { reportOnce } from './page-errors'
import { stepOf } from '../scene/critter'
import { rowAgeText, toIssueRow } from './cards'
import { setChatter } from './events'
import { setRegistry } from './registry'
import { setShownRows } from './rows'
import { director } from '../live/director'
import { setTeam } from './roster'
import { fixtureState } from '../fixtures/fixture'
import { GONE_MS, handWhy, linkState } from './board'
import { keyed, onAdmitted, refused } from './credential'
import { fullPhone, onTailnet, rawFile, tailnetToken } from './entry'
import { CLOSED, OPEN, openStream, type PageEvents } from './page-stream'

import type { CommandArgs } from '../api/manifest'
import type { ItemSummary, ItemView } from '../api/tracker'
import type { Event } from '../api/journal'
import type { Run } from '../api/area'
import type {
  AreaCard,
  CommandRow,
  Dashboard,
  DeputyBoard,
  DeputyDecision,
  DeputySummary,
  DeputyDialogue,
  FeatureRow,
  Job,
  LeaderCard,
  TaskCard,
  TaskGroup,
  TaskRow,
} from '../api/web'
import type { Board, IssueRow, StewardView } from './types'

// `shownAt` is when a paired phone's page was last shown again, apart from `lostAt`, which the down screen prints.
type Live = { board: Board | null; connected: boolean; at: number; lostAt: number; shownAt: number }
type RawBoard = Dashboard

let live: Live = { board: null, connected: false, at: 0, lostAt: Date.now(), shownAt: 0 }
const listeners = new Set<() => void>()
const reportFrameError = (e: unknown) => {
  const [message, stack] = e instanceof Error ? [e.message, e.stack ?? ''] : [String(e), '']
  reportOnce('stream frame: ' + message, stack)
}
// A listener that throws must not keep the frame from the others.
const tell = () =>
  listeners.forEach(l => {
    try {
      l()
    } catch (e) {
      reportFrameError(e)
    }
  })

// The notices one browser task sends at once: past 50 commits with no task between them, as a backlog of frames gives,
// React throws its update-loop error when an effect sets state on each.
const BURST = 20
let sent = 0
let due = false
const endBurst = () => {
  const late = due
  sent = 0
  due = false
  if (late) tell()
}
const set = (next: Partial<Live>) => {
  live = { ...live, ...next }
  if (sent === 0) {
    // Not a timer: a hidden page throttles those.
    const { port1, port2 } = new MessageChannel()
    port1.onmessage = () => {
      port1.close()
      endBurst()
    }
    port2.postMessage(null)
  }
  if (sent < BURST) {
    sent++
    tell()
  } else due = true
}

const FIXTURE_STATE = fixtureState()
// A fixture page drops its stream after a board, as several preview pages' streams use up the host's connections; the
// dev server's (content="live") keeps it to follow the swapped binary.
const FIXTURE = !!document.querySelector('meta[name="patrol-fixture"]:not([content="live"])')
let released = false
const nowSec = () => Math.floor(Date.now() / 1000)

// The preview's `?state=` overlay; the live page keeps the board as it comes.
let overlay = (b: Board): Board => b

const NO_STEWARD: LeaderCard = {
  role: 'steward',
  name: '',
  intake: false,
  slots: 0,
  used: 0,
  busy: 0,
  cards: [],
}

// The row of each card object with the marks and ages it was laid out with; a card a patch left alone keeps its row.
type LaidRow = { row: IssueRow; pending: boolean; grooming: boolean }
const laidRows = new WeakMap<ItemSummary, LaidRow>()
let lastSteward: { card: LeaderCard; pending: number[]; view: StewardView } | null = null

function rowOf(c: ItemSummary, pending: boolean, stepping: Set<string>, now: number): IssueRow {
  const grooming = c.state === 'new' && stepping.has(String(c.id))
  const was = laidRows.get(c)
  if (
    was &&
    was.pending === pending &&
    was.grooming === grooming &&
    was.row.age === rowAgeText(c.created, now) &&
    was.row.closed === rowAgeText(c.closed, now)
  )
    return was.row
  const base = { ...toIssueRow(c, now), pending }
  const row = grooming ? { ...base, grooming: true } : base
  laidRows.set(c, { row, pending, grooming })
  return row
}

export const sameList = <T>(a: readonly T[], b: readonly T[]) => a.length === b.length && a.every((x, n) => x === b[n])

export function normalize(b: RawBoard): Board {
  const card = b.leaders?.find(l => l.role === 'steward') ?? NO_STEWARD
  setRegistry(b.registry)
  setShownRows(b.window)
  setChatter(b.chatter ?? [])
  setTeam(b.team)
  const pending = card.pending ?? []
  // A `new` issue a running step session works on is grooming; every view reads this mark.
  // A board without sessions marks it by an unended step.
  const stepping = new Set(
    b.sessions
      ? b.sessions.flatMap(s => (s.state === 'running' && stepOf(s)?.item) || [])
      : (card.cards ?? []).filter(c => c.trail?.some(s => !s.ended)).map(c => String(c.id)),
  )
  const now = Math.floor(Date.now() / 1000)
  const issues = (card.cards ?? []).map(c => rowOf(c, pending.includes(c.id), stepping, now))
  const was = lastSteward
  const steward =
    was && was.card === card && sameList(was.pending, pending) && sameList(was.view.issues, issues)
      ? was.view
      : {
          ...card,
          held: !card.intake,
          issues: was && sameList(was.view.issues, issues) ? was.view.issues : issues,
          pending,
        }
  lastSteward = { card, pending, view: steward }
  return { ...b, steward }
}

// The stream's keys (wireKeys in wire.go): heads and lists name their rows by id or name, each under its own key,
// a feature row's now and recent under features/NAME:work.
type Head = Omit<LeaderCard, 'cards'> & { cards: (number | ItemSummary)[] }
type FeatureWork = Pick<FeatureRow, 'now' | 'recent'>
type TaskHead = Omit<TaskCard, 'parts'> & { parts: (number | ItemView)[] }
type Role = CommandArgs['intake']['leader']
const CARD_KEYS = 'leaders/'
const PART_KEYS = 'tasks/'
const AREA_KEYS = 'areas/'
const JOB_KEYS = 'jobs/'
const FEATURE_KEYS = 'features/'
const GROUP_KEYS = 'groups/'
const DEPUTY_KEYS = 'deputy/'
type GroupHead = Omit<TaskGroup, 'tasks'> & { tasks: (string | TaskRow)[] }
type AreaMessage = NonNullable<AreaCard['messages']>[number]
type AreaSent = NonNullable<AreaCard['sent']>[number]
type AreaHead = Omit<AreaCard, 'runs' | 'messages' | 'sent'> & {
  runs?: (number | Run)[]
  messages?: (number | AreaMessage)[]
  sent?: (number | AreaSent)[]
}
type DeputyHead = Omit<DeputyBoard, 'history' | 'decisions' | 'summaries'> & {
  history?: (number | DeputyDialogue)[]
  decisions?: (string | DeputyDecision)[]
  summaries?: (number | DeputySummary)[]
}
type Wire = Omit<RawBoard, 'leaders' | 'tasks' | 'areas' | 'jobs' | 'features' | 'groups' | 'deputy'> & {
  groups?: GroupHead[]
  deputy?: DeputyHead
  leaders?: (Role | Head)[]
  tasks?: TaskHead[]
  areas?: (string | AreaHead)[]
  jobs?: (string | Job)[]
  features?: (string | FeatureRow)[]
} & Partial<Record<`${typeof CARD_KEYS}${Role}`, Head>> & {
    [key: `${typeof CARD_KEYS}${string}/${number}`]: ItemSummary | undefined
  } & {
    [key: `${typeof PART_KEYS}${string}`]: ItemView | undefined
  } & { [key: `${typeof AREA_KEYS}${string}`]: AreaHead | undefined } & {
    [key: `${typeof AREA_KEYS}${string}/${number}`]: Run | undefined
  } & { [key: `${typeof AREA_KEYS}${string}/messages/${number}`]: AreaMessage | undefined } & {
    [key: `${typeof AREA_KEYS}${string}/sent/${number}`]: AreaSent | undefined
  } & {
    [key: `${typeof GROUP_KEYS}${string}`]: TaskRow | undefined
  } & { [key: `${typeof DEPUTY_KEYS}${number}`]: DeputyDialogue | undefined } & {
    [key: `${typeof DEPUTY_KEYS}decisions/${string}`]: DeputyDecision | undefined
  } & { [key: `${typeof DEPUTY_KEYS}summaries/${number}`]: DeputySummary | undefined } & {
    [key: `${typeof JOB_KEYS}${string}`]: Job | undefined
  } & { [key: `${typeof FEATURE_KEYS}${string}`]: FeatureRow | undefined } & {
    [key: `${typeof FEATURE_KEYS}${string}:work`]: FeatureWork | undefined
  }
const headOf = new WeakMap<LeaderCard, Head>()
const workedRow = new WeakMap<FeatureWork, { row: FeatureRow; out: FeatureRow }>()

function featureOf(name: string, keys: Wire): FeatureRow | undefined {
  const row = keys[`${FEATURE_KEYS}${name}`]
  const work = keys[`${FEATURE_KEYS}${name}:work`]
  if (!row || !work) return row
  const was = workedRow.get(work)
  if (was?.row === row) return was.out
  const out = { ...row, ...work }
  workedRow.set(work, { row, out })
  return out
}

// The elements a head names, each looked up by its id; an inline one is taken as is.
function listed<Id extends string | number, T extends object>(ids: (Id | T)[], at: (id: Id) => T | undefined): T[] {
  const out: T[] = []
  for (const x of ids) {
    const v = typeof x === 'object' ? x : at(x)
    if (v) out.push(v)
  }
  return out
}

const kept = <T>(old: T[] | undefined, next: T[]) => (old && sameList(old, next) ? old : next)

function leaderOf(h: Head, keys: Wire, old: LeaderCard | undefined): LeaderCard {
  const cards = listed(h.cards, (id: number) => keys[`${CARD_KEYS}${h.role}/${id}`])
  const same = !!old && sameList(old.cards, cards)
  if (same && headOf.get(old) === h) return old
  const l: LeaderCard = { ...h, cards: same ? old.cards : cards }
  headOf.set(l, h)
  return l
}

// Old when every field of next is the same as its own.
function unchanged<T extends object>(old: T | undefined, next: T): T {
  if (!old) return next
  const was = new Map<string, unknown>(Object.entries(old))
  const now = Object.entries(next)
  return now.length === was.size && now.every(([k, v]) => was.get(k) === v) ? old : next
}

const keptList = <Id extends string | number, T extends object>(
  old: T[] | undefined,
  ids: (Id | T)[] | undefined,
  at: (id: Id) => T | undefined,
) => ids && kept(old, listed(ids, at))

// Every head arrives anew when one of them changes, so a task, a group, an agent and the deputy are compared by fields.
function taskOf(h: TaskHead, keys: Wire, old: TaskCard | undefined): TaskCard {
  const next = listed(h.parts, id => keys[`${PART_KEYS}${h.key}/${id}`])
  return unchanged<TaskCard>(old, { ...h, parts: kept(old?.parts, next) })
}

function groupOf(h: GroupHead, keys: Wire, old: TaskGroup | undefined): TaskGroup {
  const next = listed(h.tasks, (key: string) => keys[`${GROUP_KEYS}${key}`])
  return unchanged<TaskGroup>(old, { ...h, tasks: kept(old?.tasks, next) })
}

function areaOf(h: AreaHead, keys: Wire, old: AreaCard | undefined): AreaCard {
  const at = (id: number) => keys[`${AREA_KEYS}${h.area.agent}/${id}`]
  return unchanged<AreaCard>(old, {
    ...h,
    runs: keptList(old?.runs, h.runs, at),
    messages: keptList(old?.messages, h.messages, (id: number) => keys[`${AREA_KEYS}${h.area.agent}/messages/${id}`]),
    sent: keptList(old?.sent, h.sent, (id: number) => keys[`${AREA_KEYS}${h.area.agent}/sent/${id}`]),
  })
}

function deputyOf(h: DeputyHead, keys: Wire, old: DeputyBoard | undefined): DeputyBoard {
  return unchanged<DeputyBoard>(old, {
    ...h,
    history: keptList(old?.history, h.history, (id: number) => keys[`${DEPUTY_KEYS}${id}`]),
    decisions: keptList(old?.decisions, h.decisions, (id: string) => keys[`${DEPUTY_KEYS}decisions/${id}`]),
    summaries: keptList(old?.summaries, h.summaries, (id: number) => keys[`${DEPUTY_KEYS}summaries/${id}`]),
  })
}

// The board of the stream's keys; a row a patch left alone stays the object of prev.
export function assemble(keys: Wire, prev: RawBoard | null): RawBoard {
  const {
    leaders: heads,
    tasks: taskHeads,
    areas: names,
    jobs: jobNames,
    features: featureNames,
    groups: groupHeads,
    deputy: deputyHead,
    ...rest
  } = keys
  const elements = [CARD_KEYS, PART_KEYS, AREA_KEYS, JOB_KEYS, FEATURE_KEYS, GROUP_KEYS, DEPUTY_KEYS]
  for (const k of Object.keys(rest)) if (elements.some(p => k.startsWith(p))) Reflect.deleteProperty(rest, k)
  const old = new Map((prev?.leaders ?? []).map(l => [l.role, l]))
  const oldTasks = new Map((prev?.tasks ?? []).map(t => [t.key, t]))
  const leaders = listed(heads ?? [], (role: Role) => keys[`${CARD_KEYS}${role}`]).map(h =>
    leaderOf(h, keys, old.get(h.role)),
  )
  const tasks = (taskHeads ?? []).map(h => taskOf(h, keys, oldTasks.get(h.key)))
  const oldAreas = new Map((prev?.areas ?? []).map(a => [a.area.agent, a]))
  const areas = listed(names ?? [], (agent: string) => keys[`${AREA_KEYS}${agent}`]).map(h =>
    areaOf(h, keys, oldAreas.get(h.area.agent)),
  )
  const oldGroups = new Map((prev?.groups ?? []).map(g => [g.name, g]))
  const groups =
    groupHeads &&
    kept(
      prev?.groups,
      groupHeads.map(h => groupOf(h, keys, oldGroups.get(h.name))),
    )
  // Destructured: TestFrameKeysReachEveryRoute takes a dotted read of it for a frame key.
  const { deputy: oldDeputy }: Partial<RawBoard> = prev ?? {}
  const deputy = deputyHead && deputyOf(deputyHead, keys, oldDeputy)
  const jobs = listed(jobNames ?? [], name => keys[`${JOB_KEYS}${name}`])
  const features = featureNames && listed(featureNames, (name: string) => featureOf(name, keys))
  const board: RawBoard = {
    ...rest,
    groups: groups ?? [],
    leaders: kept(prev?.leaders, leaders),
    tasks: kept(prev?.tasks, tasks),
    areas: kept(prev?.areas, areas),
    jobs: kept(prev?.jobs, jobs),
    ...(features && { features: kept(prev?.features, features) }),
    ...(deputy && { deputy }),
  }
  if (!groups) Reflect.deleteProperty(board, 'groups')
  return board
}

// The entry script the document loaded, to compare with the one patrol serves; null in the dev server.
export function entryName(doc: Document): string | null {
  const src = doc.querySelector('script[type="module"][src]')?.getAttribute('src')
  return src ? (src.split(/[?#]/)[0].split('/').pop() ?? null) : null
}

export const OWN_UI: string | null = import.meta.env.DEV ? null : entryName(document)

type UpdatePhase = 'building' | 'restarting' | 'reloading'
type UpdateCmd = 'reload' | 'reset'
type Update = { boot: string; cmd: UpdateCmd; phase: UpdatePhase; seen: boolean }

const UPDATE_CMDS: UpdateCmd[] = ['reload', 'reset']
const IDLE_DETAIL: Record<string, string> = { reload: 'building', reset: 'draining' }

const UPDATE_TIMEOUT_MS = 180000

let update: Update | null = null
let updateTimer: ReturnType<typeof setTimeout> | undefined
const setUpdate = (next: Update | null) => {
  update = next
  listeners.forEach(l => l())
}
const updateRow = (b: Pick<Board, 'commands'> | null, cmd: UpdateCmd) => b?.commands?.find(c => c.cmd === cmd)
const queuedOrRunning = (row: CommandRow | undefined) => row?.state === 'queued' || row?.state === 'running'
const updateRuns = (b: Pick<Board, 'commands'> | null) => {
  for (const cmd of UPDATE_CMDS) {
    const row = updateRow(b, cmd)
    if (queuedOrRunning(row)) return row
  }
  return undefined
}

// The Update spot's line while a reload or reset, from the page or the sidebar, is queued or running.
export const reloadPhase = (b: Pick<Board, 'commands'> | null) => {
  const row = updateRuns(b)
  return row ? row.detail || IDLE_DETAIL[row.cmd] : undefined
}

// A reload or reset still waiting for patrol's own steps outlives the update timer.
export const updateLapses = (b: Pick<Board, 'commands'> | null) => !updateRuns(b)

export const updating = () => update !== null

// Restarts patrol, a reload after a rebuild, a reset after a fresh start; any other `which` is a reload.
export function startUpdate(which?: UpdateCmd) {
  const b = live.board
  if (update || !b?.boot) return
  const cmd: UpdateCmd = which === 'reset' ? 'reset' : 'reload'
  const mine: Update = { boot: b.boot, cmd, phase: 'building', seen: false }
  setUpdate(mine)
  clearTimeout(updateTimer)
  const expire = () => {
    if (update?.boot !== mine.boot) return
    if (updateLapses(live.board)) setUpdate(null)
    else updateTimer = setTimeout(expire, UPDATE_TIMEOUT_MS)
  }
  updateTimer = setTimeout(expire, UPDATE_TIMEOUT_MS)
  void run(cmd).then(ok => {
    if (!ok) setUpdate(null)
  })
}

function followUpdate(raw: RawBoard, prev: string | undefined) {
  if (!update) {
    if (!import.meta.env.DEV && OWN_UI && raw.ui && raw.ui !== OWN_UI && prev && raw.boot !== prev) location.reload()
    return
  }
  if (raw.boot !== update.boot) {
    setUpdate({ ...update, phase: 'reloading' })
    location.reload()
    return
  }
  const state = updateRow(raw, update.cmd)?.state
  const seen = update.seen || state === 'queued' || state === 'running'
  if (seen && state === 'failed') setUpdate(null)
  else if (seen !== update.seen || update.phase !== 'building') setUpdate({ ...update, phase: 'building', seen })
}

// The seq of each issue's newest event the director played since the page opened; a change plays it once.
const issueLast = (id: number) => director.last('item:' + id)?.event
export const useIssuePulse = (id: number) =>
  useSyncExternalStore(
    f => director.watch('item:' + id, f),
    () => issueLast(id)?.seq ?? 0,
  )
export const issuePulseKind = (id: number) => issueLast(id)?.kind ?? ''

// True when the board holds the keys the routes read.
export const covers = (b: Pick<Board, 'routes'>, routes: string[]) =>
  b.routes.includes('*') || routes.every(r => b.routes.includes(r))

// A stream starts with the whole board, or with a `patch` onto the snapshot `have` names; then patches follow.
let source: PageEvents | undefined
let routes = streamRoutes(routeOf(location.hash))
let lastSeq = 0
let unsentDue = true // the next frame reports the presses held while the stream was lost
const RETRY_MIN_MS = 1000
const RETRY_MAX_MS = 30_000
const RETRY_LOST_MAX_MS = 4000
// The last snapshot applied whole, which a new stream names to get only what changed since.
let held: { id: string; keys: Wire; raw: RawBoard } | null = null
let retryTimer: ReturnType<typeof setTimeout> | undefined
let retryMs = RETRY_MIN_MS
const closedSources = new WeakSet<PageEvents>()
let openSources: PageEvents[] = []
const closeSource = (es: PageEvents | undefined) => {
  if (!es) return
  closedSources.add(es)
  es.close()
  openSources = openSources.filter(o => o !== es)
}

// Names the cmux place the page is open in: patrol reopens the tab of a stream it refuses there.
function placeOf(query: URLSearchParams) {
  const own = new URLSearchParams(location.search)
  for (const name of ['in', 'bridge', 'kit']) {
    const value = own.get(name)
    if (value !== null) query.set(name, value)
  }
}

// The stream names the routes the page reads, so patrol builds only their sections; `after` continues the journal.
function connect(after = 0) {
  clearTimeout(retryTimer)
  if (rawFile()) return
  if (onTailnet() && !tailnetToken()) return // the tailnet refuses an unpaired phone's stream, one journal event each
  const query = new URLSearchParams(routes.map(r => ['route', r]))
  if (keyed()) placeOf(query)
  if (after) query.set('after', String(after))
  // Taken as of now: the old stream's later patches must not move the base of this one.
  const base = held
  if (base) query.set('have', base.id)
  const es = openStream('/patrol/api/stream?' + query.toString())
  released = false
  source = es
  openSources.push(es)
  // The stream's keys as merged so far and the board they gave; a patch replaces only the keys it names.
  let keys: Wire | null = base?.keys ?? null
  let raw: RawBoard | null = base?.raw ?? null
  // False after a torn or failed frame until the next whole one: `keys` then matches no snapshot.
  let synced = !!base
  // The text of the last whole frame and the keys it gave; a patch since then replaces `keys`.
  let lastText = ''
  let lastKeys: Wire | null = null
  const flushDue = () => {
    if (!unsentDue) return
    unsentDue = false
    void flushUnsent()
  }
  const apply = (next: Wire) => {
    keys = next
    raw = assemble(next, raw)
    const prev = live.board?.boot
    set({ board: overlay(normalize(raw)), connected: true, at: Date.now(), lostAt: 0 })
    flushDue()
    followUpdate(raw, prev)
  }
  // A frame that throws in `apply` goes to the page error report; the next frame still applies.
  const accept = (next: Wire) => {
    try {
      apply(next)
    } catch (e) {
      reportFrameError(e)
      return false
    }
    openSources.slice(0, openSources.indexOf(es)).forEach(closeSource)
    retryMs = RETRY_MIN_MS
    if (FIXTURE) {
      released = true
      closeSource(es)
    }
    return true
  }
  es.onmessage = ev => {
    if (closedSources.has(es)) return
    // A frame equal to the last one keeps the board its subscribers already read.
    if (keys && ev.data === lastText && keys === lastKeys) {
      synced = true
      set({ connected: true, at: Date.now(), lostAt: 0 })
      flushDue()
      return
    }
    let next: Wire
    try {
      next = JSON.parse(ev.data)
    } catch {
      synced = false
      return // a torn frame is followed by the next one
    }
    synced = accept(next)
    if (!synced) return
    lastText = ev.data
    lastKeys = next
  }
  es.addEventListener('patch', ev => {
    if (!keys || closedSources.has(es)) return
    let next: Wire
    try {
      const p: { set?: Wire; del?: string[] } = JSON.parse(String(ev.data))
      next = { ...keys, ...p.set }
      for (const k of p.del ?? []) Reflect.deleteProperty(next, k)
    } catch {
      synced = false
      return // a torn patch is followed by the next one
    }
    if (!accept(next)) synced = false
  })
  es.addEventListener('snapshot', ev => {
    if (closedSources.has(es) || !synced || !keys || !raw) return
    held = { id: String(ev.data), keys, raw }
  })
  es.addEventListener('event', ev => {
    if (source !== es) return
    try {
      const e: Event = JSON.parse(String(ev.data))
      if (e.seq && e.kind) {
        lastSeq = Math.max(lastSeq, e.seq)
        director.push(e)
      }
    } catch {
      /* a torn frame is dropped; the board still carries the state */
    }
  })
  es.onopen = () => {
    if (!closedSources.has(es)) set({ connected: true, lostAt: 0 })
  }
  es.onerror = () => {
    if (closedSources.has(es)) return
    if (source !== es) {
      closeSource(es)
      return
    }
    set({ connected: false, lostAt: live.lostAt || Date.now() })
    unsentDue = true
    if (update?.phase === 'building') setUpdate({ ...update, phase: 'restarting' })
    // The browser's own retry repeats the old URL, so the stream is reopened here; CLOSED is an HTTP error.
    const cap = es.readyState === CLOSED ? RETRY_MAX_MS : RETRY_LOST_MAX_MS
    es.close()
    clearTimeout(retryTimer)
    if (refused()) return // onAdmitted reopens it
    retryTimer = setTimeout(
      () => {
        closeSource(es)
        connect(lastSeq)
      },
      Math.min(retryMs, cap),
    )
    retryMs = Math.min(retryMs * 2, RETRY_MAX_MS)
  }
}
// A preview state's overlay loads before the stream opens, so its first frame already carries it.
if (FIXTURE_STATE) {
  const state = FIXTURE_STATE
  void import('../fixtures/states').then(m => {
    overlay = b => m.withState(state, b)
    connect()
  })
} else connect()

// A page route that reads other sections opens its stream first and closes the old one with the new one's first frame.
addEventListener('hashchange', () => {
  const next = streamRoutes(routeOf(location.hash))
  if (next.join() === routes.join()) return
  routes = next
  connect(lastSeq)
})

// Reopens the stream on the current routes at once.
export function reconnect() {
  openSources.slice().forEach(closeSource)
  retryMs = RETRY_MIN_MS
  connect(lastSeq)
}
onAdmitted(reconnect)

// A paired phone's GONE_MS outside a reload or reset.
export const PHONE_GONE_MS = 3000
let shownTimer: ReturnType<typeof setTimeout> | undefined

// A sleeping phone's stream can die with no error, so it is reopened when the page shows again; a reopened one can hang
// with no error too.
function reconnectPhone() {
  if (!fullPhone()) return
  const at = Date.now()
  set({ shownAt: at })
  reconnect()
  clearTimeout(shownTimer)
  shownTimer = setTimeout(() => {
    // Any open stream counts: a route change may have opened another since.
    if (released || openSources.some(es => es.readyState === OPEN)) return
    set({ connected: false, lostAt: live.lostAt || at })
  }, PHONE_GONE_MS)
}
let wasHidden = false
document.addEventListener('visibilitychange', () => {
  if (document.visibilityState === 'hidden') wasHidden = true
  else if (wasHidden) {
    wasHidden = false
    reconnectPhone()
  }
})
addEventListener('pageshow', e => {
  if (e.persisted) reconnectPhone()
})
addEventListener('online', reconnectPhone)

const subscribe = (l: () => void) => {
  listeners.add(l)
  return () => listeners.delete(l)
}

// Calls `l` with the live board on every change of the store, for what must hear it with no view mounted.
export const watchBoard = (l: (b: Board) => void) =>
  subscribe(() => {
    if (live.board) l(live.board)
  })

// Commands some button has fired and not yet settled, so every button of the same command shows it busy.
const firing = new Map<string, number>()
export function markFiring(key: string, on: boolean) {
  const n = (firing.get(key) ?? 0) + (on ? 1 : -1)
  if (n > 0) firing.set(key, n)
  else firing.delete(key)
  listeners.forEach(l => l())
}
// True while another holder than the caller (`mine`) has `key` firing.
export const useFiredByOthers = (key: string, mine: () => boolean) =>
  useSyncExternalStore(subscribe, () => (firing.get(key) ?? 0) > (mine() ? 1 : 0))

export const useUpdate = () => useSyncExternalStore(subscribe, () => update?.phase ?? null)

export const useLive = () => useSyncExternalStore(subscribe, () => live)

// A board the UI kit draws real blocks on instead of the live one.
export const BoardFixture = createContext<Board | null>(null)

export function useBoard() {
  const shown = useContext(BoardFixture)
  const board = useSyncExternalStore(subscribe, () => live.board)
  return shown ?? board
}

// A slice of the shown board (BoardFixture's, else the live one) that keeps its object while `equal` holds, so a frame
// that leaves the slice alone renders nothing; null before the board arrives.
export function useBoardSlice<T>(select: (b: Board | null) => T, equal: (a: T, b: T) => boolean = Object.is): T {
  const shown = useContext(BoardFixture)
  const last = useRef<{ b: Board | null; select: (b: Board | null) => T; out: T } | null>(null)
  const read = () => {
    const b = shown ?? live.board
    const was = last.current
    if (was && was.b === b && was.select === select) return was.out
    const next = select(b)
    const out = was && equal(was.out, next) ? was.out : next
    last.current = { b, select, out }
    return out
  }
  return useSyncExternalStore(subscribe, read)
}

// A slice of the loaded board that keeps its identity while `equal` holds; for views mounted once the board arrived.
export function useBoardKey<T>(select: (b: Board) => T, equal: (a: T, b: T) => boolean = Object.is): T {
  return useBoardSlice(b => {
    if (!b) throw new Error('board not loaded')
    return select(b)
  }, equal)
}

const useConnected = () => useSyncExternalStore(subscribe, () => live.connected)
const useLost = () => useSyncExternalStore(subscribe, () => live.lostAt)
const useShown = () => useSyncExternalStore(subscribe, () => live.shownAt)
const useFrameAt = () => useSyncExternalStore(subscribe, () => live.at)
// The live board is there and its stream is lost.
const useCut = () => useSyncExternalStore(subscribe, () => !!live.board && !live.connected)

export const STALE_MS = 70000

// True once Date.now() reaches `at` (> 0); one timer to that moment, re-armed when `at` changes.
export function useDeadline(at: number): boolean {
  const [hit, setHit] = useState(0)
  useEffect(() => {
    if (at <= 0) return
    const t = setTimeout(() => setHit(at), Math.max(0, at - Date.now()))
    return () => clearTimeout(t)
  }, [at])
  return at > 0 && hit === at
}

// The board, the connection and the last frame time `at`; callers print an age with their own `useNow`.
export function useHealth() {
  const connected = useConnected()
  const last = useFrameAt()
  const lost = useLost()
  const b = useBoard()
  const phase = useUpdate()
  const [goneLostAt] = useState(() => Date.now() - 31000)
  const offline = FIXTURE_STATE === 'offline'
  const goneFixture = FIXTURE_STATE === 'gone' || FIXTURE_STATE === 'phone-gone'
  const hbStale = FIXTURE_STATE === 'hb-stale'
  const at = hbStale ? last - 5 * 60_000 : last
  const up = connected && !offline && !goneFixture
  const lostAt = goneFixture ? goneLostAt : lost
  const late = useDeadline(up && last > 0 && !FIXTURE ? last + STALE_MS : 0)
  const shownAt = useShown()
  // Until the first board the link is not lost yet, only unopened.
  const short = fullPhone() && !!b && !reloadPhase(b)
  const due = short ? Math.max(lostAt, shownAt) + PHONE_GONE_MS : lostAt + GONE_MS
  const out = useDeadline(!up && lostAt > 0 ? due : 0)
  return {
    b,
    connected: up,
    at,
    stale: up && (hbStale || late),
    update: phase,
    lostAt,
    gone: linkState(up, lostAt, out ? lostAt + GONE_MS : lostAt, phase !== null) === 'gone',
  }
}
// For views mounted only once the board has arrived.
export function useLoadedBoard(): Board {
  const b = useBoard()
  if (!b) throw new Error('board not loaded')
  return b
}
export const useSteward = () => useBoardKey(b => b.steward)

export type StartScope = 'steward' | 'patrol' | 'network' | 'tasks' | 'reviews'

// The phase of a restart under way: from this page, from the sidebar or a land, or a lost stream.
export function useRestart(): string | undefined {
  const phase = useUpdate()
  const cut = useCut()
  const reloading = useBoardSlice(reloadPhase, Object.is)
  return phase ?? reloading ?? (cut ? 'restarting' : undefined)
}

// The feature whose page the actions below sit on: while it is not live, all of them are held.
export const FeatureSurface = createContext<string | undefined>(undefined)

// Why the board holds back an action of `scope` or on `surface`; '' when it does not.
function heldWhy(b: Board | null, scope?: StartScope, surface?: string): string {
  if (!b) return ''
  const down = b.features?.some(f => f.name === surface && !f.live)
  const off = surface && down ? handWhy(b, surface) : undefined
  if (!scope && !off) return ''
  if (b.state === 'stopping') return 'patrol stopping'
  if (off) return off
  const why = scope === 'tasks' || scope === 'reviews' ? handWhy(b, scope) : undefined
  if (why) return why
  if (scope === 'network' && b.state.startsWith('held')) return 'feature held'
  if (scope === 'steward' && b.steward.held) return 'steward intake paused'
  return ''
}

// Whether an action may run now: a live stream first, then what the board holds for its `scope` and FeatureSurface.
export function useAvailable(scope?: StartScope): { ok: boolean; reason?: string } {
  const fixtureShown = useContext(BoardFixture) !== null
  const surface = useContext(FeatureSurface)
  const cut = useCut()
  const updatingNow = useUpdate() !== null
  const why = useBoardSlice(
    useCallback((b: Board | null) => heldWhy(b, scope, surface), [scope, surface]),
    Object.is,
  )
  if (!fixtureShown && cut) return { ok: false, reason: 'patrol not answering' }
  if (!fixtureShown && updatingNow) return { ok: false, reason: 'patrol is updating' }
  return why ? { ok: false, reason: why } : { ok: true }
}
export const token = () => live.board?.token ?? ''

// A value kept in localStorage and shared by every hook and tab using its key.
const persistListeners = new Map<string, Set<() => void>>()
const isUpdater = <T>(v: T | ((p: T) => T)): v is (p: T) => T => typeof v === 'function'

function parse<T>(raw: string | null, initial: T): T {
  if (raw === null) return initial
  try {
    const parsed: T = JSON.parse(raw)
    return parsed
  } catch {
    return initial
  }
}

export function setPersistent<T>(key: string, v: T) {
  const k = 'patrol:' + key
  if (v === '') localStorage.removeItem(k)
  else localStorage.setItem(k, JSON.stringify(v))
  persistListeners.get(k)?.forEach(l => l())
}

export const hasPersistent = (key: string) => localStorage.getItem('patrol:' + key) !== null

export function usePersistent<T>(key: string, initial: T): [T, (v: T | ((p: T) => T)) => void] {
  const k = 'patrol:' + key
  const subscribe = useCallback(
    (l: () => void) => {
      const set = persistListeners.get(k) ?? new Set()
      set.add(l)
      persistListeners.set(k, set)
      const onStorage = (e: StorageEvent) => e.key === k && l()
      addEventListener('storage', onStorage)
      return () => {
        set.delete(l)
        removeEventListener('storage', onStorage)
      }
    },
    [k],
  )
  const raw = useSyncExternalStore(subscribe, () => localStorage.getItem(k))
  const value = useMemo(() => parse(raw, initial), [raw, initial])
  const update = (v: T | ((p: T) => T)) => {
    const next = isUpdater(v) ? v(parse(localStorage.getItem(k), initial)) : v
    setPersistent(key, next)
  }
  return [value, update]
}

const CLOCK_MS = 15_000
const clockListeners = new Set<() => void>()
let clock = nowSec()
let clockTimer: ReturnType<typeof setInterval> | undefined

const subscribeClock = (l: () => void) => {
  clock = nowSec()
  clockListeners.add(l)
  clockTimer ??= setInterval(() => {
    clock = nowSec()
    clockListeners.forEach(f => f())
  }, CLOCK_MS)
  return () => {
    clockListeners.delete(l)
    if (clockListeners.size === 0) {
      clearInterval(clockTimer)
      clockTimer = undefined
    }
  }
}

// The page clock in epoch seconds: one shared interval ticks every age on the page.
export const usePageClock = () => useSyncExternalStore(subscribeClock, () => clock)

export function useNow(every = 1000) {
  const [now, setNow] = useState(Date.now)
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), every)
    return () => clearInterval(t)
  }, [every])
  return now
}
