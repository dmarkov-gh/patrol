import { describe, expect, it } from 'vitest'

import { agentName } from '../../sdk'
import { summed, TEST_NICKS, testBoard } from '../../sdk/testing'
import { doingOf, goesOn, moodOf, outsideOf, runningOf, slotsOf, stateOf, worktreeChatBlock } from './hero'

import type { IssueRow, SessionRow, Step } from '../../sdk'
import type { Comment } from '../../sdk/testing'

const c = testBoard().steward
const NICK = TEST_NICKS.steward

const row = (id: number, over: Partial<IssueRow> = {}): IssueRow => ({
  id,
  category: 'bug',
  text: 'T' + id,
  source: 'user',
  age: '1h',
  at: id,
  state: 'new',
  ...over,
})

const held = (id: number, over: Partial<IssueRow> = {}, comments: Comment[] = []): IssueRow => {
  const base = row(id, over)
  return {
    ...base,
    flow: {
      id,
      created: 1,
      updated: 1,
      kind: 'issue',
      category: 'bug',
      origin: 'user',
      title: 'T',
      state: 'new',
      waiting: {},
      shape: { plan: false, review: 'none', rounds: 1, design: 'none', land: 'auto' },
      files: [],
      attempt: 1,
      held: 'stuck: why',
      comments,
    },
  }
}

const steward = (id: number): Comment => ({ id, item: 1, at: id, author: 'steward', body: 'b' })

describe('the hero act line', () => {
  it('lists a held issue the steward settles as decides, outside waits for you', () => {
    const i = held(5)
    const d = doingOf([], [], [], c, [i], NICK)
    expect(d.text).toBe(NICK + ' decides #5')
    expect(d.tone).toBeUndefined()
  })

  it('lists a held issue with a steward comment under answer only', () => {
    const i = held(5, {}, [steward(1)])
    const d = doingOf([], [], [], c, [i], NICK)
    expect(d.text).toBe('waits for you · answer #5')
    expect(d.tone).toBe('you')
  })

  it('lists a held asking issue once, under answer', () => {
    const i = held(5, { state: 'asking' })
    const d = doingOf([], [i], [], c, [i], NICK)
    expect(d.text).toBe('waits for you · answer #5')
    expect(d.tone).toBe('you')
  })

  it('lists a held issue with move user under answer, not apply', () => {
    const i = held(5, { move: 'user' })
    const d = doingOf([], [i], [], c, [i], NICK)
    expect(d.text).toBe('waits for you · answer #5')
  })

  it('puts decides, answer and apply in their own groups', () => {
    const a = held(1)
    const b = held(2, { state: 'asking' })
    const p = row(3, { move: 'user' })
    const d = doingOf([], [b, p], [], c, [a, b], NICK)
    expect(d.text).toBe(NICK + ' decides #1 · waits for you · answer #2 · apply #3')
    expect(d.tone).toBe('you')
  })

  it('reads the rest line with no tone when nothing is stuck or waiting', () => {
    const d = doingOf([], [], [], c, [], NICK)
    expect(d.text).toBe('nothing in hand')
    expect(d.tone).toBeUndefined()
  })
})

describe('the say sub', () => {
  const waiting = held(1, { state: 'working' })
  waiting.flow = waiting.flow && { ...waiting.flow, slot_wait: true }
  const limited = (slots: number, issues: IssueRow[]) => ({ ...c, slots, busy: 1, issues })

  it('says the slots, the issues in work, those waiting for a slot and those waiting for you', () => {
    const s = { ...limited(2, [waiting, row(2)]), in_work: 3 }
    expect(slotsOf(s)).toBe('1/2 slots · 3 in work · 1 waiting for one')
    expect(slotsOf(s, [row(3), row(4)])).toBe('1/2 slots · 3 in work · 1 waiting for one · 2 wait for you')
    expect(slotsOf(s, [row(3)], false)).toBe('1/2 slots · 3 in work · 1 waiting for one')
  })

  it('says only the in-work count without a slot count', () => {
    expect(slotsOf({ ...limited(0, []), in_work: 2 })).toBe('2 in work')
    expect(slotsOf(limited(0, []))).toBe('0 in work')
  })
})

describe('the issues outside the slots', () => {
  const step = (name: string, ended?: number): Step => ({
    id: 1,
    item: 1,
    attempt: 1,
    step: name,
    round: 1,
    role: 'coder',
    started: 1,
    ended,
    output: {},
  })
  const flowOf = (steps: Step[]) => {
    const flow = held(1).flow
    return flow && summed({ ...flow, held: undefined, steps })
  }
  const issue = (id: number, over: Partial<IssueRow> = {}) => ({ ...row(id, over), flow: flowOf([step('lead')]) })

  it('lists a grooming issue and a landing one, each with what it does', () => {
    const landing = row(2, { state: 'working', stage: 'land' })
    const out = outsideOf([issue(1, { grooming: true }), landing], [])
    expect(out.map(o => [o.id, o.note])).toEqual([
      ['#1', 'groom'],
      ['#2', 'land'],
    ])
  })

  it('lists every issue of a running triage batch', () => {
    const own = { ...row(1, { grooming: true }), flow: flowOf([step('triage')]) }
    const done = row(4, { state: 'done' })
    const out = outsideOf([own, row(2), row(3), done, row(5)], [], [2, 3, 4])
    expect(out.map(o => [o.id, o.note])).toEqual([
      ['#1', 'triage'],
      ['#2', 'triage'],
      ['#3', 'triage'],
    ])
    expect(out.slice(1).map(o => o.tone)).toEqual(['work', 'work'])
  })

  it('leaves out a holder, also one between two steps, and an issue with nothing running', () => {
    const between = { ...row(3, { state: 'working' }), flow: flowOf([step('code', 5)]) }
    const holder = issue(4, { state: 'working' })
    expect(outsideOf([between, holder, row(5)], ['3', '4'])).toEqual([])
  })
})

