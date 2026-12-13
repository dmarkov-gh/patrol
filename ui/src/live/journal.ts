import { useEffect, useSyncExternalStore } from 'react'

import { shownRows } from '../lib/rows'
import { getJournal } from '../lib/api'
import { errorText } from '../lib/error'
import { isChatter } from '../lib/events'
import { director } from './director'

import type { Event } from '../api/journal'

export type Filter = { task?: string; item?: number; session?: string; agent?: string; kinds?: string[] }

// `floor` is the lowest seq an anchor read reached, 0 before one.
export type Feed = { events: Event[]; more: boolean; loading: boolean; err: string; floor: number }

export const STORE_TTL_MS = 60_000
export const KEEP = 500

export function matches(f: Filter, e: Event, chatter: boolean): boolean {
  if (!chatter && isChatter(e.kind)) return false
  if (f.task !== undefined && e.task !== f.task) return false
  if (f.item !== undefined && e.item !== f.item) return false
  if (f.session !== undefined && e.session !== f.session) return false
  if (f.agent && e.actor !== f.agent) return false
  return !f.kinds?.length || f.kinds.includes(e.kind)
}

// `reach` reads every event from that seq up to `before`.
const query = (f: Filter, chatter: boolean, before?: number, reach?: number) => {
  const q = new URLSearchParams()
  if (f.task) q.set('task', f.task)
  if (f.item) q.set('item', String(f.item))
  if (f.session) q.set('session', f.session)
  if (f.agent) q.set('agent', f.agent)
  if (f.kinds?.length) q.set('kind', f.kinds.join(','))
  if (before) q.set('before', String(before))
  if (reach) q.set('after', String(reach - 1))
  if (!chatter) q.set('chatter', '0')
  q.set('limit', String(reach ? KEEP : shownRows()))
  return q
}

// Newest first by time, one row per seq; a copy without deliveries keeps the known ones.
export function merge(have: Event[], add: Event[]): Event[] {
  const bySeq = new Map(have.map(e => [e.seq, e]))
  for (const e of add) {
    const known = bySeq.get(e.seq)?.deliveries
    bySeq.set(e.seq, known && !e.deliveries ? { ...e, deliveries: known } : e)
  }
  return [...bySeq.values()].sort((a, b) => b.at - a.at || b.seq - a.seq)
}

// The lowest journal seq of events, 0 for none: a call row has a negative seq and pages nothing.
export function oldestSeq(events: Event[]): number {
  return events.reduce((low, e) => (e.seq > 0 && (!low || e.seq < low) ? e.seq : low), 0)
}

const EMPTY: Feed = { events: [], more: false, loading: false, err: '', floor: 0 }

// One entity's timeline kept while a view shows it: loaded pages, plus each event as the director starts to play it.
function createStore(f: Filter, chatter: boolean, drop: () => void) {
  let state = EMPTY
  const listeners = new Set<() => void>()
  let off: (() => void) | undefined
  let idle: ReturnType<typeof setTimeout> | undefined
  let ctl: AbortController | undefined
  let rctl: AbortController | undefined
  let loaded = false
  let expanded = false // the user asked for more: up to KEEP stay, else the newest window
  const set = (next: Partial<Feed>) => {
    state = { ...state, ...next }
    listeners.forEach(l => l())
  }
  const keep = () => (expanded ? KEEP : shownRows())
  // The events the store may hold; a cut says there are more.
  const kept = (events: Event[]): Partial<Feed> =>
    events.length > keep() ? { events: events.slice(0, keep()), more: true } : { events }

  async function load(older: boolean, reach = 0) {
    ctl?.abort()
    const mine = (ctl = new AbortController())
    set({ loading: true })
    const before = older || reach ? oldestSeq(state.events) : undefined
    try {
      const page = (await getJournal(query(f, chatter, before, reach), mine.signal)) ?? []
      if (mine.signal.aborted) return
      const full = page.length >= (reach ? KEEP : shownRows())
      const events = merge(state.events, page)
      if (older || reach) expanded = true
      set({
        ...(expanded ? { events } : kept(events)),
        loading: false,
        err: '',
        more: older || !loaded ? full : state.more,
        ...(reach ? { floor: reach } : {}),
      })
      loaded = true
    } catch (e) {
      if (!mine.signal.aborted) set({ loading: false, err: errorText(e) })
    }
  }

  // Reloads the newest page without the loading state, so what changed since (deliveries) shows.
  async function refresh() {
    if (state.loading) return
    rctl?.abort()
    const mine = (rctl = new AbortController())
    try {
      const page = (await getJournal(query(f, chatter), mine.signal)) ?? []
      if (!mine.signal.aborted && !state.loading) set(kept(merge(state.events, page)))
    } catch {
      // The next refresh retries.
    }
  }

  // The newest window stays until `older` or `reach` asks for more; then up to KEEP.
  function live(e: Event) {
    const head = state.events[0]
    set(kept(!head || e.seq > head.seq ? [e, ...state.events] : merge(state.events, [e])))
  }

  return {
    subscribe(l: () => void) {
      listeners.add(l)
      clearTimeout(idle)
      if (listeners.size === 1) {
        off = director.subscribe(p => {
          if (matches(f, p.event, chatter)) live(p.event)
        })
        void load(false)
      }
      return () => {
        listeners.delete(l)
        if (listeners.size === 0) {
          off?.()
          ctl?.abort()
          rctl?.abort()
          expanded = false
          set({ ...kept(state.events), loading: false, floor: 0 })
          idle = setTimeout(drop, STORE_TTL_MS)
        }
      }
    },
    snapshot: () => state,
    older: () => void load(true),
    reach: (seq: number) => void load(false, seq),
    refresh: () => void refresh(),
  }
}

type Store = ReturnType<typeof createStore>
// For a timeline that shows given events and loads none.
const IDLE: Store = {
  subscribe: () => () => {},
  snapshot: () => EMPTY,
  older: () => {},
  reach: () => {},
  refresh: () => {},
}
const stores = new Map<string, Store>()

export function storeFor(f: Filter, chatter: boolean): Store {
  const key = JSON.stringify([f, chatter])
  const have = stores.get(key)
  if (have) return have
  const made: Store = createStore(f, chatter, () => {
    if (stores.get(key) === made) stores.delete(key)
  })
  stores.set(key, made)
  return made
}

// The entity's timeline, newest first; `older` loads a page, `reach` every event down to a seq, `refreshMs` reloads the newest.
export function useJournal(
  f: Filter,
  chatter = false,
  off = false,
  refreshMs = 0,
): Feed & { older: () => void; reach: (seq: number) => void } {
  const s = off ? IDLE : storeFor(f, chatter)
  const feed = useSyncExternalStore(s.subscribe, s.snapshot)
  useEffect(() => {
    if (off || !refreshMs) return
    const t = setInterval(() => {
      if (!document.hidden) s.refresh()
    }, refreshMs)
    return () => clearInterval(t)
  }, [s, off, refreshMs])
  return { ...feed, older: s.older, reach: s.reach }
}
