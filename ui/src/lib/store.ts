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
import { onTailnet, tailnetToken } from './entry'

import type { ItemSummary } from '../api/tracker'
import type { Event } from '../api/journal'
import type { CommandRow, Dashboard, LeaderCard } from '../api/web'
import type { Board, IssueRow, StewardView } from './types'

type Live = { board: Board | null; connected: boolean; at: number; lostAt: number }
type RawBoard = Dashboard

let live: Live = { board: null, connected: false, at: 0, lostAt: Date.now() }
const listeners = new Set<() => void>()
const reportFrameError = (e: unknown) => {
  const [message, stack] = e instanceof Error ? [e.message, e.stack ?? ''] : [String(e), '']
  reportOnce('stream frame: ' + message, stack)
}
// A listener that throws must not keep the frame from the others.
const set = (next: Partial<Live>) => {
  live = { ...live, ...next }
  listeners.forEach(l => {
    try {
      l()
    } catch (e) {
      reportFrameError(e)
    }
  })
}

const FIXTURE_STATE = fixtureState()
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
  // A pocket stream carries no sessions, so there an unended step marks it.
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

// A leader as the stream's keys hold it: its card ids in order, each card under `leaders/<role>/<id>`.
type Head = Omit<LeaderCard, 'cards'> & { cards: (number | ItemSummary)[] }
const CARD_KEYS = 'leaders/'
type CardKey = `${typeof CARD_KEYS}${string}`
type Wire = Omit<RawBoard, 'leaders'> & { leaders?: Head[] } & { [key: CardKey]: ItemSummary | undefined }
const headOf = new WeakMap<LeaderCard, Head>()

function leaderOf(h: Head, keys: Wire, old: LeaderCard | undefined): LeaderCard {
  const cards: ItemSummary[] = []
  for (const c of h.cards) {
    const v = typeof c === 'number' ? keys[`${CARD_KEYS}${h.role}/${c}`] : c
    if (v) cards.push(v)
  }
  const same = !!old && old.role === h.role && sameList(old.cards, cards)
  if (same && headOf.get(old) === h) return old
  const l: LeaderCard = { ...h, cards: same ? old.cards : cards }
  headOf.set(l, h)
  return l
}

// The board of the stream's keys; a leader whose head and cards a patch left alone stays the object of prev.
export function assemble(keys: Wire, prev: RawBoard | null): RawBoard {
  const { leaders: heads, ...rest } = keys
  for (const k of Object.keys(rest)) if (k.startsWith(CARD_KEYS)) Reflect.deleteProperty(rest, k)
  const old = prev?.leaders ?? []
  const leaders = (heads ?? []).map((h, n) => leaderOf(h, keys, old[n]))
  return { ...rest, leaders: prev && sameList(old, leaders) ? old : leaders }
}

// The entry script the document loaded, to compare with the one patrol serves; null in the dev server.
export function entryName(doc: Document): string | null {
  const src = doc.querySelector('script[type="module"][src]')?.getAttribute('src')
  return src ? (src.split(/[?#]/)[0].split('/').pop() ?? null) : null
}

export const OWN_UI: string | null = import.meta.env.DEV ? null : entryName(document)

type UpdatePhase = 'building' | 'restarting' | 'reloading'
type UpdateCmd = 'reload' | 'reset'
type Update = { token: string; cmd: UpdateCmd; phase: UpdatePhase; seen: boolean }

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
  if (update || !b?.token) return
  const cmd: UpdateCmd = which === 'reset' ? 'reset' : 'reload'
  const mine: Update = { token: b.token, cmd, phase: 'building', seen: false }
  setUpdate(mine)
  clearTimeout(updateTimer)
  const expire = () => {
    if (update?.token !== mine.token) return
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
    if (!import.meta.env.DEV && OWN_UI && raw.ui && raw.ui !== OWN_UI && prev && raw.token !== prev) location.reload()
    return
  }
  if (raw.token !== update.token) {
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

// The whole board comes on (re)connect, then `patch` events of the keys that changed.
let source: EventSource | undefined
let routes = streamRoutes(routeOf(location.hash))
let lastSeq = 0
let unsentDue = true // the next frame reports the presses held while the stream was lost
const RETRY_MIN_MS = 1000
const RETRY_MAX_MS = 30_000
let retryTimer: ReturnType<typeof setTimeout> | undefined
let retryMs = RETRY_MIN_MS
const closedSources = new WeakSet<EventSource>()
let openSources: EventSource[] = []
const closeSource = (es: EventSource | undefined) => {
  if (!es) return
  closedSources.add(es)
  es.close()
  openSources = openSources.filter(o => o !== es)
}

// The stream names the routes the page reads, so patrol builds only their sections; `after` continues the journal.
function connect(after = 0) {
  clearTimeout(retryTimer)
  if (onTailnet() && !tailnetToken()) return // the tailnet refuses an unpaired phone's stream, one journal event each
  const query = new URLSearchParams(routes.map(r => ['route', r]))
  if (after) query.set('after', String(after))
  const es = new EventSource('/patrol/api/stream?' + query.toString())
  source = es
  openSources.push(es)
  // The stream's keys as merged so far and the board they gave; a patch replaces only the keys it names.
  let keys: Wire | null = null
  let raw: RawBoard | null = null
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
    const prev = live.board?.token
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
    return true
  }
  es.onmessage = ev => {
    if (closedSources.has(es)) return
    // A frame equal to the last one keeps the board its subscribers already read.
    if (keys && ev.data === lastText && keys === lastKeys) {
      set({ connected: true, at: Date.now(), lostAt: 0 })
      flushDue()
      return
    }
    let next: Wire
    try {
      next = JSON.parse(ev.data)
    } catch {
      return // a torn frame is followed by the next one
    }
    if (!accept(next)) return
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
      return // a torn patch is followed by the next one
    }
    accept(next)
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
    set({ connected: false, lostAt: live.lostAt || Date.now() })
    unsentDue = true
    if (update?.phase === 'building') setUpdate({ ...update, phase: 'restarting' })
    // A source that is CLOSED after an HTTP error never retries itself; a CONNECTING one is the browser's own retry.
    if (source === es && es.readyState === EventSource.CLOSED) {
      retryTimer = setTimeout(() => {
        closeSource(es)
        connect(lastSeq)
      }, retryMs)
      retryMs = Math.min(retryMs * 2, RETRY_MAX_MS)
    }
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

// Reopens the stream on the current routes; the browser's own retry stops after a failed response.
export function reconnect() {
  openSources.slice().forEach(closeSource)
  retryMs = RETRY_MIN_MS
  connect(lastSeq)
}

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
  const goneFixture = FIXTURE_STATE === 'gone'
  const hbStale = FIXTURE_STATE === 'hb-stale'
  const at = hbStale ? last - 5 * 60_000 : last
  const up = connected && !offline && !goneFixture
  const lostAt = goneFixture ? goneLostAt : lost
  const late = useDeadline(up && last > 0 ? last + STALE_MS : 0)
  const out = useDeadline(!up && lostAt > 0 ? lostAt + GONE_MS : 0)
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
