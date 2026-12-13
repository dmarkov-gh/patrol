import { act, renderHook } from '@testing-library/react'
import { createElement, type ReactNode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../fixtures/test-board'
import {
  BoardFixture,
  covers,
  entryName,
  normalize,
  reloadPhase,
  updateLapses,
  useAvailable,
  useBoard,
  useBoardKey,
  useDeadline,
  useHealth,
} from './store'

import type { CommandRow } from '../api/web'
import type { ItemView } from './cards'
import type { SessionRow } from './types'

const card = (id: number, state: ItemView['state']): ItemView => ({
  id,
  created: 1,
  updated: 1,
  kind: 'issue',
  category: 'bug',
  origin: 'user',
  title: 'T' + id,
  state,
  waiting: {},
  shape: { plan: true, review: 'none', rounds: 1, design: 'none', land: 'auto' },
  files: [],
  attempt: 1,
})

const step = (name: string, state: SessionRow['state'] = 'running'): SessionRow => ({
  name,
  kind: 'step',
  state,
})

function grooming(cards: ItemView[], sessions: SessionRow[]) {
  const steward = { role: 'steward', name: 'Nickname', intake: true, slots: 0, used: 0, busy: 0, cards }
  return normalize(testBoard({ sessions, leaders: [steward] }))
    .steward.issues.filter(i => i.grooming)
    .map(i => i.id)
}

describe('normalize', () => {
  it('marks a new issue with a running step session as grooming', () => {
    expect(grooming([card(101, 'new')], [step('item:101:lead:1')])).toEqual([101])
  })

  it('leaves it unmarked once the step ends', () => {
    expect(grooming([card(101, 'new')], [step('item:101:lead:1', 'ended')])).toEqual([])
    expect(grooming([card(101, 'new')], [])).toEqual([])
  })

  it('marks only new issues of a running step', () => {
    const cards = [card(1, 'new'), card(2, 'groomed'), card(3, 'working'), card(4, 'new')]
    const sessions = [step('item:1:lead:1'), step('item:2:lead:1'), step('item:3:kitten:1')]
    expect(grooming(cards, sessions)).toEqual([1])
  })
})

describe('entryName', () => {
  const page = (head: string) => new DOMParser().parseFromString(`<head>${head}</head>`, 'text/html')

  it('names the module script, not a preloaded chunk', () => {
    const doc = page(
      '<script type="module" crossorigin src="/patrol/assets/index-Abc.js"></script>' +
        '<link rel="modulepreload" href="/patrol/assets/page-head-Xyz.js">',
    )
    expect(entryName(doc)).toBe('index-Abc.js')
  })

  it('is null without a module script', () => {
    const doc = page('<link rel="modulepreload" href="/patrol/assets/page-head-Xyz.js">')
    expect(entryName(doc)).toBeNull()
  })
})

describe('update phase', () => {
  const reload = (state: CommandRow['state'], detail?: string) => ({
    commands: [{ cmd: 'reload', state, at: '1s', detail }],
  })

  it('shows what a running reload waits for and keeps the update past the timer', () => {
    const b = reload('running', 'waiting for #326 checks')
    expect(reloadPhase(b)).toBe('waiting for #326 checks')
    expect(updateLapses(b)).toBe(false)
  })

  it('shows building for a reload without a detail, from the page or the sidebar', () => {
    expect(reloadPhase(reload('queued'))).toBe('building')
  })

  it('lets the timer clear the update once the reload ends', () => {
    expect(reloadPhase(reload('failed'))).toBeUndefined()
    expect(updateLapses(reload('failed'))).toBe(true)
    expect(updateLapses({ commands: [] })).toBe(true)
  })
})

describe('covers', () => {
  it('holds for a board built for every route and for the routes it lists', () => {
    expect(covers({ routes: ['*'] }, ['patrol', 'disk'])).toBe(true)
    expect(covers({ routes: ['issues', 'tasks'] }, ['tasks'])).toBe(true)
    expect(covers({ routes: ['issues', 'patrol'] }, ['patrol', 'disk'])).toBe(false)
    expect(covers({ routes: ['issues'] }, ['reviews'])).toBe(false)
  })
})

class FakeSource {
  static all: FakeSource[] = []
  static CLOSED = 2
  readyState = 0
  onmessage: ((ev: { data: string }) => void) | null = null
  onopen = null
  onerror: (() => void) | null = null
  closed = false
  private handlers = new Map<string, (ev: { data: string }) => void>()
  constructor(readonly url: string) {
    FakeSource.all.push(this)
  }
  addEventListener(name: string, fn: (ev: { data: string }) => void) {
    this.handlers.set(name, fn)
  }
  close() {
    this.closed = true
  }
  emit(name: string, data: unknown) {
    const ev = { data: JSON.stringify(data) }
    if (name === 'message') this.onmessage?.(ev)
    else this.handlers.get(name)?.(ev)
  }
}

describe('the stream follows the route', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
    vi.doUnmock('../live/director')
    history.replaceState(null, '', '/')
    sessionStorage.clear()
    FakeSource.all = []
  })

  // A fresh store module on the route in the hash, with its hashchange handler to call by hand.
  async function openStore(hash: string) {
    const listeners = vi.spyOn(globalThis, 'addEventListener')
    vi.resetModules()
    vi.stubGlobal('EventSource', FakeSource)
    history.replaceState(null, '', hash)
    await import('./store')
    const call = listeners.mock.calls.find(([name]) => name === 'hashchange')
    return (to: string) => {
      history.replaceState(null, '', to)
      if (typeof call?.[1] === 'function') call[1](new HashChangeEvent('hashchange'))
    }
  }

  it('opens a stream for the new route after the last event, and closes the old one with its first frame', async () => {
    const push = vi.fn()
    vi.doMock('../live/director', () => ({ director: { push, watch: vi.fn(), last: vi.fn() } }))
    const navigate = await openStore('/#/issues')
    const [issues] = FakeSource.all
    expect(issues.url).toBe('/patrol/api/stream?route=issues')

    issues.emit('event', { seq: 7, kind: 'item.started' })
    expect(push).toHaveBeenCalledTimes(1)

    navigate('/#/reviews/board')
    expect(FakeSource.all).toHaveLength(2)
    const reviews = FakeSource.all[1]
    expect(reviews.url).toBe('/patrol/api/stream?route=reviews&after=7')
    expect(issues.closed).toBe(false)

    issues.emit('event', { seq: 8, kind: 'item.ended' })
    expect(push).toHaveBeenCalledTimes(1)

    reviews.emit('message', testBoard({ routes: ['reviews'] }))
    expect(issues.closed).toBe(true)
    expect(reviews.closed).toBe(false)

    issues.emit('message', testBoard({ routes: ['issues'] }))
    reviews.emit('event', { seq: 8, kind: 'item.ended' })
    expect(push).toHaveBeenCalledTimes(2)
  })

  // A fresh store on the issues route whose posts succeed, with the testing library that shares its React.
  async function openUpdate() {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => ({ json: async () => ({ ok: true, flash: '' }) })),
    )
    vi.resetModules()
    vi.stubGlobal('EventSource', FakeSource)
    history.replaceState(null, '', '/#/issues')
    const store = await import('./store')
    const { act, renderHook } = await import('@testing-library/react')
    return { src: FakeSource.all[0], store, act, renderHook }
  }

  it("follows the reset row after startUpdate('reset') and reloads on a new token", async () => {
    const { src, store, act, renderHook: render } = await openUpdate()
    const frame = (token: string, commands: CommandRow[] = []) =>
      act(() => src.emit('message', testBoard({ routes: ['issues'], token, commands })))
    const phase = render(() => store.useUpdate())

    frame('old')
    store.startUpdate('reset')
    expect(store.updating()).toBe(true)

    const running: CommandRow = { cmd: 'reset', state: 'running', detail: 'snapshot patrol-fresh.db' }
    frame('old', [running])
    expect(store.reloadPhase({ commands: [running] })).toBe('snapshot patrol-fresh.db')
    expect(phase.result.current).toBe('building')

    frame('new')
    expect(phase.result.current).toBe('reloading')
  })

  it('ends the update when the reset fails', async () => {
    const { src, store, act } = await openUpdate()
    const frame = (state?: CommandRow['state']) =>
      act(() =>
        src.emit('message', testBoard({ routes: ['issues'], commands: state ? [{ cmd: 'reset', state }] : [] })),
      )

    frame()
    store.startUpdate('reset')
    frame('running')
    frame('failed')
    expect(store.updating()).toBe(false)
  })

  it('holds actions while the stream is lost, then reports the held presses on the next frame', async () => {
    const held = (path: string) => {
      const unsent = [{ message: 'patrol not answering: ' + path, detail: 'd' }]
      sessionStorage.setItem('patrol:unsent', JSON.stringify(unsent))
    }
    held('/patrol/x')
    const { src, store, act, renderHook: render } = await openUpdate()
    const frame = () => act(() => src.emit('message', testBoard({ routes: ['issues'] })))
    const can = render(() => store.useAvailable())
    const restart = render(() => store.useRestart())

    frame()
    expect(can.result.current).toEqual({ ok: true })
    expect(restart.result.current).toBeUndefined()
    await vi.waitFor(() => expect(sessionStorage.getItem('patrol:unsent')).toBeNull())
    expect(vi.mocked(fetch).mock.calls.map(c => c[0])).toEqual(['/patrol/api/page-error'])

    act(() => src.onerror?.())
    expect(can.result.current).toEqual({ ok: false, reason: 'patrol not answering' })
    expect(restart.result.current).toBe('restarting')

    held('/patrol/y')
    frame()
    expect(can.result.current).toEqual({ ok: true })
    expect(restart.result.current).toBeUndefined()
    await vi.waitFor(() => expect(sessionStorage.getItem('patrol:unsent')).toBeNull())
    expect(fetch).toHaveBeenCalledTimes(2)
  })

  it('shows the restart of a reload row from the sidebar', async () => {
    const { src, store, act, renderHook: render } = await openUpdate()
    const restart = render(() => store.useRestart())
    const commands: CommandRow[] = [{ cmd: 'reload', state: 'running' }]
    act(() => src.emit('message', testBoard({ routes: ['issues'], commands })))
    expect(restart.result.current).toBe('building')
  })

  it('keeps the board of an identical frame and takes a new one for a changed frame', async () => {
    const { src, store, act, renderHook: render } = await openUpdate()
    const live = render(() => store.useLive())
    const board = render(() => store.useBoard())
    act(() => src.emit('message', testBoard({ routes: ['issues'] })))
    const first = live.result.current
    act(() => src.emit('message', testBoard({ routes: ['issues'] })))
    expect(live.result.current.board).toBe(first.board)
    expect(live.result.current.connected).toBe(true)
    expect(board.result.current).toBe(first.board)

    act(() => src.emit('message', testBoard({ routes: ['issues'], state: 'stopping' })))
    expect(live.result.current.board).not.toBe(first.board)
    expect(board.result.current?.state).toBe('stopping')
  })

  // A whole frame as the stream sends it: the steward's head names its cards, each under its own key.
  const head = (role: string, ids: number[]) => ({
    role,
    name: role,
    intake: true,
    slots: 0,
    used: 0,
    busy: 0,
    cards: ids,
  })
  const inspector = head('inspector', [])
  const wired = (ids: number[]) => ({
    ...testBoard({ routes: ['issues'] }),
    leaders: [head('steward', ids), inspector],
    ...Object.fromEntries(ids.map(id => [`leaders/steward/${id}`, card(id, 'working')])),
  })

  it('merges a card patch into the board', async () => {
    const { src, store, act, renderHook: render } = await openUpdate()
    const board = render(() => store.useBoard())
    const shown = () => board.result.current ?? testBoard()
    act(() => src.emit('message', wired([1, 2, 3])))
    const first = shown()
    const [one, two, three] = first.leaders[0].cards
    expect(first.leaders[0].cards.map(c => c.id)).toEqual([1, 2, 3])

    act(() => src.emit('patch', { set: { 'leaders/steward/2': { ...card(2, 'working'), title: 'T2 renamed' } } }))
    const renamed = shown()
    expect(renamed.leaders[0].cards.map(c => c.title)).toEqual(['T1', 'T2 renamed', 'T3'])
    expect(renamed.leaders[0].cards[0]).toBe(one)
    expect(renamed.leaders[0].cards[2]).toBe(three)
    expect(renamed.leaders[0].cards[1]).not.toBe(two)
    expect(renamed.leaders[1]).toBe(first.leaders[1])
    expect(renamed.steward.issues[0]).toBe(first.steward.issues[0])
    expect(renamed.steward.issues[2]).toBe(first.steward.issues[2])
    expect(renamed.steward.issues[1]?.text).toBe('T2 renamed')

    act(() => src.emit('patch', { set: { leaders: [head('steward', [1, 2]), inspector] }, del: ['leaders/steward/3'] }))
    expect(shown().leaders[0].cards.map(c => c.id)).toEqual([1, 2])
    expect(shown().leaders[0].cards[0]).toBe(one)

    act(() => src.emit('patch', { set: { leaders: [head('steward', [2, 1]), inspector] } }))
    expect(shown().leaders[0].cards.map(c => c.id)).toEqual([2, 1])
    expect(shown().leaders[0].cards[1]).toBe(one)
    expect(shown().steward.issues[1]).toBe(first.steward.issues[0])
  })

  it('useBoardKey skips an unrelated patch', async () => {
    const { src, store, act, renderHook: render } = await openUpdate()
    const frame = wired([1, 2])
    act(() => src.emit('message', frame))
    let renders = 0
    const slice = render(() => {
      renders++
      return store.useBoardKey(b => b.leaders[0]?.cards[0])
    })
    const seen = renders
    expect(slice.result.current?.id).toBe(1)

    act(() => src.emit('message', frame))
    act(() => src.emit('patch', { set: { 'leaders/steward/2': { ...card(2, 'working'), title: 'T2 renamed' } } }))
    act(() => src.emit('patch', { set: { 'leaders/steward/2': card(2, 'done') } }))
    expect(renders).toBe(seen)

    act(() => src.emit('patch', { set: { 'leaders/steward/1': { ...card(1, 'working'), title: 'T1 renamed' } } }))
    expect(renders).toBe(seen + 1)
    expect(slice.result.current?.title).toBe('T1 renamed')
  })

  it('reports a frame that throws in apply and applies the next one', async () => {
    const { src, store, act, renderHook: render } = await openUpdate()
    const live = render(() => store.useLive())
    act(() => src.emit('message', {}))
    await vi.waitFor(() => expect(fetch).toHaveBeenCalledWith('/patrol/api/page-error', expect.anything()))
    expect(String(vi.mocked(fetch).mock.calls[0]?.[1]?.body)).toContain('stream+frame')
    expect(live.result.current.board).toBeNull()

    act(() => src.emit('message', testBoard({ routes: ['issues'] })))
    expect(live.result.current.board).not.toBeNull()
  })

  it('a throwing listener does not stop the frame', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => ({ json: async () => ({ ok: true, flash: '' }) })),
    )
    const navigate = await openStore('/#/issues')
    const store = await import('./store')
    const next = vi.fn()
    store.watchBoard(() => {
      throw new Error('listener boom')
    })
    store.watchBoard(next)
    navigate('/#/reviews/board')
    const [old, opened] = FakeSource.all
    expect(old.closed).toBe(false)

    opened.emit('message', testBoard({ routes: ['reviews'] }))
    expect(next).toHaveBeenCalledTimes(1)
    expect(old.closed).toBe(true)

    opened.emit('message', testBoard({ routes: ['reviews'] }))
    expect(next).toHaveBeenCalledTimes(2)
    await vi.waitFor(() => expect(fetch).toHaveBeenCalledWith('/patrol/api/page-error', expect.anything()))
    expect(fetch).toHaveBeenCalledTimes(1)
    expect(String(vi.mocked(fetch).mock.calls[0]?.[1]?.body)).toContain('listener+boom')
  })

  it('reopens a CLOSED source by itself after the last event, backing off', async () => {
    vi.useFakeTimers()
    try {
      await openStore('/#/issues')
      const [first] = FakeSource.all
      first.emit('event', { seq: 7, kind: 'item.started' })
      first.readyState = FakeSource.CLOSED
      first.onerror?.()
      vi.advanceTimersByTime(999)
      expect(FakeSource.all).toHaveLength(1)
      vi.advanceTimersByTime(1)
      expect(FakeSource.all).toHaveLength(2)
      const second = FakeSource.all[1]
      expect(second.url).toBe('/patrol/api/stream?route=issues&after=7')
      expect(first.closed).toBe(true)

      second.readyState = FakeSource.CLOSED
      second.onerror?.()
      vi.advanceTimersByTime(1999)
      expect(FakeSource.all).toHaveLength(2)
      vi.advanceTimersByTime(1)
      expect(FakeSource.all).toHaveLength(3)
    } finally {
      vi.useRealTimers()
    }
  })

  it('leaves a CONNECTING source to the browser', async () => {
    vi.useFakeTimers()
    try {
      await openStore('/#/issues')
      FakeSource.all[0].onerror?.()
      vi.advanceTimersByTime(60_000)
      expect(FakeSource.all).toHaveLength(1)
    } finally {
      vi.useRealTimers()
    }
  })

  it('passes the last event to the stream on reconnect', async () => {
    vi.doMock('../live/director', () => ({ director: { push: vi.fn(), watch: vi.fn(), last: vi.fn() } }))
    await openStore('/#/issues')
    const { reconnect } = await import('./store')
    FakeSource.all[0].emit('event', { seq: 9, kind: 'item.started' })
    reconnect()
    expect(FakeSource.all).toHaveLength(2)
    expect(FakeSource.all[1].url).toBe('/patrol/api/stream?route=issues&after=9')
  })

  it('opens the stream of a fixture state after its overlay loads', async () => {
    const meta = document.createElement('meta')
    meta.name = 'patrol-fixture'
    document.head.appendChild(meta)
    try {
      vi.resetModules()
      vi.stubGlobal('EventSource', FakeSource)
      history.replaceState(null, '', '/?state=held#/issues')
      await import('../fixtures/states')
      const store = await import('./store')
      expect(FakeSource.all).toHaveLength(0)
      await vi.waitFor(() => expect(FakeSource.all).toHaveLength(1))
      const lib = await import('@testing-library/react')
      const board = lib.renderHook(() => store.useBoard())
      lib.act(() => FakeSource.all[0].emit('message', testBoard({ routes: ['issues'] })))
      expect(board.result.current?.steward.held).toBe(true)
    } finally {
      meta.remove()
    }
  })

  it('opens the stream at import without the fixture meta', async () => {
    await openStore('/?state=held#/issues')
    expect(FakeSource.all).toHaveLength(1)
  })

  it('opens no stream on the tailnet until the phone is paired', async () => {
    const entry = document.createElement('meta')
    entry.name = 'patrol-entry'
    entry.content = 'tailnet'
    document.head.appendChild(entry)
    const token = document.createElement('meta')
    token.name = 'patrol-token'
    token.content = 'tail-tok'
    try {
      const navigate = await openStore('/patrol')
      navigate('/patrol#/reviews')
      expect(FakeSource.all).toHaveLength(0)
      document.head.appendChild(token)
      await openStore('/patrol')
      expect(FakeSource.all).toHaveLength(1)
    } finally {
      entry.remove()
      token.remove()
    }
  })

  it('opens no stream for a hash change inside the same routes', async () => {
    const navigate = await openStore('/#/issues')
    navigate('/#/issues/issue/7')
    expect(FakeSource.all).toHaveLength(1)
  })
})

