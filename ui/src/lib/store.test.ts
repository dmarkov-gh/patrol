import { act, renderHook } from '@testing-library/react'
import { createElement, type ReactNode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../fixtures/test-board'
import { GONE_MS } from './board'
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
  static OPEN = 1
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
    const ev = { data: name === 'snapshot' ? String(data) : JSON.stringify(data) }
    if (name === 'message') this.onmessage?.(ev)
    else this.handlers.get(name)?.(ev)
  }
}

describe('the stream follows the route', () => {
  afterEach(() => {
    vi.useRealTimers()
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

  it.each([
    ['the Mac', 't'],
    ["the paired phone's", undefined],
  ])("follows the reset row after startUpdate('reset') and reloads on a new boot: %s board", async (_, token) => {
    const { src, store, act, renderHook: render } = await openUpdate()
    const frame = (boot: string, commands: CommandRow[] = []) =>
      act(() => src.emit('message', testBoard({ routes: ['issues'], token, boot, commands })))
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

    vi.useFakeTimers()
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

  // A whole frame as the stream sends it: `leaders` names the heads, the steward's head its cards, each under its own key.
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
    leaders: ['steward', 'inspector'],
    'leaders/steward': head('steward', ids),
    'leaders/inspector': inspector,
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

    act(() => src.emit('patch', { set: { 'leaders/inspector': { ...inspector, used: 1 } } }))
    expect(shown().leaders[1].used).toBe(1)
    expect(shown().leaders[0]).toBe(renamed.leaders[0])

    act(() => src.emit('patch', { set: { 'leaders/steward': head('steward', [1, 2]) }, del: ['leaders/steward/3'] }))
    expect(shown().leaders[0].cards.map(c => c.id)).toEqual([1, 2])
    expect(shown().leaders[0].cards[0]).toBe(one)

    act(() => src.emit('patch', { set: { 'leaders/steward': head('steward', [2, 1]) } }))
    expect(shown().leaders[0].cards.map(c => c.id)).toEqual([2, 1])
    expect(shown().leaders[0].cards[1]).toBe(one)
    expect(shown().steward.issues[1]).toBe(first.steward.issues[0])
  })

  it('merges task, part and agent patches into the board', async () => {
    const { src, store, act, renderHook: render } = await openUpdate()
    const board = render(() => store.useBoard())
    const shown = () => board.result.current ?? testBoard()
    const task = (key: string, ids: number[], stage = 'new') => ({ key, summary: key, stage, parts: ids })
    const agent = (name: string, profile = '') => ({ area: { agent: name }, profile })
    act(() =>
      src.emit('message', {
        ...wired([]),
        tasks: [task('A-1', [1, 2]), task('A-2', [3])],
        areas: ['guard', 'scribe'],
        'tasks/A-1/1': card(1, 'working'),
        'tasks/A-1/2': card(2, 'working'),
        'tasks/A-2/3': card(3, 'working'),
        'areas/guard': agent('guard'),
        'areas/scribe': agent('scribe'),
      }),
    )
    const first = shown()
    const [a, b] = first.tasks
    const [one, two] = a.parts
    const [guard, scribe] = first.areas
    expect(a.parts.map(p => p.id)).toEqual([1, 2])
    expect(Object.keys(first).filter(k => k.includes('/'))).toEqual([])

    act(() => src.emit('patch', { set: { 'tasks/A-1/2': { ...two, title: 'T2 renamed' } } }))
    expect(shown().tasks[0].parts.map(p => p.title)).toEqual(['T1', 'T2 renamed'])
    expect(shown().tasks[0].parts[0]).toBe(one)
    expect(shown().tasks[1]).toBe(b)
    expect(shown().areas).toBe(first.areas)

    const renamed = shown().tasks[0]
    act(() => src.emit('patch', { set: { tasks: [task('A-1', [1, 2]), task('A-2', [3], 'done')] } }))
    expect(shown().tasks[0]).toBe(renamed)
    expect(shown().tasks[1].stage).toBe('done')
    expect(shown().tasks[1].parts).toBe(b.parts)

    act(() =>
      src.emit('patch', {
        set: { tasks: [task('A-1', [4, 1])], 'tasks/A-1/4': card(4, 'working') },
        del: ['tasks/A-1/2', 'tasks/A-2/3'],
      }),
    )
    expect(shown().tasks.map(t => t.parts.map(p => p.id))).toEqual([[4, 1]])
    expect(shown().tasks[0].parts[1]).toBe(one)

    act(() => src.emit('patch', { set: { 'areas/scribe': agent('scribe', 'work') } }))
    expect(shown().areas[0]).toBe(guard)
    expect(shown().areas[1]).not.toBe(scribe)

    act(() =>
      src.emit('patch', { set: { areas: ['sage', 'guard'], 'areas/sage': agent('sage') }, del: ['areas/scribe'] }),
    )
    expect(shown().areas.map(x => x.area.agent)).toEqual(['sage', 'guard'])
    expect(shown().areas[1]).toBe(guard)
    expect(Object.keys(shown()).filter(k => k.includes('/'))).toEqual([])
  })

  it('merges group, deputy and run patches into the board', async () => {
    const { src, store, act, renderHook: render } = await openUpdate()
    const board = render(() => store.useBoard())
    const shown = () => board.result.current ?? testBoard()
    const row = (key: string, line = '') => ({ key, line })
    const group = (name: string, keys: string[]) => ({ name, open: true, tasks: keys })
    const dialogue = (ask: number, why = '') => ({ ask, why })
    const run = (id: number, kind = '') => ({ id, kind })
    const agent = (name: string, runs: number[], messages = [1, 2], sent = [1, 2]) => ({
      area: { agent: name },
      runs,
      messages,
      sent,
    })
    const line = (id: number, text = '') => ({ id, text })
    const deputy = (history: number[]) => ({
      level: 'low',
      levels: [],
      history,
      decisions: ['4', 'record-9'],
      summaries: [8, 7],
    })
    const summary = (id: number, read = false) => ({ id, read })
    act(() =>
      src.emit('message', {
        ...wired([]),
        groups: [group('work', ['A-1', 'A-2']), group('done', ['A-3'])],
        'groups/A-1': row('A-1'),
        'groups/A-2': row('A-2'),
        'groups/A-3': row('A-3'),
        deputy: deputy([1, 2]),
        'deputy/1': dialogue(1),
        'deputy/2': dialogue(2),
        'deputy/decisions/4': { ask: 4 },
        'deputy/decisions/record-9': { id: 9 },
        'deputy/summaries/7': summary(7, true),
        'deputy/summaries/8': summary(8),
        areas: ['guard'],
        'areas/guard': agent('guard', [5, 6]),
        'areas/guard/5': run(5),
        'areas/guard/6': run(6),
        'areas/guard/messages/1': line(1),
        'areas/guard/messages/2': line(2),
        'areas/guard/sent/1': line(1),
        'areas/guard/sent/2': line(2),
      }),
    )
    const first = shown()
    const [work, done] = first.groups
    expect(first.groups.map(g => g.tasks)).toEqual([[row('A-1'), row('A-2')], [row('A-3')]])
    expect(first.deputy).toEqual({
      ...deputy([]),
      history: [dialogue(1), dialogue(2)],
      decisions: [{ ask: 4 }, { id: 9 }],
      summaries: [summary(8), summary(7, true)],
    })
    expect(first.areas[0]).toEqual({
      area: { agent: 'guard' },
      runs: [run(5), run(6)],
      messages: [line(1), line(2)],
      sent: [line(1), line(2)],
    })
    expect(Object.keys(first).filter(k => k.includes('/'))).toEqual([])

    act(() => src.emit('patch', { set: { 'groups/A-2': row('A-2', 'x') } }))
    expect(shown().groups[0].tasks[0]).toBe(work.tasks[0])
    expect(shown().groups[0].tasks[1].line).toBe('x')
    expect(shown().groups[1]).toBe(done)
    expect(shown().deputy).toBe(first.deputy)
    expect(shown().areas).toBe(first.areas)

    act(() => src.emit('patch', { set: { 'deputy/2': dialogue(2, 'y'), 'areas/guard/6': run(6, 'z') } }))
    expect(shown().deputy?.history?.[0]).toBe(first.deputy?.history?.[0])
    expect(shown().deputy?.history?.[1].why).toBe('y')
    expect(shown().deputy?.decisions).toBe(first.deputy?.decisions)
    expect(shown().deputy?.summaries).toBe(first.deputy?.summaries)
    act(() => src.emit('patch', { set: { 'deputy/summaries/8': summary(8, true) } }))
    expect(shown().deputy?.summaries?.[0].read).toBe(true)
    expect(shown().deputy?.summaries?.[1]).toBe(first.deputy?.summaries?.[1])
    expect(shown().areas[0].runs?.[0]).toBe(first.areas[0].runs?.[0])
    expect(shown().areas[0].runs?.[1].kind).toBe('z')
    expect(shown().areas[0].messages).toBe(first.areas[0].messages)
    expect(shown().areas[0].sent).toBe(first.areas[0].sent)

    const runsAfter = shown().areas[0].runs
    act(() => src.emit('patch', { set: { 'areas/guard/messages/2': line(2, 'm') } }))
    expect(shown().areas[0].messages?.[0]).toBe(first.areas[0].messages?.[0])
    expect(shown().areas[0].messages?.[1]).toEqual(line(2, 'm'))
    expect(shown().areas[0].sent).toBe(first.areas[0].sent)
    expect(shown().areas[0].runs).toBe(runsAfter)

    const messagesAfter = shown().areas[0].messages
    act(() => src.emit('patch', { set: { 'areas/guard/sent/2': line(2, 's') } }))
    expect(shown().areas[0].sent?.[0]).toBe(first.areas[0].sent?.[0])
    expect(shown().areas[0].sent?.[1].text).toBe('s')
    expect(shown().areas[0].messages).toBe(messagesAfter)

    act(() =>
      src.emit('patch', {
        set: {
          groups: [group('work', ['A-1']), group('done', ['A-3'])],
          deputy: deputy([2]),
          'areas/guard': agent('guard', [6], [2], [2]),
        },
        del: ['groups/A-2', 'deputy/1', 'areas/guard/5', 'areas/guard/messages/1', 'areas/guard/sent/1'],
      }),
    )
    expect(shown().groups[0].tasks.map(t => t.key)).toEqual(['A-1'])
    expect(shown().groups[1]).toBe(done)
    expect(shown().deputy?.history?.map(d => d.ask)).toEqual([2])
    expect(shown().areas[0].runs?.map(r => r.id)).toEqual([6])
    expect(shown().areas[0].messages?.map(m => m.id)).toEqual([2])
    expect(shown().areas[0].sent?.map(s => s.id)).toEqual([2])
  })

  it('merges job and feature patches into the board', async () => {
    const { src, store, act, renderHook: render } = await openUpdate()
    const board = render(() => store.useBoard())
    const shown = () => board.result.current ?? testBoard()
    const job = (name: string, state = 'ok') => ({ name, label: name, state })
    const feature = (name: string, what = '') => ({ name, what })
    act(() =>
      src.emit('message', {
        ...wired([]),
        jobs: ['mr/poll', 'jira/sync'],
        features: ['mr', 'jira'],
        'jobs/mr/poll': job('mr/poll'),
        'jobs/jira/sync': job('jira/sync'),
        'features/mr': feature('mr'),
        'features/jira': feature('jira'),
      }),
    )
    const first = shown()
    const [poll, sync] = first.jobs
    const [mr, jira] = first.features ?? []
    expect(first.jobs.map(j => j.name)).toEqual(['mr/poll', 'jira/sync'])

    act(() => src.emit('patch', { set: { 'jobs/mr/poll': job('mr/poll', 'running') } }))
    expect(shown().jobs[0].state).toBe('running')
    expect(shown().jobs[0]).not.toBe(poll)
    expect(shown().jobs[1]).toBe(sync)
    expect(shown().features).toBe(first.features)

    const jobs = shown().jobs
    act(() => src.emit('patch', { set: { 'features/mr': feature('mr', 'busy') } }))
    expect(shown().jobs).toBe(jobs)
    expect(shown().features?.[0]).not.toBe(mr)
    expect(shown().features?.[1]).toBe(jira)

    const recent = [{ name: 'coder:1' }]
    act(() => src.emit('patch', { set: { 'features/mr:work': { now: ['mr/poll'], recent } } }))
    const worked = shown().features
    expect(worked?.[0]).toMatchObject({ what: 'busy', now: ['mr/poll'], recent })
    expect(worked?.[1]).toBe(jira)
    act(() => src.emit('patch', { set: { 'jobs/mr/poll': job('mr/poll') } }))
    expect(shown().features).toBe(worked)
    act(() => src.emit('patch', { del: ['features/mr:work'] }))
    expect(shown().features?.[0]).not.toHaveProperty('now')
    expect(shown().features?.[0]).not.toHaveProperty('recent')

    act(() =>
      src.emit('patch', {
        set: {
          jobs: ['ci/run', 'jira/sync'],
          'jobs/ci/run': job('ci/run'),
          features: ['ci', 'jira'],
          'features/ci': feature('ci'),
        },
        del: ['jobs/mr/poll', 'features/mr'],
      }),
    )
    expect(shown().jobs.map(j => j.name)).toEqual(['ci/run', 'jira/sync'])
    expect(shown().features?.map(f => f.name)).toEqual(['ci', 'jira'])

    act(() => src.emit('patch', { set: { jobs: ['jira/sync', 'ci/run'], features: ['jira', 'ci'] } }))
    expect(shown().jobs.map(j => j.name)).toEqual(['jira/sync', 'ci/run'])
    expect(shown().jobs[0]).toBe(sync)
    expect(shown().features?.[0]).toBe(jira)
    expect(Object.keys(shown()).filter(k => k.includes('/'))).toEqual([])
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

  it('stops a refused stream until another tab brings a credential', async () => {
    vi.useFakeTimers()
    document.head.innerHTML = '<meta name="patrol-keyed">'
    const asked: string[] = []
    vi.stubGlobal('fetch', async (path: string) => {
      asked.push(path)
      return new Response('open the page again', { status: 403, headers: { 'Patrol-Refused': '1' } })
    })
    try {
      await openStore('/patrol?in=cmux&bridge=1#/issues')
      const { refused } = await import('./credential')
      await vi.advanceTimersByTimeAsync(60_000)
      expect(refused()).toBe('open the page again')
      expect(asked).toEqual(['/patrol/api/stream?route=issues&in=cmux&bridge=1'])

      dispatchEvent(new StorageEvent('storage', { key: 'patrol:credential', newValue: 'new' }))
      await vi.advanceTimersByTimeAsync(0)
      expect(asked).toHaveLength(2)
    } finally {
      vi.useRealTimers()
      document.head.innerHTML = ''
    }
  })

  it('names the held snapshot on a route switch and patches onto it', async () => {
    const navigate = await openStore('/#/issues')
    const store = await import('./store')
    const { renderHook: render } = await import('@testing-library/react')
    const board = render(() => store.useBoard())
    const [issues] = FakeSource.all
    act(() => {
      issues.emit('message', wired([1, 2]))
      issues.emit('snapshot', 'b.1')
    })

    navigate('/#/reviews/board')
    const reviews = FakeSource.all[1]
    expect(reviews.url).toBe('/patrol/api/stream?route=reviews&have=b.1')

    act(() => {
      issues.emit('patch', { set: { 'leaders/steward/2': { ...card(2, 'working'), title: 'late' } } })
      issues.emit('snapshot', 'b.2')
      reviews.emit('patch', { set: { 'leaders/steward/1': { ...card(1, 'working'), title: 'new' } } })
      reviews.emit('snapshot', 'b.3')
    })
    expect(board.result.current?.leaders[0].cards.map(c => c.title)).toEqual(['new', 'T2'])
    expect(issues.closed).toBe(true)

    // A torn patch leaves the keys matching no snapshot.
    act(() => {
      reviews.emit('patch', undefined)
      reviews.emit('snapshot', 'b.4')
    })
    navigate('/#/issues')
    expect(FakeSource.all[2].url).toBe('/patrol/api/stream?route=issues&have=b.3')
  })

  it('reopens a lost stream with the current snapshot', async () => {
    vi.useFakeTimers()
    try {
      const navigate = await openStore('/#/issues')
      const store = await import('./store')
      const { renderHook: render } = await import('@testing-library/react')
      const board = render(() => store.useBoard())
      const [first] = FakeSource.all
      act(() => {
        first.emit('message', wired([1, 2]))
        first.emit('snapshot', 'b.1')
        first.emit('patch', { set: { 'leaders/steward': head('steward', [1]) }, del: ['leaders/steward/2'] })
        first.emit('snapshot', 'b.2')
      })
      act(() => first.onerror?.())
      expect(first.closed).toBe(true)
      vi.advanceTimersByTime(1000)
      const second = FakeSource.all[1]
      expect(second.url).toBe('/patrol/api/stream?route=issues&have=b.2')
      act(() => second.emit('patch', {}))
      expect(board.result.current?.leaders[0].cards.map(c => c.id)).toEqual([1])

      // Lost again and again, the delay stops at 4 s.
      for (const wait of [1000, 2000, 4000, 4000]) {
        const n = FakeSource.all.length
        act(() => FakeSource.all[n - 1].onerror?.())
        vi.advanceTimersByTime(wait - 1)
        expect(FakeSource.all).toHaveLength(n)
        vi.advanceTimersByTime(1)
        expect(FakeSource.all).toHaveLength(n + 1)
      }

      const old = FakeSource.all[FakeSource.all.length - 1]
      navigate('/#/reviews')
      const count = FakeSource.all.length
      act(() => old.onerror?.())
      expect(old.closed).toBe(true)
      vi.advanceTimersByTime(60_000)
      expect(FakeSource.all).toHaveLength(count)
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

  it.each([
    ['a fixture page releases', ''],
    ['a live page keeps', null],
    ['a dev server page keeps', 'live'],
  ])('%s its stream after the first board', async (_, content) => {
    const fixture = content === ''
    const meta = document.createElement('meta')
    meta.name = 'patrol-fixture'
    meta.content = content ?? ''
    if (content !== null) document.head.appendChild(meta)
    vi.useFakeTimers()
    try {
      const navigate = await openStore('/#/issues')
      const store = await import('./store')
      const { act, renderHook: render } = await import('@testing-library/react')
      const health = render(() => store.useHealth())
      const [first] = FakeSource.all
      expect(first.closed).toBe(false)

      act(() => first.emit('message', testBoard({ routes: ['issues'] })))
      expect(first.closed).toBe(fixture)
      act(() => {
        vi.advanceTimersByTime(store.STALE_MS)
      })
      expect(health.result.current).toMatchObject({ connected: true, stale: !fixture })
      expect(FakeSource.all).toHaveLength(1)

      navigate('/#/reviews/board')
      expect(FakeSource.all).toHaveLength(2)
      act(() => FakeSource.all[1].emit('message', testBoard({ routes: ['reviews'] })))
      expect(FakeSource.all[1].closed).toBe(fixture)
      health.unmount()
    } finally {
      meta.remove()
      vi.useRealTimers()
    }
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

  it('reopens the stream of a phone page shown again', async () => {
    const metas = [
      ['patrol-entry', 'tailnet'],
      ['patrol-token', 'tail-tok'],
    ].map(([name, content]) =>
      document.head.appendChild(Object.assign(document.createElement('meta'), { name, content })),
    )
    const state = vi.spyOn(document, 'visibilityState', 'get')
    const shown = (v: DocumentVisibilityState) => {
      state.mockReturnValue(v)
      document.dispatchEvent(new Event('visibilitychange'))
    }
    try {
      await openStore('/patrol')
      const reopens = (event: () => void) => {
        const last = FakeSource.all.at(-1)
        event()
        return last?.closed
      }
      expect(reopens(() => shown('visible'))).toBe(false)
      shown('hidden')
      expect(reopens(() => shown('visible'))).toBe(true)
      expect(reopens(() => dispatchEvent(new Event('online')))).toBe(true)
      expect(reopens(() => dispatchEvent(new PageTransitionEvent('pageshow')))).toBe(false)
      expect(reopens(() => dispatchEvent(new PageTransitionEvent('pageshow', { persisted: true })))).toBe(true)
    } finally {
      state.mockRestore()
      for (const m of metas) m.remove()
    }
  })

  // A fresh store and its useHealth under fake timers, on a paired phone or the Mac.
  async function openHealth(phone: boolean) {
    const metas = phone
      ? [
          ['patrol-entry', 'tailnet'],
          ['patrol-token', 'tail-tok'],
        ].map(([name, content]) =>
          document.head.appendChild(Object.assign(document.createElement('meta'), { name, content })),
        )
      : []
    vi.useFakeTimers()
    await openStore('/#/issues')
    const store = await import('./store')
    const { act, renderHook: render } = await import('@testing-library/react')
    const health = render(() => store.useHealth())
    return {
      store,
      gone: () => health.result.current.gone,
      since: () => health.result.current.lostAt,
      wait: (ms: number) => {
        act(() => {
          vi.advanceTimersByTime(ms)
        })
      },
      emit: (commands: CommandRow[] = []) => {
        act(() => {
          FakeSource.all.at(-1)?.emit('message', testBoard({ routes: ['issues'], commands }))
        })
      },
      lose: () => {
        act(() => {
          FakeSource.all.at(-1)?.onerror?.()
        })
      },
      done: () => {
        health.unmount()
        for (const m of metas) m.remove()
        vi.useRealTimers()
      },
    }
  }

  it.each([
    ['a paired phone', true, [], 'PHONE_GONE_MS'],
    ['a paired phone during a reload', true, [{ cmd: 'reload', state: 'running' }], 'GONE_MS'],
    ['the Mac', false, [], 'GONE_MS'],
    ['a paired phone before its first board', true, null, 'GONE_MS'],
  ] as const)('a lost link is gone on %s after its own threshold', async (_, phone, commands, limit) => {
    const page = await openHealth(phone)
    try {
      const ms = limit === 'GONE_MS' ? GONE_MS : page.store.PHONE_GONE_MS
      if (commands) page.emit([...commands])
      page.lose()
      page.wait(ms - 1)
      expect(page.gone()).toBe(false)
      page.wait(1)
      expect(page.gone()).toBe(true)
    } finally {
      page.done()
    }
  })

  it('a phone page shown again goes gone when its stream hangs, and restarts a lost link', async () => {
    const page = await openHealth(true)
    const ms = page.store.PHONE_GONE_MS
    try {
      page.emit()
      dispatchEvent(new Event('online'))
      page.wait(ms - 1)
      expect(page.gone()).toBe(false)
      // The hung stream is found at `ms`; the down screen's own timer, already due, fires on the next tick.
      page.wait(1)
      page.wait(1)
      expect(page.gone()).toBe(true)

      const lost = page.since()
      act(() => void dispatchEvent(new Event('online')))
      expect(page.gone()).toBe(false)
      page.wait(ms)
      expect(page.gone()).toBe(true)
      expect(page.since()).toBe(lost)

      act(() => void dispatchEvent(new Event('online')))
      const opened = FakeSource.all.at(-1)
      if (opened) opened.readyState = FakeSource.OPEN
      page.emit()
      page.wait(GONE_MS)
      expect(page.gone()).toBe(false)
    } finally {
      page.done()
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
