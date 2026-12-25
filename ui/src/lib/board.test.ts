import { describe, expect, it } from 'vitest'

import { taskSay } from '../features/tasks'
import { testBoard } from '../fixtures/test-board'
import {
  approvalOfAsk,
  approvalsOf,
  askWord,
  awayOf,
  checksOf,
  clockOf,
  featureOff,
  garageAnchor,
  GONE_MS,
  handWhy,
  limitWhy,
  linkState,
  moveOf,
  navTip,
  onUser,
  rolloutChoosing,
  status,
  statusWhy,
  taskState,
  waitingMoves,
  yourMove,
} from './board'

import type { Action } from '../api/tracker'
import type { AccountUsage } from '../api/web'
import type { IssueRow, Move, MRRow, RolloutRow, SessionRow, TaskRow } from './types'

// eslint-disable-next-line @typescript-eslint/consistent-type-assertions
const planner = { name: 'K-1', kind: 'planner' } as unknown as SessionRow

describe('askWord', () => {
  it('reads "asks you" for a task waiting on the user, nothing otherwise', () => {
    expect(askWord({ asks: true })).toBe('asks you')
    expect(askWord({ asks: false })).toBeUndefined()
    expect(askWord({})).toBeUndefined()
  })
})

describe('approvals', () => {
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  const row = (flow: object) => ({ id: 7, flow }) as unknown as IssueRow

  it.each([
    ['not asked', {}],
    ['open', { asked: 1, open: true }],
    ['approved', { asked: 1, answer: 'approve' }],
    ['reworked', { asked: 1, answer: 'rework' }],
    ['wontfix', { asked: 1, answer: 'wontfix' }],
    ['outdated', { asked: 1, answer: 'moved' }],
    ['answered', { asked: 1 }],
  ])('reads %s', (state, over) => {
    const got = approvalsOf(row({ approvals: [{ bind: 'before:code', by: 'guard', ...over }] }))
    expect(got.map(a => a.state)).toEqual([state])
  })

  const options = [
    { key: 'Go', action: 'approve' },
    { key: 'Rework', action: 'reply' },
    { key: 'Drop', action: 'drop' },
  ]
  const groom = (answer?: string) =>
    row({
      approvals: [{ bind: 'after:groom', by: 'user' }],
      groom_ask: { id: 2, step: 1, options, answered: answer ? 6 : undefined, answer_key: answer },
    })

  it.each([
    [undefined, 'open'],
    ['Go', 'approved'],
    ['Rework', 'reworked'],
    ['Drop', 'wontfix'],
    ['-', 'not asked'],
  ])("reads the user's after groom one from the newest groom ask answered %s", (answer, state) => {
    expect(approvalsOf(groom(answer)).map(a => a.state)).toEqual([state])
  })

  it('puts an open one on the user when it is theirs or an agent handed it to them', () => {
    const open = { asked: 1, open: true }
    const got = approvalsOf(
      row({
        approvals: [
          { bind: 'before:plan', by: 'user', ...open },
          { bind: 'before:code', by: 'guard', ...open },
          { bind: 'before:review', by: 'guard', ...open, handed: true },
        ],
      }),
    )
    expect(got.map(a => [a.by, onUser(a)])).toEqual([
      ['user', true],
      ['guard', false],
      ['guard', true],
    ])
  })

  it('orders them as the flow and covers no step until asked', () => {
    const got = approvalsOf(
      row({
        approvals: [
          { bind: 'before:land', by: 'guard' },
          { bind: 'before:review', by: 'guard' },
          { bind: 'after:groom', by: 'user' },
        ],
      }),
    )
    expect(got).toEqual([
      { bind: 'after:groom', by: 'user', state: 'not asked' },
      { bind: 'before:review', by: 'guard', state: 'not asked', step: undefined },
      { bind: 'before:land', by: 'guard', state: 'not asked', step: undefined },
    ])
  })

  it("finds the open approval by its ask, the user's and one an agent handed to them", () => {
    const approvals = [
      { bind: 'before:code', by: 'user', asked: 1, ask: 4, open: true },
      { bind: 'before:review', by: 'guard', asked: 1, ask: 5, open: true },
      { bind: 'before:design', by: 'user', asked: 1, ask: 6, answer: 'approve' },
    ]
    const issues = [row({ approvals })]
    const b = testBoard({ steward: { ...testBoard().steward, issues } })
    expect(approvalOfAsk(b, 7, 4)?.bind).toBe('before:code')
    expect(approvalOfAsk(b, 7, 5)?.by).toBe('guard')
    expect(approvalOfAsk(b, 7, 6)).toBeUndefined()
    expect(approvalOfAsk(null, 7, 4)).toBeUndefined()
  })
})

