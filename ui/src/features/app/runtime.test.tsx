import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { Profiler } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../../sdk/testing'
import { DayBlock, RUNTIME_POLL_MS, RuntimeReply, RuntimeSection, RuntimeWidget, upText } from './runtime'

import type { Mock } from 'vitest'
import type { Entry, Opened, Reading } from '../../sdk'

vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const b = () =>
    testBoard({
      jobs: [{ name: 'items', label: 'Items', owner: 'patrol', does: [], state: 'ok', every: '5m' }],
      features: [{ name: 'items', live: true, ready: true, jobs: ['items'] }],
    })
  return { ...real, useBoard: b, useLoadedBoard: b }
})

// The tab's draft read: constant, or the real one `ms` late as a slow IndexedDB would be.
const tabRead = vi.hoisted(() => ({ constant: false, ms: 0 }))
vi.mock('../../lib/drafts', async orig => {
  const real = await orig<typeof import('../../lib/drafts')>()
  const late = () => new Promise(r => setTimeout(r, tabRead.ms)).then(real.draftStats)
  return {
    ...real,
    draftStats: () => {
      if (tabRead.constant) return Promise.resolve({ count: 0, bytes: 0 })
      return tabRead.ms ? late() : real.draftStats()
    },
  }
})

const funcs = Array.from({ length: 8 }, (_, i) => ({ name: 'pkg.fn' + i, count: 100 - i }))

const reading: Reading = {
  at: '2026-01-01T00:00:00Z',
  uptime_s: 3 * 3600 + 5,
  goroutines: 412,
  funcs,
  features: [],
  pools: {
    writer: { max: 1, open: 1, in_use: 1, idle: 0, waits: 3, wait_ms: 12 },
    read: { max: 8, open: 4, in_use: 2, idle: 4, waits: 0, wait_ms: 0 },
  },
  queries: {
    writer: Array.from({ length: 9 }, (_, i) => ({
      label: 'db.caller' + i,
      count: 10 + i,
      total_us: i === 0 ? 2_500_000 : 800 - i,
      longest_us: 900,
    })),
    read: [],
  },
  heap_live: 38 * 1024 * 1024,
  alloc_rate: 2.1 * 1024 * 1024,
  gc_cpu: 0.014,
  busy: ['items', 'online-state'],
  writer: [
    { label: 'items.claim', age_ms: 2300, at: '2026-01-01T00:00:00Z', open: true },
    { label: 'mr.Sync', age_ms: 410, at: '2026-01-01T00:00:00Z', open: false },
  ],
  streams: [
    {
      routes: ['*'],
      open: 2,
      opens: 3,
      bytes: 3 * 1024 * 1024,
      first_bytes: 1024 * 1024,
      patched_opens: 2,
      patched_bytes: 4 * 1024,
      open_s: 7200,
      per_min: 25 * 1024,
      patch_bytes: 20 * 1024,
      keys: [
        { key: 'tasks', bytes: 12 * 1024 },
        { key: 'areas', bytes: 3 * 1024 },
      ],
      wire: [
        { key: 'tasks/A-1', bytes: 9 * 1024, sends: 40 },
        { key: 'areas', bytes: 3 * 1024, sends: 2 },
      ],
    },
    {
      routes: ['engine', 'mrs'],
      open: 0,
      opens: 1,
      bytes: 1536,
      first_bytes: 1024,
      patched_opens: 0,
      patched_bytes: 0,
      open_s: 60,
      per_min: 512,
      patch_bytes: 0,
      keys: [],
      wire: [],
    },
    {
      routes: ['engine', 'mrs'],
      phone: true,
      open: 1,
      opens: 1,
      bytes: 1024,
      first_bytes: 512,
      patched_opens: 0,
      patched_bytes: 0,
      open_s: 60,
      per_min: 256,
      patch_bytes: 0,
      keys: [],
      wire: [],
    },
  ],
  stream_per_min: 6 * 1024 * 1024,
  builds: {
    count: 3,
    last: { took_us: 38_000, at: '2026-01-01T00:00:00Z' },
    worst: {
      took_us: 1_039_000,
      at: '2026-01-01T00:00:00Z',
      sections: Array.from({ length: 11 }, (_, i) => ({ name: 'sec' + i, took_us: 878_000 - i * 1000 })),
    },
  },
}

