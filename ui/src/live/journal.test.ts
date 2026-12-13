// @vitest-environment node
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { shownRows } from '../lib/rows'
import { getJournal } from '../lib/api'
import { director } from './director'
import { KEEP, STORE_TTL_MS, storeFor } from './journal'

import type { Event } from '../api/journal'

vi.mock('../lib/api', () => ({ getJournal: vi.fn(async () => []) }))

const ev = (seq: number): Event => ({ seq, at: 1, kind: 'x', actor: 'patrol' })

beforeEach(() => {
  vi.useFakeTimers()
})
afterEach(() => {
  director.reset()
  vi.useRealTimers()
})

const WindowEvents = shownRows()

describe('storeFor', () => {
  it('drops a store with no listener after the delay, not before, and keeps one that is re-subscribed', () => {
    const f = { task: 'K-1' }
    const s = storeFor(f, false)
    const off = s.subscribe(() => {})
    off()
    vi.advanceTimersByTime(STORE_TTL_MS - 1)
    expect(storeFor(f, false)).toBe(s)

    s.subscribe(() => {})()
    vi.advanceTimersByTime(STORE_TTL_MS - 1)
    expect(storeFor(f, false)).toBe(s)
    vi.advanceTimersByTime(1)
    expect(storeFor(f, false)).not.toBe(s)

    const t = storeFor(f, false)
    const offT = t.subscribe(() => {})
    offT()
    t.subscribe(() => {})
    vi.advanceTimersByTime(STORE_TTL_MS * 2)
    expect(storeFor(f, false)).toBe(t)
  })

  const live = (task: string, from: number, to: number) => {
    for (let seq = from; seq <= to; seq++) {
      director.push({ seq, at: 1, kind: 'x', actor: 'patrol', task })
      vi.advanceTimersByTime(0)
    }
    vi.runAllTimers()
  }

  it('keeps the newest WindowEvents live events until older, then keeps them all', async () => {
    const s = storeFor({ task: 'K-2' }, false)
    s.subscribe(() => {})
    live('K-2', 1, WindowEvents * 2)
    let { events, more } = s.snapshot()
    expect(events).toHaveLength(WindowEvents)
    expect(events[0].seq).toBe(WindowEvents * 2)
    expect(events.at(-1)?.seq).toBe(WindowEvents + 1)
    expect(more).toBe(true)

    s.older()
    await vi.advanceTimersByTimeAsync(0)
    live('K-2', WindowEvents * 2 + 1, KEEP + 100)
    ;({ events, more } = s.snapshot())
    expect(events).toHaveLength(KEEP)
    expect(events.at(-1)?.seq).toBe(101)
    expect(more).toBe(true)
  })

  it('reach loads every event from the seq down to the oldest held', async () => {
    const f = { task: 'K-3' }
    const s = storeFor(f, false)
    s.subscribe(() => {})
    vi.mocked(getJournal).mockClear()
    live('K-3', 200, 200 + WindowEvents - 1)
    vi.mocked(getJournal).mockResolvedValueOnce(Array.from({ length: 30 }, (_, i) => ({ ...ev(150 + i), task: 'K-3' })))
    s.reach(150)
    await vi.advanceTimersByTimeAsync(0)
    const q = vi.mocked(getJournal).mock.calls[0][0]
    expect([q.get('after'), q.get('before'), q.get('limit')]).toEqual(['149', '200', String(KEEP)])
    const { events, floor } = s.snapshot()
    expect(events).toHaveLength(WindowEvents + 30)
    expect(events.at(-1)?.seq).toBe(150)
    expect(floor).toBe(150)
  })
})
