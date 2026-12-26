import type { ReactNode } from 'react'

import { act, render, renderHook } from '@testing-library/react'
import { Bell } from 'lucide-react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { testArea, testBoard } from '../fixtures/test-board'
import { featureNeeds, leaderTip, navMark, navTip } from '../lib/board'
import { garageMark } from '../lib/garage'
import { BoardFixture } from '../lib/store'
import { director } from '../live/director'
import { NavFlashContext, NavIcon, useItemFlash, useLeaderBeats, useNavFlash, useNavNow } from './nav-marks'

import type { Event } from '../api/journal'
import type { Run } from '../api/area'
import type { CheckRow, FeatureRow, Job, LeaderCard, SessionRow } from '../api/web'
import type { NavMark } from '../lib/board'
import type { ItemView } from '../lib/cards'
import type { Board, IssueRow } from '../lib/types'

const UP = { connected: true, stale: false }

const feature = (name: string, x: Partial<FeatureRow> = {}): FeatureRow => ({ name, live: true, ready: true, ...x })

const job = (name: string, x: Partial<Job> = {}): Job => ({
  name,
  label: name.toUpperCase(),
  owner: 'patrol',
  does: [],
  state: 'ok',
  every: '1m',
  ...x,
})

const leader = (role: string, x: Partial<LeaderCard> = {}): LeaderCard => ({
  role,
  name: role,
  intake: true,
  slots: 0,
  used: 0,
  busy: 0,
  cards: [],
  ...x,
})

const run = (id: number, result?: string): Run => ({
  id,
  area: 'x',
  kind: 'pass',
  started: 1,
  ended: result ? 2 : undefined,
  result,
  output: { result: '', report: '' },
  outcome: {},
})

// eslint-disable-next-line @typescript-eslint/consistent-type-assertions
const part = (id: number) => ({ id }) as unknown as ItemView

const opened = (id: number) =>
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  ({ id, attempt: 1, steps: [{ attempt: 1, step: 'code' }] }) as unknown as ItemView

// eslint-disable-next-line @typescript-eslint/consistent-type-assertions
const task = (p: ItemView) => ({ key: 'A-1', parts: [p] }) as unknown as NonNullable<Board['tasks']>[number]

// eslint-disable-next-line @typescript-eslint/consistent-type-assertions
const issue = (id: number) => ({ id }) as unknown as IssueRow

describe('navMark', () => {
  it('counts the Garage causes on Patrol, none at zero', () => {
    const cause = { kind: 'problem', what: 'a', why: '', fix: { kind: 'none' } }
    expect(navMark(testBoard(), 'patrol').count).toBe(0)
    expect(navMark(testBoard({ causes: [cause, cause, cause] }), 'patrol').count).toBe(3)
  })

  describe('Garage badge', () => {
    const row = (group: string, what = group) => ({ kind: 'problem', what, why: '', fix: { kind: 'none' }, group })
    const mark = (causes: ReturnType<typeof row>[], errors?: ReturnType<typeof row>[]) =>
      garageMark(testBoard({ causes, errors }))

    it('counts one fix row in the fix tone', () => {
      expect(mark([row('fix')])).toEqual({ count: 1, tone: 'you' })
      expect(navMark(testBoard({ causes: [row('fix')] }), 'patrol')).toMatchObject({ count: 1, tone: 'you' })
    })

    it('takes the tone of the senior kind: issue over fix over new', () => {
      expect(mark([row('fix'), row('issue')]).tone).toBe('accent')
      expect(mark([row('pending'), row('fix')]).tone).toBe('you')
    })

    it('takes the fail tone from a broken row over every other kind', () => {
      expect(mark([row('fix'), row('issue'), row('broken')])).toEqual({ count: 3, tone: 'fail' })
      expect(mark([row('pending')], [row('broken')]).tone).toBe('fail')
    })

    it('shows no number and no tone for only fine rows or none', () => {
      expect(mark([row('fine')])).toEqual({ count: 0 })
      expect(mark([])).toEqual({ count: 0 })
      expect(navMark(testBoard({ causes: [row('fine')] }), 'patrol').count).toBe(0)
    })

    it('counts the errors with the causes, skipping fine ones', () => {
      expect(mark([row('fix')], [row('pending'), row('fine')])).toEqual({ count: 2, tone: 'you' })
    })
  })

  it('picks the leader mark by gate: not live over not ready over intake off, else the dot', () => {
    const f = (live: boolean, ready: boolean) => testBoard({ features: [feature('tasks', { live, ready })] })
    expect(navMark(f(false, false), 'tasks').off).toBe('not-live')
    expect(navMark(f(true, false), 'tasks').off).toBe('not-ready')
    const paused = testBoard({ leaders: [leader('foreman', { intake: false })] })
    expect(navMark(paused, 'tasks').off).toBe('intake-off')
    const on = { leaders: [leader('foreman')] }
    expect(navMark({ ...f(true, true), ...on }, 'tasks').off).toBeUndefined()
    expect(navMark({ ...f(true, false), ...on }, 'issues').off).toBeUndefined()
  })

  it('reads busy from jobs and leaders, else sleeps; a flash wins', () => {
    expect(navMark(testBoard(), 'patrol').now).toBe('sleep')
    expect(navMark(testBoard({ jobs: [job('a', { state: 'running' })] }), 'patrol').now).toBe('busy')
    expect(navMark(testBoard({ jobs: [job('a', { state: 'error' })] }), 'patrol').now).toBe('sleep')
    const busy = (x: Partial<LeaderCard>) => navMark(testBoard({ leaders: [leader('foreman', x)] }), 'tasks').now
    expect(busy({ busy: 1 })).toBe('sleep')
    expect(busy({ running: true })).toBe('busy')
    expect(busy({})).toBe('sleep')
    const open = opened(1)
    const at = (x: Partial<Board>, id = 'tasks') => navMark(testBoard(x), id).now
    expect(at({ leaders: [leader('foreman')], tasks: [task(open)] })).toBe('busy')
    const planner: SessionRow = { name: 'A-1', kind: 'planner', state: 'running', busy: true }
    expect(at({ leaders: [leader('foreman')], sessions: [planner] })).toBe('busy')
    expect(at({ leaders: [leader('inspector', { busy: 1 })] }, 'reviews')).toBe('sleep')
    expect(at({ leaders: [leader('inspector', { cards: [open] })] }, 'reviews')).toBe('busy')
    expect(at({ leaders: [leader('steward', { busy: 1 })] }, 'issues')).toBe('busy')
    expect(navMark(testBoard(), 'patrol', 'fail').now).toBe('fail')
  })
})

