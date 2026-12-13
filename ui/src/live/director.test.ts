// @vitest-environment node
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { BUDGET_MS, createDirector, DWELL_MS, dwellFor, FLOOR_MS, laneOf, type Played } from './director'

import type { Event } from '../api/journal'

let n = 0
const ev = (over: Partial<Event> = {}): Event => ({ seq: ++n, at: 1, kind: 'x', actor: 'patrol', ...over })

let d: ReturnType<typeof createDirector>
let log: Played[]

beforeEach(() => {
  vi.useFakeTimers()
  d = createDirector()
  log = []
  d.subscribe(p => log.push(p))
})
afterEach(() => {
  d.reset()
  vi.useRealTimers()
})

describe('laneOf', () => {
  it('takes the most specific entity', () => {
    expect(laneOf({ item: 4, task: 'K-1', session: 's' })).toBe('item:4')
    expect(laneOf({ session: 'K-1:app', task: 'K-1' })).toBe('session:K-1:app')
    expect(laneOf({ task: 'K-1' })).toBe('task:K-1')
    expect(laneOf({})).toBe('patrol')
  })
})

describe('dwellFor', () => {
  it('is full when calm, shrinks with the backlog, never below the floor', () => {
    expect(dwellFor(0)).toBe(DWELL_MS)
    expect(dwellFor(3)).toBe(DWELL_MS)
    expect(dwellFor(4)).toBeLessThan(DWELL_MS)
    expect(dwellFor(4)).toBeGreaterThan(dwellFor(12))
    expect(dwellFor(10_000)).toBe(FLOOR_MS)
    expect(BUDGET_MS / DWELL_MS).toBeGreaterThan(3)
  })
})

describe('Director', () => {
  it('plays a lone event at once and holds it for the dwell', () => {
    const e = ev({ task: 'K-1' })
    d.watch('task:K-1', vi.fn())
    d.push(e)
    expect(d.active().find(p => p.lane === 'task:K-1')?.event).toBe(e)
    vi.advanceTimersByTime(DWELL_MS - 1)
    expect(d.active().some(p => p.lane === 'task:K-1')).toBe(true)
    vi.advanceTimersByTime(1)
    expect(d.active().some(p => p.lane === 'task:K-1')).toBe(false)
    expect(d.last('task:K-1')?.event).toBe(e)
  })

  it('plays a burst in order, one after another', () => {
    const a = ev({ task: 'K-1', kind: 'land' })
    const b = ev({ task: 'K-1', kind: 'rebase' })
    const c = ev({ task: 'K-1', kind: 'merge' })
    d.push(a)
    d.push(b)
    d.push(c)
    expect(log.map(p => p.event.kind)).toEqual(['land'])
    vi.advanceTimersByTime(log[0].dwell)
    expect(log.map(p => p.event.kind)).toEqual(['land', 'rebase'])
    vi.advanceTimersByTime(log[1].dwell)
    expect(log.map(p => p.event.kind)).toEqual(['land', 'rebase', 'merge'])
    for (const p of log) {
      expect(p.dwell).toBeGreaterThanOrEqual(250)
      expect(p.dwell).toBeLessThanOrEqual(500)
    }
    expect(log[1].start - log[0].start).toBe(log[0].dwell)
  })

  it('shortens the dwell as a lane backs up, and drops nothing', () => {
    const all = Array.from({ length: 40 }, () => ev({ item: 9 }))
    all.forEach(e => d.push(e))
    vi.advanceTimersByTime(60_000)
    expect(log.map(p => p.event.seq)).toEqual(all.map(e => e.seq))
    expect(log[0].dwell).toBe(DWELL_MS)
    expect(log[1].dwell).toBe(FLOOR_MS)
    expect(Math.min(...log.map(p => p.dwell))).toBeGreaterThanOrEqual(FLOOR_MS)
    expect(log.at(-1)?.dwell).toBe(DWELL_MS)
    const total = log.reduce((s, p) => s + p.dwell, 0)
    expect(total).toBeLessThan(40 * DWELL_MS)
  })

  it('keeps lanes apart: a backed-up lane does not hold another', () => {
    for (let i = 0; i < 5; i++) d.push(ev({ item: 1 }))
    d.push(ev({ item: 2 }))
    expect(d.active().some(p => p.lane === 'item:1')).toBe(true)
    expect(d.active().some(p => p.lane === 'item:2')).toBe(true)
  })

  it('ignores an event it has seen', () => {
    const e = ev({ task: 'K-1' })
    d.push(e)
    d.push(e)
    vi.advanceTimersByTime(5000)
    expect(log).toHaveLength(1)
  })

  it('tells a lane watcher when an event starts and ends', () => {
    const seen = vi.fn()
    d.watch('task:K-1', seen)
    d.push(ev({ task: 'K-1' }))
    expect(seen).toHaveBeenCalledTimes(1)
    vi.advanceTimersByTime(DWELL_MS)
    expect(seen).toHaveBeenCalledTimes(2)
  })

  it('drops a lane that is idle and unwatched, keeps a watched one and one with a queue', () => {
    d.push(ev({ task: 'K-1' }))
    vi.advanceTimersByTime(DWELL_MS)
    expect(d.last('task:K-1')).toBeNull()

    const off = d.watch('task:K-2', vi.fn())
    d.push(ev({ task: 'K-2' }))
    vi.advanceTimersByTime(DWELL_MS)
    expect(d.last('task:K-2')).not.toBeNull()
    off()
    expect(d.last('task:K-2')).toBeNull()

    const off3 = d.watch('task:K-3', vi.fn())
    d.push(ev({ task: 'K-3' }))
    d.push(ev({ task: 'K-3' }))
    off3()
    expect(d.last('task:K-3')).not.toBeNull()
    expect(d.backlog('task:K-3')).toBe(1)
  })

  it('finds a matching event for a late mount within its dwell, not after', () => {
    d.push(ev({ kind: 'call.denied', session: 's' }))
    vi.advanceTimersByTime(DWELL_MS - 10)
    expect(d.recent(e => e.kind === 'call.denied')?.event.kind).toBe('call.denied')
    expect(d.recent(e => e.kind === 'say')).toBeUndefined()
    vi.advanceTimersByTime(20)
    expect(d.recent(e => e.kind === 'call.denied')).toBeUndefined()
  })
})
