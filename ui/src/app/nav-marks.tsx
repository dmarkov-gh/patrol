import clsx from 'clsx'
import { Pause, Unplug, type LucideIcon } from 'lucide-react'
import { createContext, useCallback, useContext, useEffect, useRef, useState } from 'react'

import { jobDown, navMark, type NavMark, type Now } from '../lib/board'
import { sameList, useBoardSlice } from '../lib/store'
import { usePlayed } from '../live/use'
import { FOREMAN, INSPECTOR, LEADER_PAGE, STEWARD } from '../pages/leader/leader'

import type { Board } from '../lib/types'

export type Flash = 'ok' | 'fail'

type Flashes = Partial<Record<string, Flash>>

const HOLD_MS = 1200

const NOW_TONE: Record<Now, string> = { sleep: 't-idle', busy: 't-work', ok: 't-done', fail: 't-fail' }

const capped = (n: number) => (n > 99 ? '99+' : String(n))

// The dot of what runs now; a flash pops it and bursts a ring off it, `loop` repeats that for a still catalogue.
export function NowDot({ now, loop }: { now: Now; loop?: boolean }) {
  const flash = now === 'ok' || now === 'fail'
  const repeat = loop ? { animationIterationCount: 'infinite', animationDelay: '.6s' } : undefined
  return (
    <span className="relative inline-block size-2 flex-none" data-now={now}>
      {flash && (
        <span
          key={now + String(loop)}
          className={clsx('mark-burst absolute inset-0 rounded-full bg-[var(--t)]', NOW_TONE[now])}
          style={repeat}
        />
      )}
      <span
        key={now}
        className={clsx(
          'absolute inset-0 rounded-full bg-[var(--t)] ring-2 ring-bg',
          NOW_TONE[now],
          now === 'busy' && 'animate-pulse',
          flash && 'mark-pop',
        )}
        style={flash ? repeat : undefined}
      />
    </span>
  )
}

// The dot at the nav icon's bottom right.
function NowMark({ now, loop }: { now: Now; loop?: boolean }) {
  return (
    <span className="absolute -right-1.5 -bottom-1.5 flex size-2">
      <NowDot now={now} loop={loop} />
    </span>
  )
}

// A nav icon with its marks: the count top-right, bottom-right the pause, or the dot of what it does now; not live
// crosses the icon out. `lost` draws the unplug alone, `stale` the icon alone.
export function NavIcon({
  icon: Icon,
  mark,
  link = 'up',
  loop,
}: {
  icon: LucideIcon
  mark: NavMark
  link?: 'up' | 'lost' | 'stale'
  loop?: boolean
}) {
  const up = link === 'up'
  const Shown = link === 'lost' ? Unplug : Icon
  const dead = up && mark.off === 'not-live'
  const held = up && (mark.off === 'not-ready' || mark.off === 'intake-off')
  return (
    <span className="relative flex flex-none" data-off={up ? mark.off : undefined}>
      <Shown className={clsx('size-5 flex-none', link === 'lost' && 'text-fail', dead && 'opacity-45')} />
      {dead && (
        <span className="absolute top-1/2 left-1/2 h-[1.5px] w-6 -translate-x-1/2 -translate-y-1/2 -rotate-45 rounded bg-current ring-2 ring-bg" />
      )}
      {up && mark.count > 0 && (
        <span
          className={clsx(
            'badge-t absolute -top-2.5 -right-2.5 flex h-3.5 min-w-3.5 items-center justify-center rounded-full px-1 text-[9px] font-semibold tabular-nums',
            't-' + (mark.tone ?? 'fail'),
          )}
        >
          {capped(mark.count)}
        </span>
      )}
      {held && (
        <span className="absolute -right-2 -bottom-2 flex size-3.5 items-center justify-center rounded-full bg-bg">
          <Pause className="t-you size-2.5 fill-current text-[var(--t)]" />
        </span>
      )}
      {up && !dead && !held && <NowMark now={mark.now} loop={loop} />}
    </span>
  )
}

const FAILED_STEP = ['failed', 'lost', 'blocked']
const FAILED_RUN = ['timeout', 'tokens', 'no answer', 'lost']