describe('leaderTip', () => {
  it('names the holder of a feature that is off, else the intake', () => {
    const held = testBoard({ features: [feature('tasks', { ready: false, holder: 'user away' })] })
    expect(leaderTip(held, 'foreman')).toBe('user away')
    expect(leaderTip(testBoard({ features: [feature('tasks', { live: false })] }), 'foreman')).toBe('not live')
    expect(leaderTip(testBoard({ leaders: [leader('foreman')] }), 'foreman')).toBe('intake on')
    expect(leaderTip(testBoard({ leaders: [leader('foreman', { intake: false })] }), 'foreman')).toBe('intake paused')
  })
})

// The Patrol item's tip without its `Patrol · ` head: the lead line, then one line per non-empty group.
const patrolTip = (b: Board | null, link: { connected: boolean; stale: boolean }): string => {
  if (!link.connected) return 'patrol is not answering'
  if (!b) return ''
  const [head, ...rest] = navTip(b, 'patrol', 'Patrol', link).split('\n')
  return [head.replace('Patrol · ', '').replace(/^ok$/, ''), ...rest].filter(Boolean).join('\n')
}

describe('the Patrol tip', () => {
  const cause = (what: string) => ({ kind: 'problem', what, why: '', fix: { kind: 'none' } })
  const check = (name: string, state: string): CheckRow => ({ name, type: 'tcp', state })
  const session = (name: string, busy: boolean): SessionRow => ({
    name,
    kind: 'step',
    state: 'running',
    busy,
  })

  it('puts each group on its own line with its names, in order, and leaves empty groups out', () => {
    expect(patrolTip(testBoard(), UP)).toBe('')
    const b = testBoard({
      causes: [cause('gitlab')],
      features: [
        feature('tasks', { live: false, holder: 'gitlab down' }),
        feature('reviews', { ready: false }),
        feature('jobs'),
        feature('docker', { live: false, asleep: true }),
        feature('kind', { live: false, asleep: true }),
      ],
      checks: [check('gitlab', 'down'), check('cmux', 'up')],
      jobs: [job('mrs', { state: 'overdue' }), job('refresh', { state: 'running' })],
      sessions: [session('item:5:coder:1', true), session('chat-K-1', false)],
    })
    expect(patrolTip(b, UP).split('\n')).toEqual([
      'Garage: gitlab',
      'Asleep: docker, kind',
      'Off: tasks, reviews',
      'Down: gitlab',
      'Failing: MRS',
    ])
  })

  it('caps each line at two names and counts the rest', () => {
    const b = testBoard({ features: ['a', 'b', 'c', 'd', 'e'].map(n => feature(n, { ready: false })) })
    expect(patrolTip(b, UP)).toBe('Off: a, b, +3')
  })

  it('splits down checks from failing jobs like Engine, resting checks nowhere', () => {
    const b = testBoard({
      checks: [check('gitlab', 'down'), { ...check('docker', 'down'), resting: 1 }, check('cmux', 'up')],
      jobs: [job('mrs', { state: 'error' })],
      other_jobs: [job('sweep', { state: 'overdue' })],
    })
    expect(patrolTip(b, UP).split('\n')).toEqual(['Down: gitlab', 'Failing: MRS, SWEEP'])
  })

  it('names the non-fine causes and errors in the Garage line', () => {
    const b = testBoard({
      causes: [cause('a'), { ...cause('b'), group: 'fine' }],
      errors: [cause('c')],
    })
    expect(patrolTip(b, UP)).toBe('Garage: a, c')
    expect(patrolTip(testBoard({ causes: [{ ...cause('b'), group: 'fine' }] }), UP)).toBe('')
  })

  it('lists asleep features apart from off and down', () => {
    const b = testBoard({
      features: [
        feature('docker', { live: false, asleep: true }),
        feature('kind', { live: false, asleep: true }),
        feature('reviews', { ready: false }),
      ],
      checks: [
        { ...check('docker', 'down'), resting: 1 },
        { ...check('kind', 'down'), resting: 1 },
      ],
    })
    expect(patrolTip(b, UP).split('\n')).toEqual(['Asleep: docker, kind', 'Off: reviews'])
  })

  it('gives only the lost line while the link is lost', () => {
    const b = testBoard({ causes: [cause('gitlab')] })
    expect(patrolTip(b, { connected: false, stale: false })).toBe('patrol is not answering')
    expect(patrolTip(null, { connected: false, stale: false })).toBe('patrol is not answering')
  })

  it('leads with a stale page, an offline mode, stopping or checking, even over a failed job', () => {
    const jobs = [job('mrs', { state: 'error' })]
    const lines = (b: Board, link = UP) => patrolTip(b, link).split('\n')
    expect(lines(testBoard({ jobs }), { connected: true, stale: true })[0]).toBe('this page is stale: reload it')
    expect(lines(testBoard({ jobs, state: 'held · no network' }))[0]).toBe('held · no network')
    expect(lines(testBoard({ jobs, state: 'stopping' }))[0]).toBe('stopping')
    expect(lines(testBoard({ jobs, state: 'checking' }))).toEqual(['checking', 'Failing: MRS'])
  })
})