describe('the paused filter', () => {
  const issue = (over: Partial<IssueRow>, flow: { held?: string; frozen?: string }, ended?: number): IssueRow => {
    const base = held(1, over)
    const step: Step = {
      id: 1,
      item: 1,
      attempt: 1,
      step: 'code',
      round: 1,
      role: 'coder',
      started: 1,
      ended,
      output: {},
    }
    return { ...base, flow: base.flow && summed({ ...base.flow, held: undefined, ...flow, steps: [step] }) }
  }
  const working: Partial<IssueRow> = { state: 'working' }

  it('drops a frozen, held or asking issue without an unended step', () => {
    expect(goesOn(issue(working, { frozen: 'land' }, 5))).toBe(false)
    expect(goesOn(issue(working, { held: 'stuck: why' }, 5))).toBe(false)
    expect(goesOn(issue({ state: 'asking', stage: 'code' }, {}, 5))).toBe(false)
  })

  it('keeps a running step, and a working issue neither frozen nor held', () => {
    expect(goesOn(issue(working, { frozen: 'land' }))).toBe(true)
    expect(goesOn(issue({ state: 'asking' }, { held: 'stuck: why' }))).toBe(true)
    expect(goesOn(issue(working, {}, 5))).toBe(true)
  })
})

describe('the state word and pose', () => {
  const b = testBoard()
  const running = testBoard({ steward: { running: true } })

  it('reads asks you in tone you when a held issue asked and nothing else waits', () => {
    expect(stateOf(b, [], [], c, true)).toEqual({ state: 'asks you', tone: 'you' })
  })

  it('reads idle without the ask', () => {
    expect(stateOf(b, [], [], c, false)).toEqual({ state: 'idle', tone: 'idle' })
  })

  it('reads working from the leader card, not from a running steward session', () => {
    expect(stateOf(running, [], [], running.steward, false)).toEqual({ state: 'working', tone: 'work' })
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    const session = { name: 'area:steward:1', state: 'running' } as SessionRow
    const sessionOnly = testBoard({ sessions: [session] })
    expect(stateOf(sessionOnly, [], [], sessionOnly.steward, false)).toEqual({ state: 'idle', tone: 'idle' })
  })

  it('keeps working above the ask', () => {
    expect(stateOf(running, [], [], running.steward, true).state).toBe('working')
    expect(stateOf(b, [], [row(1, { state: 'working' })], c, true).state).toBe('working')
  })

  it('reads asks you and poses asks for a held issue in state working', () => {
    const i = held(1, { state: 'working' }, [steward(1)])
    const moving = runningOf([i])
    expect(moving).toEqual([])
    expect(stateOf(b, [], moving, c, true)).toEqual({ state: 'asks you', tone: 'you' })
    expect(moodOf(false, c, [], moving.length > 0, true)).toBe('asks')
  })

  it('rests under a held intake and does not work otherwise with nothing running', () => {
    const paused = testBoard({ steward: { held: true } }).steward
    const stepless = runningOf([row(1, { state: 'working' })])
    expect(stateOf(b, [], stepless, paused, false)).toEqual({ state: 'resting', tone: 'idle' })
    expect(stateOf(b, [], stepless, c, false).state).toBe('idle')
  })

  it('finishes under a held intake while a groom step or a landing runs', () => {
    const paused = testBoard({ steward: { held: true } }).steward
    const flow = held(1).flow
    const step: Step = { id: 1, item: 1, attempt: 1, step: 'groom', round: 1, role: 'lead', started: 1, output: {} }
    const grooming = { ...row(1), flow: flow && summed({ ...flow, steps: [step] }) }
    const landing = row(2, { state: 'working', stage: 'land' })
    for (const i of [grooming, landing]) expect(stateOf(b, [], runningOf([i]), paused, false).state).toBe('finishing')
    expect(runningOf([{ ...landing, move: 'user' }])).toEqual([])
  })

  it('names a working issue with nothing running as waiting', () => {
    expect(doingOf([row(4, { state: 'working' })], [], [], c, [], NICK).text).toBe('waits #4')
  })

  it('poses asks when asked, idle without', () => {
    expect(moodOf(false, c, [], false, true)).toBe('asks')
    expect(moodOf(false, c, [], false, false)).toBe('idle')
  })

  it('keeps the held intake idle and busy above the ask', () => {
    const paused = testBoard({ steward: { held: true } }).steward
    expect(moodOf(false, paused, [], false, true)).toBe('idle')
    expect(moodOf(false, c, [], true, true)).toBe('busy')
  })

  it('poses asks for a held asking issue and waits for a plain apply issue', () => {
    expect(moodOf(false, c, [held(1, { state: 'asking' })], false, false)).toBe('asks')
    expect(moodOf(false, c, [row(2, { move: 'user' })], false, false)).toBe('waits')
  })
})

describe('the worktree chat launch', () => {
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  const session = (name: string) => ({ name, state: 'running' }) as SessionRow

  it('is inert with the reason while the coder’s chat is open', () => {
    expect(worktreeChatBlock(testBoard({ sessions: [session('chat-agent-coder')] }))).toBe(
      `The chat with ${agentName('coder')} is open · close it first`,
    )
  })

  it('opens beside another agent’s chat or none', () => {
    expect(worktreeChatBlock(testBoard({ sessions: [session('chat-agent-designer')] }))).toBeUndefined()
    expect(worktreeChatBlock(testBoard())).toBeUndefined()
  })
})