// How a step or a run ended as a flash: none for one the user stopped or closed.
function flashOf(result: unknown, failed: string[], quiet: string): Flash | undefined {
  const r = typeof result === 'string' ? result : ''
  if (r === quiet) return undefined
  return failed.includes(r) ? 'fail' : 'ok'
}

const resultOf = (payload: unknown) =>
  typeof payload === 'object' && payload !== null && 'result' in payload ? payload.result : undefined

type Seen = { runs: Set<string>; ran: Map<string, number> }

// The ended leader runs ever seen: a run list that drops out and returns adds none.
function seenOf(b: Board, prev: Seen | null): Seen {
  const runs = new Set<string>(prev?.runs)
  for (const l of b.leaders) for (const r of l.runs ?? []) if (r.ended) runs.add(l.role + ':' + r.id)
  return { runs, ran: new Map(b.jobs.map(j => [j.name, j.ran ?? 0])) }
}

// The nav id of the leader holding item `id`.
function leaderOfItem(b: Board, id: number): string | undefined {
  if (b.steward.issues.some(i => i.id === id)) return STEWARD
  if (b.leaders.find(l => l.role === INSPECTOR)?.cards.some(c => c.id === id)) return INSPECTOR
  if (b.tasks.some(t => t.parts.some(p => p.id === id))) return FOREMAN
  return undefined
}

// Flashes by id, each held HOLD_MS after `raise`.
function useHeld(): [Flashes, (id: string, kind: Flash) => void] {
  const [flash, setFlash] = useState<Flashes>({})
  const timers = useRef(new Map<string, ReturnType<typeof setTimeout>>())

  const raise = useCallback((id: string, kind: Flash) => {
    setFlash(f => ({ ...f, [id]: kind }))
    clearTimeout(timers.current.get(id))
    timers.current.set(
      id,
      setTimeout(() => {
        timers.current.delete(id)
        setFlash(f => Object.fromEntries(Object.entries(f).filter(([k]) => k !== id)))
      }, HOLD_MS),
    )
  }, [])

  useEffect(() => {
    const held = timers.current
    return () => held.forEach(clearTimeout)
  }, [])

  return [flash, raise]
}

// The flash of each nav id, held 1200 ms: a step or a leader's run that ended, a job that ran. What the first board
// already holds draws none.
export function useNavFlash(b: Board | null): Flashes {
  const [flash, raise] = useHeld()
  const board = useRef(b)
  const seen = useRef<Seen | null>(null)

  usePlayed(({ event }) => {
    const cur = board.current
    if (event.kind !== 'step.ended' || !cur || !event.item) return
    const role = leaderOfItem(cur, event.item)
    const kind = flashOf(resultOf(event.payload), FAILED_STEP, 'stopped')
    if (role && kind) raise(LEADER_PAGE[role], kind)
  })

  useEffect(() => {
    board.current = b
    if (!b) return
    const prev = seen.current
    seen.current = seenOf(b, prev)
    if (!prev) return
    const hits = new Map<string, Flash>()
    const hit = (id: string, kind: Flash | undefined) => {
      if (kind && hits.get(id) !== 'fail') hits.set(id, kind)
    }
    for (const l of b.leaders) {
      for (const r of l.runs ?? []) {
        if (r.ended && !prev.runs.has(l.role + ':' + r.id))
          hit(LEADER_PAGE[l.role], flashOf(r.result, FAILED_RUN, 'closed'))
      }
    }
    for (const j of b.jobs) {
      if (prev.ran.has(j.name) && prev.ran.get(j.name) !== (j.ran ?? 0)) hit('patrol', jobDown(j) ? 'fail' : 'ok')
    }
    hits.forEach((kind, id) => raise(id, kind))
  }, [b, raise])

  return flash
}

// The flash of each nav id, from the one useNavFlash the shell runs.
export const NavFlashContext = createContext<Flashes>({})

export type HeroBeat = { key: number; item?: number; run?: boolean; kind: Flash }

const BEAT_MS = 3000

type LeaderRuns = NonNullable<Board['leaders'][number]['runs']>
const NO_RUNS: LeaderRuns = []
const NO_ITEMS: number[] = []

const sameRuns = (a: LeaderRuns | null, b: LeaderRuns | null) => a === b || (!!a && !!b && sameList(a, b))