describe('featureNeeds', () => {
  const check = (name: string, state: string): CheckRow => ({ name, type: 'tcp', state })

  it('lists the failing ready checks and leaves live empty', () => {
    const f = feature('tasks', { ready: false, ready_checks: ['work-net', 'kind'] })
    const b = testBoard({ features: [f], checks: [check('work-net', 'down'), check('kind', 'up')] })
    expect(featureNeeds(b, f)).toEqual({ live: [], ready: ['work-net'] })
  })

  it('lists the needs that are not live', () => {
    const f = feature('kind', { live: false, needs: ['docker', 'os'] })
    const b = testBoard({ features: [f, feature('docker', { live: false }), feature('os')] })
    expect(featureNeeds(b, f)).toEqual({ live: ['docker'], ready: [] })
  })
})

describe('navTip', () => {
  const check = (name: string, state: string): CheckRow => ({ name, type: 'tcp', state })
  const lines = (b: Board | null, id: string, label: string, link = UP) => navTip(b, id, label, link).split('\n')

  it('names a held leader and what holds it, without In work', () => {
    const f = feature('tasks', { ready: false, ready_checks: ['work-net'] })
    const b = testBoard({ features: [f], checks: [check('work-net', 'down')] })
    expect(lines(b, 'tasks', 'Tasks')).toEqual(['Tasks · not ready', 'Ready need: work-net'])
  })

  it('shows the busy slots while the intake is on', () => {
    const b = testBoard({ leaders: [leader('steward', { used: 2, slots: 3 })] })
    expect(lines(b, 'issues', 'Issues')).toEqual(['Issues · intake on', 'In work 2/3'])
  })

  it('shows no In work line while the intake is paused', () => {
    const b = testBoard({ leaders: [leader('steward', { intake: false, used: 2, slots: 3 })] })
    expect(lines(b, 'issues', 'Issues')).toEqual(['Issues · intake paused'])
  })

  it('tips Patrol with ok, the lead line or the lost link, then the groups', () => {
    expect(lines(testBoard(), 'patrol', 'Patrol')).toEqual(['Patrol · ok'])
    expect(lines(testBoard({ state: 'checking' }), 'patrol', 'Patrol')).toEqual(['Patrol · checking'])
    const causes = [{ kind: 'problem', what: 'a', why: '', fix: { kind: 'none' } }]
    expect(lines(testBoard({ causes }), 'patrol', 'Patrol')).toEqual(['Patrol · ok', 'Garage: a'])
    expect(lines(testBoard(), 'patrol', 'Patrol', { connected: false, stale: false })).toEqual([
      'Patrol · patrol is not answering',
    ])
  })

  it('gives the bare label for no board or another item', () => {
    expect(navTip(null, 'issues', 'Issues', UP)).toBe('Issues')
    expect(navTip(testBoard(), 'settings', 'Settings', UP)).toBe('Settings')
  })
})