describe('checksOf and waitingMoves', () => {
  const action = (over: Partial<Action>): Action => ({ id: 1, at: 1, text: 'look', state: 'open', ...over })
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  const row = (actions: Action[]) => ({ id: 7, flow: { actions } }) as unknown as IssueRow

  it('lists the open actions of an agent, not the user’s asks or the closed checks', () => {
    const list = [
      action({ id: 1, agent: 'steward', bind: 'after:land' }),
      action({ id: 2, bind: 'before:code' }),
      action({ id: 3, agent: 'steward', state: 'passed' }),
    ]
    expect(checksOf(row(list)).map(a => a.id)).toEqual([1])
    expect(checksOf(row([]))).toEqual([])
  })

  it('keeps every move but a review question', () => {
    const b = testBoard({
      moves: [
        // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
        { id: 1, kind: 'action', item: 7, item_state: 'working', bind: 'after:land' } as Move,
        // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
        { id: 2, kind: 'question', item: 9, item_kind: 'review' } as Move,
      ],
    })
    expect(waitingMoves(b).map(m => m.id)).toEqual([1])
  })
})

describe('taskState', () => {
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  const task = (x: object) => ({ key: 'K-1', line: 'working: claude reviews', tone: 'work', ...x }) as TaskRow

  it('says stopping first, in the work tone', () => {
    expect(taskState(task({ stopping: 'saving the card' }))).toEqual({
      text: 'stopping · saving the card',
      tone: 'work',
    })
  })

  it('reads the phase, or asks you, otherwise', () => {
    expect(taskState(task({}))).toEqual({ text: 'claude reviews', tone: 'work' })
    expect(taskState(task({ asks: true, you: true, tone: 'you' }))).toEqual({ text: 'asks you', tone: 'you' })
    expect(taskState(task({ you: true, tone: 'you' }))).toEqual({ text: 'claude reviews', tone: 'you' })
  })

  it('has no state for an idle task', () => {
    expect(taskState(task({ line: 'idle', tone: 'idle' }))).toBeNull()
  })
})

describe('stages', () => {
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  const task = (stage: string) => ({ key: 'K-1', stage, line: stage, tone: 'idle' }) as unknown as TaskRow

  it('says Merged in release and done, planner is off without planner otherwise', () => {
    expect(taskSay(task('release'), planner, '')).toMatchObject({ text: 'Merged', tone: 'done' })
    expect(taskSay(task('done'), planner, '')).toMatchObject({ text: 'Merged', tone: 'done' })
    expect(taskSay(task('research'), undefined, '')).toMatchObject({ text: 'Planner is off' })
  })
})

describe('a rollout choosing its checks', () => {
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  const ro = (id: number, status: string) => ({ id, status }) as unknown as RolloutRow

  it('puts a waiting rollout in Your move with the verb Pick checks', () => {
    const waiting: RolloutRow = { ...ro(3, 'choosing'), tone: 'you', service: 'core', env: 'stage', ref: 'v1' }
    const b = testBoard({ rollouts: [waiting, ro(4, 'running')] })
    expect(yourMove(b).ro).toEqual([waiting])
    expect(moveOf(waiting)).toEqual({ verb: 'Pick checks', why: 'core stage v1' })
    expect(rolloutChoosing(waiting)).toBe(true)
  })
})