const NEW = '20261121T001500Z-slow-board'
const OLD = '20261120T234900Z-slow-board'

const newEntry: Entry = { name: NEW, at: '2026-11-21T00:15:00Z', reason: 'slow-board' }
const oldEntry: Entry = { name: OLD, at: '2026-11-20T23:49:00Z', reason: 'slow-board' }
const captureList: Entry[] = [newEntry, oldEntry]

const newest: Opened = {
  ...newEntry,
  against: oldEntry,
  pools: [
    { pool: 'writer', field: 'InUse', cur: 1, prev: 0, delta: 1 },
    { pool: 'writer', field: 'WaitDuration', cur: 9_000_000_000, prev: 2_000_000_000, delta: 7_000_000_000 },
  ],
  groups: [
    { count: 2, wait: 'select', stack: ['database/sql.(*DB).conn', '\tdb.go:10'], db_wait: true },
    { count: 3, wait: 'chan receive', stack: ['pkg.run', '\trun.go:5'], db_wait: false },
  ],
}

const oldest: Opened = {
  ...oldEntry,
  pools: [{ pool: 'writer', field: 'InUse', cur: 4, prev: 0, delta: 0 }],
  groups: [{ count: 7, wait: 'IO wait', stack: ['net.read'], db_wait: false }],
}

const RUNTIME = '/patrol/api/runtime'
const PROFILES = '/patrol/api/profiles'

let list: Entry[]

const json = (v: unknown) => Promise.resolve(new Response(JSON.stringify(v)))
const route = (path: string) => {
  if (path === PROFILES) return json(list)
  if (path === PROFILES + '/' + NEW)
    return json({ ...newest, groups: [...newest.groups, { count: 1, wait: 'sleep', stack: null, db_wait: false }] })
  if (path === PROFILES + '/' + OLD) return json(oldest)
  return json(reading)
}
const calls = (path: string) => fetches.mock.calls.filter(([p]) => p === path).length

const holds = (n: number) =>
  Array.from({ length: n }, (_, i) => ({
    label: 'hold' + i,
    age_ms: 100 + i,
    at: '2026-01-01T00:00:00Z',
    open: i === 0,
  }))

const serve = (r: Reading) => fetches.mockImplementation(path => (path === RUNTIME ? json(r) : route(path)))

let fetches: Mock<(path: string) => Promise<Response>>

beforeEach(() => {
  vi.useFakeTimers()
  localStorage.clear()
  sessionStorage.clear()
  tabRead.constant = false
  tabRead.ms = 0
  list = captureList
  fetches = vi.fn(route)
  vi.stubGlobal('fetch', fetches)
})