let seq = 0
const ended = (item: number, result: string): Event => ({
  seq: ++seq,
  at: 1,
  kind: 'step.ended',
  actor: 'coder',
  item,
  payload: { result },
})

describe('NavIcon', () => {
  it('puts the now dot in a flex wrapper at the icon corner, so the dot gets no baseline offset', () => {
    const { container } = render(<NavIcon icon={Bell} mark={{ count: 0, now: 'busy' }} />)
    const wrapper = container.querySelector('[data-now]')?.parentElement
    expect([...(wrapper?.classList ?? [])]).toEqual(expect.arrayContaining(['flex', '-bottom-1.5', '-right-1.5']))
  })

  it('paints the count badge in the mark tone, red without one', () => {
    const badge = (mark: NavMark) => render(<NavIcon icon={Bell} mark={mark} />).container.querySelector('.badge-t')
    expect(badge({ count: 1, now: 'sleep', tone: 'you' })?.classList.contains('t-you')).toBe(true)
    expect(badge({ count: 1, now: 'sleep' })?.classList.contains('t-fail')).toBe(true)
  })
})

describe('useNavNow', () => {
  const nav = (b: Board | null, flash: Partial<Record<string, 'ok' | 'fail'>>) => {
    const wrapper = ({ children }: { children: ReactNode }) => (
      <BoardFixture value={b}>
        <NavFlashContext value={flash}>{children}</NavFlashContext>
      </BoardFixture>
    )
    return (id: string) => renderHook(() => useNavNow(id), { wrapper }).result.current
  }

  it('agrees with the nav tab: busy from the board, the flash over it, sleep with no board', () => {
    const busy = testBoard({ leaders: [leader('foreman', { running: true })], jobs: [job('a', { state: 'running' })] })
    expect(nav(busy, {})('tasks')).toBe(navMark(busy, 'tasks').now)
    expect(nav(busy, {})('tasks')).toBe('busy')
    expect(nav(busy, {})('patrol')).toBe('busy')
    expect(nav(busy, { tasks: 'ok', patrol: 'fail' })('tasks')).toBe(navMark(busy, 'tasks', 'ok').now)
    expect(nav(busy, { tasks: 'ok', patrol: 'fail' })('tasks')).toBe('ok')
    expect(nav(busy, { tasks: 'ok', patrol: 'fail' })('patrol')).toBe('fail')
    expect(nav(testBoard(), {})('issues')).toBe('sleep')
    expect(nav(null, {})('issues')).toBe('sleep')
  })
})

