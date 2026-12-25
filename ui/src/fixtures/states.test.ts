import { describe, expect, it } from 'vitest'

import { leaderTip } from '../lib/board'
import { withState } from './states'
import { testBoard } from './test-board'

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

  it('unreachable holds tasks and reviews by work-net and marks its check down', () => {
    const b = withState('unreachable', board())
    expect(b.features?.map(f => [f.name, f.live, f.holder])).toEqual([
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
    expect(withState('mac-error', locked).awake).toMatchObject({ mode: 'display', error: 'ioreg: signal: killed' })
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
    ['deputy-trial', { level: '', trial: true, left: [{ item: 1 }] }],
    ['deputy-off', { level: 'off', trial: undefined, left: undefined }],
    ['deputy-3', { level: '3', trial: undefined, left: [{ item: 1 }] }],
    ['deputy-empty', { level: '2', levels: [{ level: '1', measured: undefined }], today_tokens: 0 }],
  ])('%s turns the deputy', (state, want) => {
    const deputy = {
      level: '2',
      levels: [{ level: '1', does: 'x', tokens: 5, measured: true }],
      left: [{ id: 1, item: 1, title: 'T', act: 'answer', why: 'w', at: 1 }],
      today_tokens: 7,
    }
    expect(withState(state, testBoard({ deputy })).deputy).toMatchObject(want)
  })

  it('keeps the same board for an unknown state', () => {
    const b = board()
    expect(withState('nope', b)).toBe(b)
  })
})