afterEach(() => {
  cleanup()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

const settle = () => act(() => vi.advanceTimersByTimeAsync(0))

describe('upText', () => {
  it('says the biggest unit', () => {
    expect([5, 90, 3 * 3600 + 5, 2 * 86400].map(upText)).toEqual(['5s', '1m', '3h', '2d'])
  })
})

describe('RuntimeSection', () => {
  it('reads once while closed, for the uptime in its header, and never polls', async () => {
    render(<RuntimeSection />)
    await settle()
    expect(fetches).toHaveBeenCalledTimes(1)
    expect(fetches.mock.calls[0]?.[0]).toBe('/patrol/api/runtime')
    await act(() => vi.advanceTimersByTimeAsync(RUNTIME_POLL_MS * 3))
    expect(fetches).toHaveBeenCalledTimes(1)
    expect(screen.getByRole('button', { name: /Runtime/ }).getAttribute('aria-expanded')).toBe('false')
    expect(screen.getByText('up 3h')).toBeTruthy()
    expect(screen.queryByText('412')).toBeNull()
  })

  it('reads on open and every 5 s, and stops on close and on unmount', async () => {
    const view = render(<RuntimeSection />)
    await settle()
    fireEvent.click(screen.getByRole('button', { name: /Runtime/ }))
    await settle()
    expect(calls(RUNTIME)).toBe(2)

    await act(() => vi.advanceTimersByTimeAsync(RUNTIME_POLL_MS))
    expect(calls(RUNTIME)).toBe(3)

    fireEvent.click(screen.getByRole('button', { name: /Runtime/ }))
    await act(() => vi.advanceTimersByTimeAsync(RUNTIME_POLL_MS * 3))
    expect(calls(RUNTIME)).toBe(3)
    expect(screen.getByText('up 3h')).toBeTruthy()

    fireEvent.click(screen.getByRole('button', { name: /Runtime/ }))
    await settle()
    expect(calls(RUNTIME)).toBe(4)
    view.unmount()
    await act(() => vi.advanceTimersByTimeAsync(RUNTIME_POLL_MS * 3))
    expect(calls(RUNTIME)).toBe(4)
  })

  it('counts the header uptime on from the read', async () => {
    render(<RuntimeSection />)
    await settle()
    expect(screen.getByText('up 3h')).toBeTruthy()
    await act(() => vi.advanceTimersByTimeAsync(3600 * 1000))
    fireEvent.click(screen.getByRole('button', { name: /Runtime/ }))
    expect(screen.getByText('up 4h')).toBeTruthy()
  })

  it('does not read while the tab is hidden', async () => {
    const visible = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
    render(<RuntimeSection />)
    fireEvent.click(screen.getByRole('button', { name: /Runtime/ }))
    await act(() => vi.advanceTimersByTimeAsync(RUNTIME_POLL_MS * 2))
    expect(calls(RUNTIME)).toBe(0)

    visible.mockReturnValue('visible')
    await act(() => vi.advanceTimersByTimeAsync(RUNTIME_POLL_MS))
    expect(calls(RUNTIME)).toBe(1)
  })

  it('draws the tiles and pools alone, with no lists, day or captures', async () => {
    render(<RuntimeSection />)
    fireEvent.click(screen.getByRole('button', { name: /Runtime/ }))
    await settle()
    expect(screen.getByText('up 3h')).toBeTruthy()
    expect(screen.getByText('412')).toBeTruthy()
    expect(screen.getByText('38 MB')).toBeTruthy()
    expect(screen.getByText('2.1 MB/s')).toBeTruthy()
    expect(screen.getByText('1.4%')).toBeTruthy()
    expect(screen.getByText('1 in use · 0 idle · max 1')).toBeTruthy()
    expect(screen.getByText('2 in use · 4 idle · max 8')).toBeTruthy()
    expect(screen.getByText('3 waits · 12ms')).toBeTruthy()
    expect(screen.getByText('changes/min')).toBeTruthy()
    expect(screen.queryByText(/Writer holds|Busy now|Queries by caller|Captures ·|Last 24 hours/)).toBeNull()
    expect(screen.queryByText('pkg.fn0')).toBeNull()
    expect(screen.queryByRole('button', { name: /Show more/ })).toBeNull()
    expect(calls(PROFILES)).toBe(0)
    expect(calls(RUNTIME + '/history')).toBe(0)
  })

  it('draws the whole goroutine and busy lists in the full widget', async () => {
    render(<RuntimeWidget mode="full" />)
    await settle()
    expect(screen.getByText('items.claim')).toBeTruthy()
    expect(screen.getByText('2.3s')).toBeTruthy()
    expect(screen.getByText('Items')).toBeTruthy()
    expect(screen.getByText('online-state')).toBeTruthy()
    expect(screen.getByText('Busy now · 2')).toBeTruthy()

    expect(screen.getByText('pkg.fn4')).toBeTruthy()
    expect(screen.queryByText('pkg.fn5')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Show more 3' }))
    expect(screen.getByText('pkg.fn7')).toBeTruthy()
  })

  it('tables the goroutines by feature with their busy jobs, the biggest first', async () => {
    const features = [
      ...['a', 'b', 'c', 'd'].map((name, i) => ({ name, goroutines: 50 - i })),
      { name: 'items', goroutines: 40 },
      { name: '-', goroutines: 4 },
    ]
    serve({ ...reading, features, goroutines: 190 })
    render(<RuntimeWidget mode="full" />)
    await settle()
    expect(screen.getByText('Goroutines by feature · 190')).toBeTruthy()
    expect(screen.getByRole('link', { name: 'items' }).getAttribute('href')).toContain('items')
    expect(screen.getByText('busy · Items')).toBeTruthy()
    expect(screen.queryByText('-')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Show more 1' }))
    expect(screen.getByText('-')).toBeTruthy()
    expect(screen.getByText('busy · online-state')).toBeTruthy()
  })

  it('draws no feature table without features', async () => {
    render(<RuntimeWidget mode="full" />)
    await settle()
    expect(screen.queryByText(/Goroutines by feature/)).toBeNull()
  })

  it('lists the stream bytes of the full board and of a narrowed route set', async () => {
    render(<RuntimeWidget mode="full" />)
    await settle()
    const row = (name: string) => Array.from(screen.getByText(name).parentElement?.children ?? [], c => c.textContent)
    expect(row('full board').slice(1)).toEqual([
      '25 KB/min after the first board · 3 MB sent · 2 open',
      '2h open time · 3 opened · first boards 1 MB sent',
      '2 opened with a patch · 4 KB sent',
      'patches raw, before gzip: tasks 12 KB · areas 3 KB · all keys 20 KB',
      'tasks/A-1 9 KB · sends 40',
      'areas 3 KB · sends 2',
    ])
    expect(row('engine, mrs')).toHaveLength(3)
    expect(row('phone · engine, mrs')[1]).toBe('0.3 KB/min after the first board · 1 KB sent · 1 open')
  })

  it('folds the streams past 5, the full board first and the rest by bytes', async () => {
    const rows = ['a', 'b', 'c', 'd', 'e', '*'].map((name, i) => ({
      routes: [name],
      open: 0,
      opens: 1,
      bytes: name === '*' ? 1 : i + 10,
      first_bytes: 0,
      patched_opens: 0,
      patched_bytes: 0,
      open_s: 60,
      per_min: 1,
      patch_bytes: 0,
      keys: [],
      wire: [],
    }))
    serve({ ...reading, streams: rows })
    render(<RuntimeWidget mode="full" />)
    await settle()
    expect(screen.getAllByText(/^(full board|[a-e])$/).map(e => e.textContent)).toEqual([
      'full board',
      'e',
      'd',
      'c',
      'b',
    ])
    fireEvent.click(screen.getByRole('button', { name: 'Show more 1' }))
    expect(screen.getByText('a')).toBeTruthy()
  })

  it('lists the writer holds, the open one first and marked', async () => {
    render(<RuntimeWidget mode="full" />)
    await settle()
    expect(screen.getByText('Writer holds · 2')).toBeTruthy()
    const rows = screen.getAllByText(/^(items\.claim|mr\.Sync)$/)
    expect(rows.map(r => r.textContent)).toEqual(['items.claim', 'mr.Sync'])
    expect(screen.getAllByText('open')).toHaveLength(1)
    expect(rows[0]?.parentElement?.textContent).toContain('open')
    expect(rows[1]?.parentElement?.textContent).not.toContain('open')
    expect(screen.getByText('410ms')).toBeTruthy()
  })

  it('shows long caller labels whole', async () => {
    const LONG_QUERY = 'tracker.(*Store).advanceItemWithJournal.func1'
    const LONG_FUNC = 'patrol/internal/jobrun.(*Scheduler).dispatchDueJobs.func2'
    const LONG_HOLD = 'tracker.(*Store).advanceItemWithJournal'
    serve({
      ...reading,
      funcs: [{ name: LONG_FUNC, count: 5 }],
      writer: [{ label: LONG_HOLD, age_ms: 2300, at: '2026-01-01T00:00:00Z', open: true }],
      queries: { writer: [{ label: LONG_QUERY, count: 4, total_us: 9000, longest_us: 5000 }], read: [] },
    })
    render(<RuntimeWidget mode="full" />)
    await settle()
    for (const label of [LONG_QUERY, LONG_FUNC, LONG_HOLD]) {
      const el = screen.getByText(label)
      expect(el.textContent).toBe(label)
      expect(el.className).not.toMatch(/truncate/)
      expect(el.hasAttribute('title')).toBe(false)
    }
  })

  it('folds the writer holds past 5 behind Show more', async () => {
    serve({ ...reading, writer: holds(7) })
    render(<RuntimeWidget mode="full" />)
    await settle()
    expect(screen.getByText('Writer holds · 7')).toBeTruthy()
    expect(screen.getByText('hold4')).toBeTruthy()
    expect(screen.queryByText('hold5')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Show more 2' }))
    expect(screen.getByText('hold6')).toBeTruthy()
  })

  it('says none over 100ms with no holds', async () => {
    serve({ ...reading, writer: [] })
    render(<RuntimeWidget mode="full" />)
    await settle()
    expect(screen.getByText('Writer holds · 0')).toBeTruthy()
    expect(screen.getByText('none over 100ms')).toBeTruthy()
  })

  it('lists the callers of each pool in the given order, folds after 5 and says none for an idle pool', async () => {
    render(<RuntimeWidget mode="full" />)
    await settle()
    expect(screen.getByText('Queries by caller · writer')).toBeTruthy()
    expect(screen.getByText('Queries by caller · read')).toBeTruthy()
    expect(screen.getByText('2.5s')).toBeTruthy()
    expect(screen.getByText('10×')).toBeTruthy()
    expect(screen.getByText('2.5s').getAttribute('title')).toBe('longest 900µs')

    const labels = screen.getAllByText(/^db\.caller/).map(e => e.textContent)
    expect(labels).toEqual(['db.caller0', 'db.caller1', 'db.caller2', 'db.caller3', 'db.caller4'])
    expect(screen.queryByText('db.caller5')).toBeNull()
    expect(screen.getAllByText('none')).toHaveLength(1)

    fireEvent.click(screen.getByRole('button', { name: 'Show more 4' }))
    expect(screen.getByText('db.caller8')).toBeTruthy()
    expect(screen.getByText('792µs')).toBeTruthy()
  })

  it('caps the goroutine list again after a remount', async () => {
    const first = render(<RuntimeWidget mode="full" />)
    await settle()
    fireEvent.click(screen.getByRole('button', { name: 'Show more 3' }))
    expect(screen.getByText('pkg.fn7')).toBeTruthy()
    first.unmount()

    render(<RuntimeWidget mode="full" />)
    await settle()
    expect(screen.queryByText('pkg.fn7')).toBeNull()
    expect(screen.getByRole('button', { name: 'Show more 3' })).toBeTruthy()
  })

  it('shows the error of a refused read', async () => {
    fetches.mockImplementation(path =>
      path === RUNTIME ? Promise.resolve(new Response('no', { status: 503, statusText: 'Unavailable' })) : route(path),
    )
    render(<RuntimeSection />)
    fireEvent.click(screen.getByRole('button', { name: /Runtime/ }))
    await settle()
    expect(screen.getByText(/503/)).toBeTruthy()
  })
})

describe('captures in the full RuntimeWidget', () => {
  const openSection = async () => {
    render(<RuntimeWidget mode="full" />)
    await settle()
  }

  it('opens the newest capture with its groups and its pool diff', async () => {
    await openSection()
    expect(screen.getByText('Captures · 2')).toBeTruthy()
    expect(calls(PROFILES)).toBe(1)
    expect(calls(PROFILES + '/' + NEW)).toBe(1)
    expect(calls(PROFILES + '/' + OLD)).toBe(0)
    expect(screen.getByRole('button', { name: /slow-board2026-11-21 00:15/ }).getAttribute('aria-pressed')).toBe('true')
    expect(screen.getByText('Pools · against slow-board · 2026-11-20 23:49')).toBeTruthy()
    expect(screen.queryByText(OLD)).toBeNull()
    expect(screen.getByText('WaitDuration')).toBeTruthy()
    expect(screen.getByText('9s')).toBeTruthy()
    expect(screen.getByText('2s')).toBeTruthy()
    expect(screen.getByText('+7s')).toBeTruthy()
    expect(screen.getByText('+1')).toBeTruthy()

    const names = screen.getAllByRole('button', { expanded: false }).map(b => b.textContent)
    expect(names[0]).toMatch(/^selectdb wait2$/)
    expect(names[1]).toMatch(/^chan receive3$/)
  })

  it('comes after every Queries by caller block', async () => {
    await openSection()
    const heads = screen.getAllByText(/^(Queries by caller|Captures) ·/).map(e => e.textContent)
    expect(heads).toEqual(['Queries by caller · read', 'Queries by caller · writer', 'Captures · 2'])
  })

  it('groups the pool rows by pool, a field row naming the field alone', async () => {
    await openSection()
    const field = screen.getByText('WaitDuration')
    const group = screen.getAllByText('writer').find(e => e.parentElement?.contains(field))
    expect(group?.nextElementSibling).toBeTruthy()
    expect(field.textContent).toBe('WaitDuration')
    expect(field.className).not.toMatch(/truncate/)
    expect(screen.queryByText(/writer · /)).toBeNull()
  })

  it('makes the group row that expands a stack at least 24px high', async () => {
    await openSection()
    expect(screen.getByRole('button', { name: /select/ }).className).toMatch(/\bmin-h-6\b/)
  })

  it('expands a group to its stack', async () => {
    await openSection()
    expect(screen.queryByText(/db\.go:10/)).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: /select/ }))
    expect(screen.getByText(/db\.go:10/)).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: /select/ }))
    expect(screen.queryByText(/db\.go:10/)).toBeNull()
  })

  it('opens another capture on a click, without a diff for the oldest', async () => {
    await openSection()
    fireEvent.click(screen.getByRole('button', { name: /slow-board2026-11-20 23:49/ }))
    await settle()
    expect(calls(PROFILES + '/' + OLD)).toBe(1)
    expect(screen.getByRole('button', { name: /slow-board2026-11-20 23:49/ }).getAttribute('aria-pressed')).toBe('true')
    expect(screen.getByText('Pools')).toBeTruthy()
    expect(screen.queryByText(/against/)).toBeNull()
    expect(screen.getByText('4')).toBeTruthy()
    expect(screen.getByText('IO wait')).toBeTruthy()
    expect(screen.queryByText('chan receive')).toBeNull()
  })

  it('shows no captures and requests none to open', async () => {
    list = []
    await openSection()
    expect(screen.getByText('no captures')).toBeTruthy()
    expect(calls(PROFILES)).toBe(1)
    expect(fetches.mock.calls.filter(([p]) => p.startsWith(PROFILES + '/')).length).toBe(0)
  })

  it('shows the error of a refused list in place', async () => {
    fetches.mockImplementation(path =>
      path === PROFILES ? Promise.resolve(new Response('no', { status: 503, statusText: 'Unavailable' })) : route(path),
    )
    await openSection()
    expect(screen.getByText('503 Unavailable')).toBeTruthy()
    expect(screen.queryByText(/Captures ·/)).toBeNull()
  })

  it('shows one error line when the runtime and the captures reads both fail', async () => {
    const refuse = () => Promise.resolve(new Response('no', { status: 503, statusText: 'Unavailable' }))
    fetches.mockImplementation(path => (path === RUNTIME || path === PROFILES ? refuse() : route(path)))
    await openSection()
    expect(screen.getAllByText(/503/)).toHaveLength(1)
    expect(screen.queryByText('Loading…')).toBeNull()
  })
})