describe('useItemFlash', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    director.reset()
  })
  afterEach(() => {
    director.reset()
    vi.useRealTimers()
  })

  const play = (e: Event) => act(() => director.push(e))
  type Props = { runs?: Run[] }
  const mount = (runs?: Run[]) =>
    renderHook(({ runs }: Props) => useItemFlash({ items: [7], runs }), { initialProps: { runs } })

  it('flashes on a step end of its item, green on done, red on failed, gone after 1200 ms', () => {
    const { result } = mount()
    play(ended(7, 'done'))
    expect(result.current).toBe('ok')
    act(() => void vi.advanceTimersByTime(1199))
    expect(result.current).toBe('ok')
    act(() => void vi.advanceTimersByTime(1))
    expect(result.current).toBeUndefined()
    play(ended(7, 'failed'))
    expect(result.current).toBe('fail')
    act(() => void vi.advanceTimersByTime(1200))
    expect(result.current).toBeUndefined()
  })

  it('does not flash on a stopped step or a step of another item', () => {
    const { result } = mount()
    play(ended(7, 'stopped'))
    play(ended(8, 'done'))
    expect(result.current).toBeUndefined()
  })

  it('flashes on a newly ended run: green on answer, red on timeout; none for a closed one', () => {
    const { result, rerender } = mount([run(1, 'answer')])
    expect(result.current).toBeUndefined()
    rerender({ runs: [run(1, 'answer'), run(2, 'answer')] })
    expect(result.current).toBe('ok')
    act(() => void vi.advanceTimersByTime(2000))
    rerender({ runs: [run(1, 'answer'), run(2, 'answer'), run(3, 'timeout')] })
    expect(result.current).toBe('fail')
    act(() => void vi.advanceTimersByTime(2000))
    rerender({ runs: [run(1, 'answer'), run(2, 'answer'), run(3, 'timeout'), run(4, 'closed')] })
    expect(result.current).toBeUndefined()
  })

  it('draws nothing for runs ended at the first render, nor for a run still running', () => {
    const { result, rerender } = mount(undefined)
    rerender({ runs: [run(1, 'timeout')] })
    expect(result.current).toBeUndefined()
    rerender({ runs: [run(1, 'timeout'), run(2)] })
    expect(result.current).toBeUndefined()
  })
})

describe('useLeaderBeats', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    director.reset()
  })
  afterEach(() => {
    director.reset()
    vi.useRealTimers()
  })

  const board = (steward: Run[] = []) =>
    testBoard({
      steward: { issues: [issue(1)] },
      leaders: [leader('steward'), leader('inspector', { cards: [part(2)] })],
      areas: [testArea('steward', { runs: steward })],
    })

  let current = board()
  const wrapper = ({ children }: { children: ReactNode }) => <BoardFixture value={current}>{children}</BoardFixture>
  const mount = (runs?: Run[]) => {
    current = board(runs)
    return renderHook(() => useLeaderBeats('steward'), { wrapper })
  }
  const play = (e: Event) => act(() => director.push(e))

  it('draws a beat per step end of its own items: green on done, red on failed, held 3000 ms', () => {
    const { result } = mount()
    play(ended(1, 'done'))
    expect(result.current).toMatchObject([{ item: 1, kind: 'ok' }])
    act(() => void vi.advanceTimersByTime(2999))
    expect(result.current).toHaveLength(1)
    act(() => void vi.advanceTimersByTime(1))
    expect(result.current).toEqual([])
    play(ended(1, 'failed'))
    expect(result.current).toMatchObject([{ item: 1, kind: 'fail' }])
  })

  it('draws none for a stopped step, another leader’s item or an item no leader holds', () => {
    const { result } = mount()
    play(ended(1, 'stopped'))
    play(ended(2, 'done'))
    play(ended(99, 'done'))
    expect(result.current).toEqual([])
  })

  it('draws a run beat for a newly ended run of its own: green on answer, red on timeout, none for closed', () => {
    const { result, rerender } = mount([run(1, 'answer')])
    expect(result.current).toEqual([])
    const next = (...rs: Run[]) => {
      current = board([run(1, 'answer'), ...rs])
      rerender()
    }
    next(run(2, 'answer'))
    expect(result.current).toMatchObject([{ run: true, kind: 'ok' }])
    next(run(2, 'answer'), run(3, 'timeout'))
    expect(result.current).toMatchObject([{ kind: 'ok' }, { run: true, kind: 'fail' }])
    act(() => void vi.advanceTimersByTime(3000))
    next(run(2, 'answer'), run(3, 'timeout'), run(4, 'closed'), run(5))
    expect(result.current).toEqual([])
  })

  it('draws none for the runs the first board holds, nor for another leader’s run', () => {
    const { result, rerender } = mount([run(1, 'timeout')])
    current = testBoard({
      steward: { issues: [issue(1)] },
      leaders: [leader('steward'), leader('foreman')],
      areas: [testArea('steward', { runs: [run(1, 'timeout')] }), testArea('foreman', { runs: [run(7, 'answer')] })],
    })
    rerender()
    expect(result.current).toEqual([])
  })
})