describe('status', () => {
  it('patrol: a down job is error, offline state is paused, a lost link is error', () => {
    const down = testBoard({
      jobs: [{ name: 'mrs', label: 'MRs', owner: 'patrol', does: [], state: 'error', every: '5m' }],
    })
    expect(status(down, 'patrol')).toBe('error')
    expect(status(testBoard({ state: 'held · manual' }), 'patrol')).toBe('paused')
    expect(status(testBoard(), 'patrol', { connected: false, stale: false })).toBe('error')
    expect(status(testBoard({ state: 'checking' }), 'patrol')).toBe('running')
    expect(status(testBoard({ state: 'stopping' }), 'patrol')).toBe('running')
    expect(status(testBoard(), 'patrol', { connected: true, stale: false })).toBeNull()
    expect(status(testBoard(), 'patrol', { connected: true, stale: true })).toBe('waiting')
    expect(statusWhy(testBoard({ state: 'stopping' }), 'patrol')?.why).toBe('stopping')
    expect(statusWhy(testBoard(), 'patrol', { connected: true, stale: true })?.why).toMatch(/stale/)
  })

  it('patrol: a failed command is error although Your move no longer lists it', () => {
    const failed = testBoard({ commands: [{ cmd: 'restart', state: 'failed', ts: 1 }] })
    expect(statusWhy(failed, 'patrol')?.st).toBe('error')
    expect(Object.keys(yourMove(failed))).not.toContain('failed')
  })

  it('has no status for tasks, reviews or no board', () => {
    expect(status(testBoard(), 'tasks')).toBeNull()
    expect(status(null, 'patrol')).toBeNull()
  })
})

describe('garageAnchor', () => {
  it('takes the id, else kind and what, with no char the hash would encode', () => {
    expect(garageAnchor({ id: 'u1', kind: 'job', what: 'x', why: '', fix: { kind: 'none' } })).toBe('garage-u1')
    expect(garageAnchor({ kind: 'job', what: 'Jira tasks', why: '', fix: { kind: 'none' } })).toBe(
      'garage-job:Jira-tasks',
    )
  })
})

describe('featureOff', () => {
  const feat = (live: boolean, ready: boolean) => testBoard({ features: [{ name: 'issues', live, ready }] })

  it('names what stops the role’s feature', () => {
    expect(featureOff(feat(false, false), 'steward')).toBe('not-live')
    expect(featureOff(feat(true, false), 'steward')).toBe('not-ready')
    expect(featureOff(feat(true, true), 'steward')).toBeUndefined()
    expect(featureOff(testBoard(), 'steward')).toBeUndefined()
  })
})

describe('awayOf', () => {
  const now = 1_700_000_000_000
  const run = (agoMin?: number) => ({
    id: 1,
    area: 'steward',
    kind: 'deep',
    started: 0,
    ended: agoMin === undefined ? undefined : (now - agoMin * 60_000) / 1000,
    output: { result: '', report: '' },
    outcome: {},
  })

  it('is away after 15 idle minutes or with no run', () => {
    expect(awayOf([run(16)], false, now)).toBe(true)
    expect(awayOf([], false, now)).toBe(true)
    expect(awayOf(undefined, false, now)).toBe(true)
  })

  it('is not away while busy, running or recently done', () => {
    expect(awayOf([run(16)], true, now)).toBe(false)
    expect(awayOf([run(16), run()], false, now)).toBe(false)
    expect(awayOf([run(10)], false, now)).toBe(false)
  })
})

describe('linkState', () => {
  const lostAt = 1_000_000

  it('reads up while connected, lost under 30 s, gone from 30 s', () => {
    expect(linkState(true, 0, lostAt, false)).toBe('up')
    expect(linkState(true, lostAt, lostAt + 5 * GONE_MS, false)).toBe('up')
    expect(linkState(false, lostAt, lostAt + GONE_MS - 1, false)).toBe('lost')
    expect(linkState(false, lostAt, lostAt + GONE_MS, false)).toBe('gone')
  })

  it('is never gone during a patrol update', () => {
    expect(linkState(false, lostAt, lostAt + 5 * GONE_MS, true)).toBe('lost')
  })
})

