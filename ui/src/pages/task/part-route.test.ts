import { describe, expect, it } from 'vitest'

import { askAction, doerStep, doerTone, partNow, partStep, waitSay, waitsForYou } from './part-route'

import type { MRRow } from '../../api/web'
import type { ItemView, Step } from '../../lib/cards'

const step = (result?: string): Step => ({
  id: 1,
  item: 1,
  attempt: 1,
  step: 'review',
  round: 1,
  role: 'reviewer',
  started: 100,
  output: {},
  result,
})

const open = (steps: Step[]): ItemView =>
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  ({ id: 1, state: 'working', attempt: 1, waiting: {}, route: [], steps }) as unknown as ItemView

describe('doerStep', () => {
  it('keeps a step that just failed, blocked or was lost on an open part for a moment', () => {
    for (const result of ['failed', 'blocked', 'lost']) {
      const failed = { ...step(result), ended: 200 }
      expect(doerStep(open([failed]), 200_500)?.result, result).toBe(result)
      expect(doerStep(open([failed]), 210_000), result).toBeUndefined()
    }
    expect(doerStep(open([{ ...step('ok'), ended: 200 }]), 200_500)).toBeUndefined()
  })
})

describe('waitSay', () => {
  const at = (state: string, current: string) =>
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    ({ id: 1, state, attempt: 1, waiting: {}, route: [{ step: current, status: 'current' }] }) as unknown as ItemView

  it('says the wait of a part at team review or the merge, and nothing else', () => {
    expect(waitSay(at('working', 'team-review'))).toBe('Waits for team review')
    expect(waitSay(at('working', 'merged'))).toBe('Waits for the merge')
    expect(waitSay(at('working', 'ci'))).toBeUndefined()
    expect(waitSay(at('done', 'team-review'))).toBeUndefined()
  })
})

describe('partStep', () => {
  const merging = { ...open([]), mr: 'u', route: [{ step: 'merged', status: 'current' }] }
  const rows = (blocked?: string) => [{ url: 'u', blocked }] as unknown as MRRow[] // eslint-disable-line @typescript-eslint/consistent-type-assertions

  it('names at the merged step what keeps the MR from merging, else the wait', () => {
    expect(partStep(merging, rows('no approval'))).toBe('no approval')
    expect(waitSay(merging, rows('no approval'))).toBe('Waits for the merge · no approval')
    expect(partStep(merging, rows())).toBe('awaits merge')
    expect(partStep(merging)).toBe('awaits merge')
  })

  it('names at team review a lost approval', () => {
    const reviewing = { ...merging, route: [{ step: 'team-review', status: 'current' }] }
    const reset = [{ url: 'u', approval_reset: true }] as unknown as MRRow[] // eslint-disable-line @typescript-eslint/consistent-type-assertions
    expect(partStep(reviewing, reset)).toBe('approval reset')
    expect(waitSay(reviewing, reset)).toBe('Waits for team review · approval reset')
    expect(partStep(reviewing, rows('approval reset'))).toBe('team-review')
    expect(waitSay(reviewing, rows('approval reset'))).toBe('Waits for team review')
  })
})

describe('a deferred part', () => {
  it('is not the user’s move and reads deferred with its ref', () => {
    const part: ItemView = { ...open([]), name: 'api', state: 'waiting', waiting: { reason: 'deferred', ref: '#7' } }
    expect(waitsForYou(part)).toBe(false)
    expect(askAction(part)).toBe('')
    expect(partNow(part)).toBe('api deferred · #7')
    expect(partNow({ ...part, waiting: { reason: 'deferred' } })).toBe('api deferred until Resume')
  })
})

describe('doerTone', () => {
  it('fails a failed, blocked or lost step, cheers a merged or approved one, else works', () => {
    for (const r of ['failed', 'blocked', 'lost']) expect(doerTone(step(r)), r).toBe('fail')
    for (const r of ['merged', 'approved']) expect(doerTone(step(r)), r).toBe('done')
    for (const r of [undefined, '', 'ok', 'threads']) expect(doerTone(step(r)), String(r)).toBe('work')
  })
})