describe('useNavFlash', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    director.reset()
  })
  afterEach(() => {
    director.reset()
    vi.useRealTimers()
  })

  const board = (x: Parameters<typeof testBoard>[0] = {}) =>
    testBoard({
      steward: { issues: [issue(1)] },
      leaders: [leader('inspector', { cards: [part(2)] })],
      tasks: [{ key: 'K-1', summary: '', stage: 'parts', parts: [part(3)] }],
      ...x,
    })

  // A board of these leaders with each one's runs on its agent card.
  const led = (runs: Record<string, Run[]>) =>
    board({
      leaders: Object.keys(runs).map(r => leader(r)),
      areas: Object.entries(runs).map(([r, rs]) => testArea(r, { runs: rs })),
    })
  const foreman = (rs: Run[]) => led({ foreman: rs })

  const mount = (b: Board) => renderHook(({ b }) => useNavFlash(b), { initialProps: { b } })
  const play = (e: Event) => act(() => director.push(e))

  it.each([
    [1, 'issues'],
    [2, 'reviews'],
    [3, 'tasks'],
  ])('flashes the leader of item %i on a step end: green on done, red on failed, lost, blocked', (item, id) => {
    const { result } = mount(board())
    play(ended(item, 'done'))
    expect(result.current[id]).toBe('ok')
    for (const r of ['failed', 'lost', 'blocked']) {
      act(() => void vi.advanceTimersByTime(2000))
      play(ended(item, r))
      expect(result.current[id]).toBe('fail')
    }
  })

  it('does not flash on a stopped step or an item no leader holds', () => {
    const { result } = mount(board())
    play(ended(1, 'stopped'))
    play(ended(99, 'done'))
    expect(result.current).toEqual({})
  })

  it('flashes a leader on a new ended run of its own: green on answer, red on timeout, tokens, no answer, lost', () => {
    const runs = (...rs: Run[]) => foreman(rs)
    const { result, rerender } = mount(runs(run(1, 'answer')))
    expect(result.current).toEqual({})
    let id = 1
    for (const [r, flash] of [
      ['answer', 'ok'],
      ['timeout', 'fail'],
      ['tokens', 'fail'],
      ['no answer', 'fail'],
      ['lost', 'fail'],
    ] as const) {
      act(() => void vi.advanceTimersByTime(2000))
      rerender({ b: runs(run(1, 'answer'), run(++id, r)) })
      expect(result.current.tasks).toBe(flash)
    }
  })

  it('does not flash a closed run, nor one still running', () => {
    const runs = (...rs: Run[]) => foreman(rs)
    const { result, rerender } = mount(runs())
    rerender({ b: runs(run(1)) })
    rerender({ b: runs(run(1, 'closed')) })
    expect(result.current).toEqual({})
  })

  it('flashes nothing when the leaders lose their runs and regain them', () => {
    const withRuns = (x: Run[]) => led({ steward: x, foreman: x, inspector: x })
    const { result, rerender } = mount(withRuns([run(1, 'answer')]))
    rerender({ b: withRuns([]) })
    rerender({ b: withRuns([run(1, 'answer')]) })
    expect(result.current).toEqual({})
  })

  it('flashes only the leader whose run newly ended', () => {
    const at = (inspector: Run[]) => led({ steward: [run(1, 'answer')], foreman: [run(1, 'answer')], inspector })
    const { result, rerender } = mount(at([run(1, 'answer')]))
    rerender({ b: at([run(1, 'answer'), run(2, 'answer')]) })
    expect(result.current).toEqual({ reviews: 'ok' })
  })

  it('flashes Patrol when a job ran: green, or red when it is down', () => {
    const jobs = (j: Job) => board({ jobs: [j] })
    const { result, rerender } = mount(jobs(job('a', { ran: 10 })))
    expect(result.current).toEqual({})
    rerender({ b: jobs(job('a', { ran: 20 })) })
    expect(result.current.patrol).toBe('ok')
    act(() => void vi.advanceTimersByTime(2000))
    rerender({ b: jobs(job('a', { ran: 30, state: 'error' })) })
    expect(result.current.patrol).toBe('fail')
  })

  it('draws no flash for what the first board holds, and clears one after 1200 ms', () => {
    const first = { ...foreman([run(1, 'timeout')]), jobs: [job('a', { ran: 10 })] }
    const { result, rerender } = mount(first)
    rerender({ b: { ...first } })
    expect(result.current).toEqual({})
    play(ended(1, 'done'))
    expect(result.current.issues).toBe('ok')
    act(() => void vi.advanceTimersByTime(1199))
    expect(result.current.issues).toBe('ok')
    act(() => void vi.advanceTimersByTime(1))
    expect(result.current).toEqual({})
  })
})
