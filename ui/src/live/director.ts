import type { Event } from '../api/journal'

export type Played = { event: Event; lane: string; start: number; dwell: number }

export const DWELL_MS = 350
export const FLOOR_MS = 90
// The time a backlog may take to play out at the most before each dwell shrinks to share it.
export const BUDGET_MS = 1400

type Lane = { queue: Event[]; now: Played | null; last: Played | null; timer?: ReturnType<typeof setTimeout> }

// The most specific entity the event belongs to.
export function laneOf(e: Pick<Event, 'item' | 'session' | 'task'>): string {
  if (e.item) return 'item:' + e.item
  if (e.session) return 'session:' + e.session
  if (e.task) return 'task:' + e.task
  return 'patrol'
}

// Dwell of the event about to play with `waiting` behind it: full when the lane is calm, shared out when it backs up.
export function dwellFor(waiting: number): number {
  return Math.round(Math.min(DWELL_MS, Math.max(FLOOR_MS, BUDGET_MS / (waiting + 1))))
}

// Plays journal events one after another per lane, each for its dwell; nothing is dropped.
export function createDirector() {
  const lanes = new Map<string, Lane>()
  const seen = new Set<number>()
  const played = new Set<(p: Played) => void>()
  const watchers = new Map<string, Set<() => void>>()
  const anyWatch = new Set<() => void>()
  let active: Played[] = []
  let lastSeq = 0

  const lane = (id: string) => {
    let l = lanes.get(id)
    if (!l) lanes.set(id, (l = { queue: [], now: null, last: null }))
    return l
  }
  const notify = (id: string) => {
    active = [...lanes.values()].flatMap(o => o.now ?? [])
    watchers.get(id)?.forEach(f => f())
    anyWatch.forEach(f => f())
  }

  function next(id: string) {
    const l = lanes.get(id)
    if (!l) return
    const e = l.queue.shift()
    if (!e) {
      l.now = null
      l.timer = undefined
      if (!watchers.get(id)?.size) lanes.delete(id)
      notify(id)
      return
    }
    // A hidden tab has no one to watch it: catch up at once.
    const dwell = typeof document !== 'undefined' && document.hidden ? 0 : dwellFor(l.queue.length)
    const p: Played = { event: e, lane: id, start: Date.now(), dwell }
    l.now = l.last = p
    notify(id)
    played.forEach(f => f(p))
    l.timer = setTimeout(() => next(id), dwell)
  }

  return {
    // Queues the event on its lane; one seen before is ignored.
    push(e: Event) {
      if (seen.has(e.seq)) return
      seen.add(e.seq)
      if (seen.size > 5000) for (const s of seen) if (s < lastSeq - 2000) seen.delete(s)
      lastSeq = Math.max(lastSeq, e.seq)
      const id = laneOf(e)
      const l = lane(id)
      l.queue.push(e)
      if (!l.timer) next(id)
    },
    // Called as each event starts to play.
    subscribe(f: (p: Played) => void) {
      played.add(f)
      return () => void played.delete(f)
    },
    // Called when a lane starts or ends an event.
    watch(id: string | null, f: () => void) {
      if (id === null) {
        anyWatch.add(f)
        return () => void anyWatch.delete(f)
      }
      const s = watchers.get(id) ?? new Set()
      s.add(f)
      watchers.set(id, s)
      return () => {
        s.delete(f)
        if (s.size) return
        if (watchers.get(id) === s) watchers.delete(id)
        const l = lanes.get(id)
        if (l && !l.queue.length && !l.now && !l.timer) lanes.delete(id)
      }
    },
    last: (id: string) => lanes.get(id)?.last ?? null,
    // The newest event `match` takes that started within its dwell, for a view that mounts just after it began.
    recent(match: (e: Event) => boolean, now = Date.now()) {
      let hit: Played | undefined
      for (const l of lanes.values()) {
        const p = l.last
        if (p && now - p.start <= p.dwell && match(p.event) && (!hit || p.start >= hit.start)) hit = p
      }
      return hit
    },
    backlog: (id: string) => lanes.get(id)?.queue.length ?? 0,
    // Every lane's event playing now; a new array whenever one starts or ends.
    active: () => active,
    reset() {
      for (const l of lanes.values()) clearTimeout(l.timer)
      lanes.clear()
      seen.clear()
      active = []
      lastSeq = 0
    },
  }
}

export const director = createDirector()