// The ids of the items leaderOfItem gives to `role`.
function itemsOf(b: Board, role: string): number[] {
  const steward = b.steward.issues.map(i => i.id)
  if (role === STEWARD) return steward
  const taken = new Set(steward)
  const cards = b.leaders.find(l => l.role === INSPECTOR)?.cards ?? []
  const inspector = cards.map(c => c.id).filter(id => !taken.has(id))
  if (role === INSPECTOR) return inspector
  if (role !== FOREMAN) return NO_ITEMS
  inspector.forEach(id => taken.add(id))
  return b.tasks.flatMap(t => t.parts.map(p => p.id)).filter(id => !taken.has(id))
}

// The ends a leader's hero draws, each held BEAT_MS: a step of its items, a run of its own. The first board draws none.
export function useLeaderBeats(role: string): HeroBeat[] {
  const runs = useBoardSlice(b => (b ? (b.leaders.find(l => l.role === role)?.runs ?? NO_RUNS) : null), sameRuns)
  const items = useBoardSlice(
    useCallback((b: Board | null) => (b ? itemsOf(b, role) : NO_ITEMS), [role]),
    sameList,
  )
  const [beats, setBeats] = useState<HeroBeat[]>([])
  const held = useRef(items)
  const seen = useRef<Set<string> | null>(null)
  const count = useRef(0)
  const timers = useRef(new Set<ReturnType<typeof setTimeout>>())

  const add = useCallback((beat: Omit<HeroBeat, 'key'>) => {
    count.current += 1
    const key = count.current
    setBeats(xs => [...xs, { ...beat, key }])
    const timer = setTimeout(() => {
      timers.current.delete(timer)
      setBeats(xs => xs.filter(x => x.key !== key))
    }, BEAT_MS)
    timers.current.add(timer)
  }, [])

  usePlayed(({ event }) => {
    if (event.kind !== 'step.ended' || !event.item || !held.current.includes(event.item)) return
    const kind = flashOf(resultOf(event.payload), FAILED_STEP, 'stopped')
    if (kind) add({ item: event.item, kind })
  })

  useEffect(() => {
    held.current = items
  }, [items])

  useEffect(() => {
    if (!runs) return
    const prev = seen.current
    seen.current = new Set([...(prev ?? []), ...runs.filter(r => r.ended).map(r => String(r.id))])
    if (!prev) return
    for (const r of runs) {
      const kind = r.ended && !prev.has(String(r.id)) ? flashOf(r.result, FAILED_RUN, 'closed') : undefined
      if (kind) add({ run: true, kind })
    }
  }, [runs, add])

  useEffect(() => {
    const held = timers.current
    return () => held.forEach(clearTimeout)
  }, [])

  return beats
}

// What the nav tab `id` draws now: the hero of its page shows the same.
export function useNavNow(id: string): Now {
  const flash = useContext(NavFlashContext)[id]
  return useBoardSlice(b => navMark(b, id, flash).now)
}

type RunEnd = { id: number | string; ended?: number; result?: string }

const ITEM = 'item'

// The flash of items that are not a leader's: a step of one of `items` that ended, a run of `runs` that newly ended.
// Runs ended at the first render draw none.
export function useItemFlash({ items, runs }: { items?: number[]; runs?: RunEnd[] }): Flash | undefined {
  const [flash, raise] = useHeld()
  const seen = useRef<Set<string> | null>(null)

  usePlayed(({ event }) => {
    if (event.kind !== 'step.ended' || !event.item || !items?.includes(event.item)) return
    const kind = flashOf(resultOf(event.payload), FAILED_STEP, 'stopped')
    if (kind) raise(ITEM, kind)
  })

  useEffect(() => {
    if (!runs) return
    const ended = new Set(runs.filter(r => r.ended).map(r => String(r.id)))
    const prev = seen.current
    seen.current = ended
    if (!prev) return
    let hit: Flash | undefined
    for (const r of runs) {
      if (!r.ended || prev.has(String(r.id))) continue
      const kind = flashOf(r.result, FAILED_RUN, 'closed')
      if (kind && hit !== 'fail') hit = kind
    }
    if (hit) raise(ITEM, hit)
  }, [runs, raise])

  return flash[ITEM]
}