describe('useDeadline', () => {
  afterEach(() => vi.useRealTimers())

  it('flips once at the deadline, re-arms when it changes and never fires for 0', () => {
    vi.useFakeTimers()
    vi.setSystemTime(1_000_000)
    let renders = 0
    const { result, rerender } = renderHook(
      ({ at }) => {
        renders++
        return useDeadline(at)
      },
      { initialProps: { at: 1_005_000 } },
    )
    expect(result.current).toBe(false)
    act(() => {
      vi.advanceTimersByTime(4999)
    })
    expect(result.current).toBe(false)
    act(() => {
      vi.advanceTimersByTime(1)
    })
    expect(result.current).toBe(true)
    const done = renders
    act(() => {
      vi.advanceTimersByTime(60_000)
    })
    expect(renders).toBe(done)

    rerender({ at: 1_070_000 })
    expect(result.current).toBe(false)
    act(() => {
      vi.advanceTimersByTime(5000)
    })
    expect(result.current).toBe(true)

    rerender({ at: 0 })
    expect(result.current).toBe(false)
  })
})

describe('BoardFixture', () => {
  const fixture = testBoard({ state: 'stopping', steward: { held: true } })
  const inside = ({ children }: { children: ReactNode }) =>
    createElement(BoardFixture.Provider, { value: fixture }, children)

  it('gives useBoard its board inside the provider and the live one outside', () => {
    expect(renderHook(() => useBoard(), { wrapper: inside }).result.current).toBe(fixture)
    expect(renderHook(() => useBoard()).result.current).toBeNull()
    expect(renderHook(() => useBoardKey(b => b.state), { wrapper: inside }).result.current).toBe('stopping')
  })

  it('has useHealth and useAvailable read the fixture board', () => {
    expect(renderHook(() => useHealth(), { wrapper: inside }).result.current.b).toBe(fixture)
    expect(renderHook(() => useAvailable('steward'), { wrapper: inside }).result.current).toEqual({
      ok: false,
      reason: 'patrol stopping',
    })
    expect(renderHook(() => useAvailable('steward')).result.current).toEqual({ ok: true })
  })

  it('leaves tasks to the feature own reason on a held board', () => {
    const on = (f: object) => {
      const board = testBoard({ state: 'held', features: [{ name: 'tasks', live: true, ready: true, ...f }] })
      const wrapper = ({ children }: { children: ReactNode }) =>
        createElement(BoardFixture.Provider, { value: board }, children)
      return renderHook(() => useAvailable('tasks'), { wrapper }).result.current
    }
    expect(on({})).toEqual({ ok: true })
    expect(on({ ready: false, hand: true })).toEqual({ ok: true })
    expect(on({ ready: false, holder: 'internet' })).toEqual({
      ok: false,
      reason: expect.stringContaining('tasks not ready: internet'),
    })
  })
})