describe('RuntimeWidget', () => {
  it('reads while mounted and stops on unmount', async () => {
    const view = render(<RuntimeWidget />)
    await settle()
    expect(calls(RUNTIME)).toBe(1)
    await act(() => vi.advanceTimersByTimeAsync(RUNTIME_POLL_MS))
    expect(calls(RUNTIME)).toBe(2)
    view.unmount()
    await act(() => vi.advanceTimersByTimeAsync(RUNTIME_POLL_MS * 3))
    expect(calls(RUNTIME)).toBe(2)
  })

  it('draws the tiles and pools alone with a link to its page, reading no day or captures', async () => {
    render(<RuntimeWidget />)
    await settle()
    expect(screen.getByText('up 3h')).toBeTruthy()
    expect(screen.getByText('412')).toBeTruthy()
    expect(screen.getByText('1 in use · 0 idle · max 1')).toBeTruthy()
    expect(screen.queryByText(/Writer holds|Captures ·/)).toBeNull()
    expect(screen.getByRole('link', { name: 'See all →' }).getAttribute('href')).toBe('#/patrol/runtime')
    expect(fetches.mock.calls.map(([p]) => p)).toEqual([RUNTIME])
  })

  it('draws the Page part with the stream and the builds, a dash without a build', async () => {
    const view = render(<RuntimeWidget />)
    await settle()
    expect(screen.getByText('changes/min').previousElementSibling?.textContent).toBe('6 MB')
    expect(screen.getByText(/^last build/).previousElementSibling?.textContent).toBe('38ms')
    expect(screen.getByText(/^worst/).previousElementSibling?.textContent).toBe('1s')
    expect(screen.queryByText('sec0')).toBeNull()
    view.unmount()

    serve({ ...reading, builds: { count: 0 } })
    render(<RuntimeWidget />)
    await settle()
    expect(screen.getByText('last build').previousElementSibling?.textContent).toBe('—')
    expect(screen.getByText('worst build').previousElementSibling?.textContent).toBe('—')
  })

  it('lists the open streams and the folded sections of the worst build in full mode', async () => {
    render(<RuntimeWidget mode="full" />)
    await settle()
    expect(screen.getByText('full board')).toBeTruthy()
    expect(screen.getAllByText(/^sec\d+$/).map(e => e.textContent)).toEqual(['sec0', 'sec1', 'sec2', 'sec3', 'sec4'])
    expect(screen.queryByText('sec5')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Show more 6' }))
    expect(screen.getByText('sec10')).toBeTruthy()
  })

  it('adds the whole reading, the day and the captures in full mode', async () => {
    render(<RuntimeWidget mode="full" />)
    await settle()
    expect(screen.getByText('Writer holds · 2')).toBeTruthy()
    expect(screen.getByText('Captures · 2')).toBeTruthy()
    expect(calls(RUNTIME + '/history')).toBe(1)
    expect(screen.queryByRole('link')).toBeNull()
  })
})

describe('the tab numbers', () => {
  it('shows them with their scope and no draft content', async () => {
    const marker = 'MARKER' + 'é'.repeat(1021)
    localStorage.setItem('patrol:draft:secret-key', marker)
    sessionStorage.setItem('patrol:unsent', JSON.stringify([{ message: 'SECRET-press', detail: 'd' }]))

    const card = render(<RuntimeWidget />)
    await settle()
    expect(screen.getByText('commits/min').previousElementSibling?.textContent).toBe('0')
    expect(screen.getByText('· this tab')).toBeTruthy()
    expect(screen.queryByText('Storage')).toBeNull()
    expect(screen.queryByRole('table')).toBeNull()
    card.unmount()

    const { container, unmount } = render(<RuntimeWidget mode="full" />)
    await settle()
    expect(screen.getByText('Storage').nextElementSibling?.textContent).toBe(
      'this tab: 1 unsent press · this browser: 1 draft, 2 KB',
    )
    expect(container.innerHTML).not.toMatch(/MARKER|secret-key|SECRET/)
    const cells = () =>
      screen
        .getAllByRole('row')
        .slice(1)
        .map(row => Array.from(row.children, c => c.textContent))
    const names = ['Issues', 'Tasks', 'Reviews', 'Patrol', 'Shell']
    expect(cells()).toEqual(names.map(n => [n, '0', '—']))
    unmount()

    const sections = (['issues', 'tasks', 'reviews', 'patrol', 'shell'] as const).map((id, i) => ({
      id,
      commits: i,
      perCommit: i * 1.5,
    }))
    const commits = { perMin: 1, commits: 1, top: [], sections }
    render(<RuntimeReply reading={reading} err="" tab={{ commits, unsent: 0, drafts: { count: 0, bytes: 0 } }} />)
    expect(cells()).toEqual([
      ['Issues', '0', '—'],
      ['Tasks', '1', '1.5'],
      ['Reviews', '2', '3'],
      ['Patrol', '3', '4.5'],
      ['Shell', '4', '6'],
    ])
    expect(screen.getByRole('row', { name: /^Patrol/ }).getAttribute('title')).toContain('5 s poll')
  })

  it('adds no commit', async () => {
    // Without a build no age ticks, so every commit comes from a poll.
    serve({ ...reading, builds: { count: 0 } })
    tabRead.ms = 50
    const commitsOverTenPolls = async () => {
      let commits = 0
      const view = render(
        <Profiler id="runtime" onRender={() => commits++}>
          <RuntimeWidget />
        </Profiler>,
      )
      await act(() => vi.advanceTimersByTimeAsync(100))
      commits = 0
      for (let i = 0; i < 10; i++) {
        await act(() => vi.advanceTimersByTimeAsync(RUNTIME_POLL_MS - 100))
        await act(() => vi.advanceTimersByTimeAsync(100))
      }
      expect(screen.getByText('commits/min')).toBeTruthy()
      view.unmount()
      return commits
    }
    const real = await commitsOverTenPolls()
    tabRead.constant = true
    expect(real).toBe(await commitsOverTenPolls())
  })
})

describe('DayBlock', () => {
  const day = {
    points: [
      { at: 1000, goroutines: 100, heap_live: 1 << 20, alloc_rate: 1e6, pool_waits: 5, longest_hold_ms: 10 },
      { at: 1060, goroutines: 200, heap_live: 2 << 20, alloc_rate: 2e6, pool_waits: 9, longest_hold_ms: 400 },
      { at: 1120, goroutines: 150, heap_live: 2 << 20, alloc_rate: 1e6, pool_waits: 2, longest_hold_ms: 20 },
    ],
    starts: [900, 1060],
  }

  it('draws a sparkline per series with the largest value and a mark for each reload in the window', () => {
    const { container } = render(<DayBlock day={day} />)
    expect(container.querySelectorAll('[data-spark]')).toHaveLength(5)
    expect(container.textContent).toContain('max 200')
    expect(container.textContent).toContain('max 400ms')
    expect(container.querySelectorAll('[data-reload]')).toHaveLength(5)
  })

  it('draws nothing without points', () => {
    expect(render(<DayBlock day={{ points: [], starts: [] }} />).container.textContent).toBe('')
    expect(render(<DayBlock day={null} />).container.textContent).toBe('')
  })

  it('counts a pool wait total that fell after a reload as no waits', () => {
    const { container } = render(<DayBlock day={day} />)
    expect(container.textContent).toContain('pool waits')
    expect(container.textContent).toContain('max 4')
  })

  it('keeps a gap while patrol was off and places a reload mark by the minute grid', () => {
    const gap = {
      points: [
        { at: 1000, goroutines: 100, heap_live: 1, alloc_rate: 1, pool_waits: 1, longest_hold_ms: 1 },
        { at: 1060, goroutines: 120, heap_live: 1, alloc_rate: 1, pool_waits: 2, longest_hold_ms: 1 },
        { at: 1300, goroutines: 90, heap_live: 1, alloc_rate: 1, pool_waits: 0, longest_hold_ms: 1 },
      ],
      starts: [1240],
    }
    const { container } = render(<DayBlock day={gap} />)
    const first = container.querySelector('[data-spark]')
    expect(first?.querySelectorAll('polyline')).toHaveLength(1)
    expect(first?.querySelectorAll('circle')).toHaveLength(1)
    const mark = container.querySelector<HTMLElement>('[data-reload]')
    expect(mark?.style.left).toBe('80%')
  })
})