describe('moveOf a part’s MR', () => {
  it('names the failed CI, not the threads the part holds', () => {
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    const m = { name: '!7 p', badge: 'CI failed', threads: 2, approvals: 0, can: {} } as unknown as MRRow
    expect(moveOf(m).verb).toBe('Answer threads')
    expect(moveOf({ ...m, part: { id: 1, step: 'code', asks: false, rebase: false } }).verb).toBe('Fix CI')
  })
})

describe('moveOf a task with planner’s question', () => {
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  const task = (x: object) => ({ key: 'K-1', summary: 's', line: 'question', tone: 'you', ...x }) as TaskRow

  it('answers it, with planner running or not, never starting planner', () => {
    for (const planner of [true, false])
      expect(moveOf(task({ planner: planner, asks: true }))).toEqual({ verb: 'Answer planner', why: 'question' })
  })

  it('never starts planner when no question is open', () => {
    expect(moveOf(task({ planner: false })).verb).toBe('Look')
    expect(moveOf(task({ planner: false, fresh: true, news: ['MR merged'] })).verb).toBe('Read the MR news')
  })
})

describe('the account limit', () => {
  const RESET = 1794323400
  const rejected: AccountUsage = {
    profile: 'work',
    state: 'rejected',
    threshold: 90,
    rejected_until: RESET,
    holder: 'limit-work: work five_hour rejected, resets ' + clockOf(RESET),
    windows: [{ name: 'five_hour', percent: 100, resets_at: RESET, status: 'rejected' }],
  }
  const link = { connected: true, stale: false }

  it('lets work start by hand at the threshold and names the holder once the limit is rejected', () => {
    const near = testBoard({
      features: [{ name: 'tasks', live: true, ready: false, hand: true, holder: 'usage-work' }],
    })
    expect(handWhy(near, 'tasks')).toBeUndefined()

    const down = testBoard({
      features: [{ name: 'tasks', live: false, ready: false, holder: 'limit-work' }],
      accounts: [rejected],
    })
    expect(handWhy(down, 'tasks')).toBe('tasks not live: ' + rejected.holder)
    expect(handWhy(down, 'reviews')).toBeUndefined()
    expect(
      handWhy(testBoard({ features: [{ name: 'tasks', live: false, ready: false, holder: 'internet' }] }), 'tasks'),
    ).toBe('tasks not live: internet')
  })

  it('names the feature and its check, not ready apart from not live', () => {
    const feature = (f: object) => testBoard({ features: [{ name: 'tasks', live: true, ready: false, ...f }] })
    expect(handWhy(feature({ holder: 'usage-work' }), 'tasks')).toBe('tasks not ready: usage-work')
    expect(handWhy(feature({ hand: true, holder: 'usage-work' }), 'tasks')).toBeUndefined()
    expect(handWhy(feature({ asleep: true }), 'tasks')).toBe('tasks asleep')
  })

  it('names the reset time of a rejected account only', () => {
    const b = testBoard({
      accounts: [rejected, { ...rejected, profile: 'patrol', state: 'ok', rejected_until: undefined }],
    })
    expect(limitWhy(b, 'work')).toBe(`work account hits its usage limit until ${clockOf(RESET)}`)
    expect(limitWhy(b, 'patrol')).toBeUndefined()
    expect(limitWhy(b, undefined)).toBeUndefined()
  })

  it('puts the reset time on the off line of the patrol tip', () => {
    const b = testBoard({
      features: [{ name: 'tasks', live: false, ready: false, holder: 'limit-work' }],
      accounts: [rejected],
    })
    expect(navTip(b, 'patrol', 'Patrol', link)).toContain('Off: tasks')
  })
})
