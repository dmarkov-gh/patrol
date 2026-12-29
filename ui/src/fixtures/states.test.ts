import { describe, expect, it } from 'vitest'

import { leaderTip } from '../lib/board'
import { toIssueRow } from '../lib/cards'
import { withState } from './states'
import { testArea, testBoard } from './test-board'

import type { FeatureRow } from '../api/web'
import type { Board, IssueRow } from '../lib/types'

const issue = (id: number, state: IssueRow['state']): IssueRow => ({
  id,
  category: 'bug',
  text: 'T' + id,
  source: 'user',
  age: '1m',
  at: 1,
  state,
})

const board = () =>
  testBoard({
    power: { units: [] },
    features: [
      { name: 'tasks', live: true, ready: true },
      { name: 'reviews', live: true, ready: true },
      { name: 'os', live: true, ready: true },
    ],
    checks: [
      { name: 'work-net', type: 'tcp', state: 'up' },
      { name: 'unlocked', type: 'os', state: 'up' },
    ],
    steward: { issues: [issue(1, 'working'), issue(2, 'open'), issue(3, 'done')] },
  })

describe('withState', () => {
  it('held sets the steward held', () => {
    expect(withState('held', board()).steward.held).toBe(true)
  })

  it('docker-blank drops power', () => {
    expect(withState('docker-blank', board()).power).toBeUndefined()
  })

  it('unreachable holds the features that need work-net and marks its check down', () => {
    const features = ['gitlab', 'rollouts', 'tasks', 'reviews', 'os'].map(name => ({ name, live: true, ready: true }))
    const b = withState('unreachable', { ...board(), features })
    expect(b.features?.map(f => [f.name, f.live, f.holder])).toEqual([
      ['gitlab', false, 'work-net'],
      ['rollouts', false, 'work-net'],
      ['tasks', false, 'work-net'],
      ['reviews', false, 'work-net'],
      ['os', true, undefined],
    ])
    expect(b.checks?.map(c => [c.name, c.state])).toEqual([
      ['work-net', 'down'],
      ['unlocked', 'up'],
    ])
  })

  it('mac-off unlocks the Mac with no mode, mac-error adds a read error', () => {
    const locked = { ...board(), awake: { mode: 'display', until: 9, locked: true, display_off: true } }
    expect(withState('mac-off', locked).awake).toMatchObject({ locked: false, display_off: false, mode: undefined })
    const free = withState('mac-free', { ...locked, awake: { ...locked.awake, holders: [], error: 'x' } }).awake
    expect(free).toMatchObject({ mode: undefined, holders: undefined, error: undefined })
    const kinds = withState('mac-screen', locked).awake?.holders?.flatMap(h => h.kinds)
    expect(kinds).toEqual(['PreventUserIdleDisplaySleep'])
    expect(withState('mac-failed', locked).awake).toMatchObject({ holders: undefined, error: 'pmset: signal: killed' })
    expect(withState('mac-unread', locked).awake).toBeUndefined()
    const holder = (pid: number, cause: string) => ({ pid, cause, process: 'caffeinate', kinds: [] })
    const held = [holder(1, 'patrol'), holder(2, 'mode'), holder(3, '')]
    const runs = withState('mac-runs', { ...locked, awake: { ...locked.awake, holders: held } }).awake
    expect(runs).toMatchObject({ low_power: true, mode: undefined, until: undefined, holders: [holder(1, 'patrol')] })
    expect(withState('mac-error', locked).awake).toMatchObject({ mode: 'display', error: 'ioreg: signal: killed' })
  })

  it('gives the heroes the word of the Mac that fits each mac state', () => {
    const [cmux, mode] = ['cmux', 'mode'].map(cause => ({ process: 'p', cause }))
    const said = (state: string) =>
      withState(state, { ...board(), mac: { battery: { percent: 12 }, holders: [cmux, mode] } }).mac
    expect(said('mac-off')).toEqual({ battery: { percent: 12 }, holders: [cmux] })
    expect(said('mac-unread')).toBeUndefined()
    expect(said('calm')).toBeUndefined()
    expect(said('mac-runs')).toEqual({ low_power: true, sleep: 'runs' })
    expect(said('mac-free')).toEqual({ low_power: true, sleep: 'may' })
    for (const state of ['mac-screen', 'mac-failed']) expect(said(state)).toEqual({ low_power: true })
    expect(said('mac-battery')).toEqual({ battery: { percent: 18, left: 25 } })
    expect(said('mac-alone')?.holders?.map(h => h.cause)).toEqual(['cmux'])
  })

  it('docker-failed shows docker and kind units with both features not ready', () => {
    const b = withState('docker-failed', board())
    expect(b.power?.units.map(u => u.name)).toEqual(['docker', 'kind'])
    expect(b.features?.filter(f => f.name === 'docker' || f.name === 'kind').map(f => [f.name, f.ready])).toEqual([
      ['docker', false],
      ['kind', false],
    ])
  })

  it('calm empties causes, errors and running work and idles every leader', () => {
    const busy = testBoard({
      causes: [{ id: 'c', kind: 'problem', what: 'w', why: 'y', fix: { kind: 'none' } }],
      commands: [{ cmd: 'refresh', target: 'x', state: 'failed' }],
      jobs: [{ name: 'items', label: 'Items', owner: 'patrol', does: [], state: 'running', every: '1m' }],
      leaders: [{ role: 'steward', name: 's', intake: true, slots: 1, used: 1, busy: 1, cards: [], running: true }],
    })
    const b = withState('calm', busy)
    expect([b.causes, b.errors, b.commands]).toEqual([[], [], []])
    expect(b.jobs.map(j => j.state)).toEqual(['ok'])
    expect(b.leaders?.map(l => [l.busy, l.running])).toEqual([[0, false]])
  })

  it('crowd fills the spots and the crew past six, quiet empties both', () => {
    const jobs: Board['jobs'] = [{ name: 'items', label: 'Items', owner: 'patrol', does: [], state: 'ok', every: '1m' }]
    const count = (b: Board) => ({
      spots: [
        b.jobs.filter(j => j.state === 'running'),
        b.commands,
        b.devkubes,
        b.deliveries,
        b.power?.units,
        b.talk,
        b.mrevents,
        b.changes,
      ].filter(rows => rows?.length).length,
      crew: b.sessions.filter(s => s.state === 'running').length,
    })
    const crowd = withState('crowd', testBoard({ jobs }))
    expect(count(crowd).spots).toBeGreaterThan(6)
    expect(count(crowd).crew).toBeGreaterThan(6)
    expect([crowd.deliveries?.some(d => d.stuck), crowd.talk?.[0].denied]).toEqual([true, true])
    expect(count(withState('quiet', crowd))).toEqual({ spots: 0, crew: 0 })
  })

  it('capped holds more than 99 causes and failed commands', () => {
    const b = withState('capped', board())
    expect(b.causes?.length).toBeGreaterThan(99)
    expect(b.commands.filter(c => c.state === 'failed').length).toBeGreaterThan(99)
  })

  it('internet holds every leader feature by internet', () => {
    const b = withState(
      'internet',
      testBoard({ features: ['issues', 'tasks', 'reviews', 'os'].map(name => ({ name, live: true, ready: true })) }),
    )
    expect(b.features?.map(f => [f.name, f.holder])).toEqual([
      ['issues', 'internet'],
      ['tasks', 'internet'],
      ['reviews', 'internet'],
      ['os', undefined],
    ])
  })

  it('intake-off turns the inspector’s intake off with reviews live, so the header says intake paused', () => {
    const leader = (role: string) => ({ role, name: role, intake: true, slots: 1, used: 0, busy: 0, cards: [] })
    const reviews: FeatureRow = { name: 'reviews', live: false, ready: false, holder: 'gitlab' }
    const b = withState(
      'intake-off',
      testBoard({ leaders: [leader('steward'), leader('inspector')], features: [reviews] }),
    )
    expect(b.leaders?.map(l => [l.role, l.intake])).toEqual([
      ['steward', true],
      ['inspector', false],
    ])
    expect(leaderTip(b, 'inspector')).toBe('intake paused')
  })

  it('alone turns working issues open', () => {
    expect(withState('alone', board()).steward.issues.map(i => i.state)).toEqual(['open', 'open', 'done'])
  })

  it.each([
    ['deputy-unset', { level: '' }],
    ['deputy-off', { level: 'off' }],
    ['deputy-3', { level: '3' }],
    ['deputy-empty', { level: '2', levels: [{ level: '1', measured: undefined }], today_tokens: 0 }],
    ['summary-writing', { summaries: [{ writing: true }, { id: 1, read: true }], summary_off: 'one is being written' }],
    ['summary-ready', { summaries: [{ id: 1, read: true }], summary_off: undefined }],
  ])('%s turns the deputy', (state, want) => {
    const deputy = {
      summaries: [{ id: 1, since: 1, until: 2, cause: 'return', at: 2 }],
      summary_off: 'nothing new since the last one',
      level: '2',
      levels: [{ level: '1', does: 'x', tokens: 5, measured: true }],
      today_tokens: 7,
    }
    expect(withState(state, testBoard({ deputy })).deputy).toMatchObject(want)
  })

  it.each([
    ['deputy-check-counted', {}, []],
    ['deputy-check-waiting', { waiting: 3 }, ['waits', 'waits', 'waits']],
    ['deputy-check-lost', { checked: 1, lost: 2 }, ['told', 'waits', 'waits']],
    ['deputy-check-widened', { checked: 3, widened: 1 }, ['widened', 'told', 'told']],
  ])('%s turns the recheck', (state, want, told) => {
    const rows = [4, 5, 6].map(item => ({ item, title: 'T', answer: 'Land', answered: 5, right: true }))
    const recheck = { counted: 3, of: 10, checked: 3, rows }
    const deputy = { level: '2', levels: [], today_tokens: 0, recheck }
    const got = withState(state, testBoard({ deputy })).deputy?.recheck
    const { checked, waiting, lost, widened } = got ?? {}
    expect({ checked, waiting, lost, widened }).toEqual(want)
    const said = (got?.rows ?? []).map(r => (r.widened && 'widened') || (r.answered ? 'told' : 'waits'))
    expect(said).toEqual(told)
  })

  it('deputy-due restarts a countdown that ran out and touches no other issue', () => {
    const past = Date.now() / 1000 - 600
    const due = toIssueRow({
      id: 4,
      created: 1,
      updated: 1,
      kind: 'issue',
      category: 'bug',
      origin: 'user',
      title: 'T',
      state: 'asking',
      waiting: {},
      shape: { plan: false, review: 'none', rounds: 1, design: 'none', land: 'auto' },
      files: [],
      attempt: 1,
      ask: { id: 13, item: 4, at: past, question: 'Land?', options: [] },
      judge_due: past + 60,
    })
    const b = board()
    const [got, other] = withState('deputy-due', { ...b, steward: { ...b.steward, issues: [due, issue(5, 'open')] } })
      .steward.issues
    expect(got.flow?.judge_due).toBeGreaterThan(Date.now() / 1000)
    expect(got.flow?.judge_due).toBe((got.ask?.at ?? 0) + 60)
    expect(got.flow?.ask).toEqual(got.ask)
    expect(other).toEqual(issue(5, 'open'))
  })

  it.each([
    ['hunt-queued', { open: { state: 'queued', run: undefined }, checked: [{}], unchecked: [{}] }],
    ['hunt-failed', { open: undefined, last: [{ state: 'failed' }, { state: 'done' }] }],
    ['hunt-first', { last: [], checked: [], unchecked: [{ hunt: undefined }, {}] }],
    ['hunt-all', { open: undefined, last: [{ state: 'done' }], checked: [{ read: 3 }, { read: 2 }], unchecked: [] }],
  ])('%s turns the bug hunt', (state, want) => {
    const run = { id: 1, packages: ['a'], lines: 9, head: 'abc', at: 1, run: 7 }
    const done = { ...run, state: 'done' }
    const hunt = {
      limit: 9,
      next: 5,
      open: { ...run, state: 'running' },
      last: [{ ...run, state: 'failed' }, done],
      checked: [{ name: 'a', files: 3, lines: 9, read: 1, hunt: done }],
      unchecked: [{ name: 'b', files: 2, lines: 4, read: 0 }],
    }
    expect(withState(state, testBoard({ hunt })).hunt).toMatchObject(want)
  })

  it('classes-empty leaves the agents with no finding class, classes-rare with those under three issues', () => {
    const rare = { id: 2, key: 'narrow-first', kind: 'rule', state: 'counted' as const, issues: 2 }
    const classes = [{ id: 1, key: 'one-row', kind: 'rule', state: 'counted' as const, issues: 3 }, rare]
    const b = testBoard({ areas: [testArea('supervisor', { classes }), testArea('guard')] })
    expect(withState('classes-empty', b).areas?.map(c => c.classes)).toEqual([undefined, undefined])
    expect(withState('classes-rare', b).areas?.map(c => c.classes)).toEqual([[rare], undefined])
  })

  it('keeps the same board for an unknown state', () => {
    const b = board()
    expect(withState('nope', b)).toBe(b)
  })
})
