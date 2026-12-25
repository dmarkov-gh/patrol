import { describe, expect, it } from 'vitest'

import {
  answerConfirm,
  commentCount,
  hasCost,
  RETRY_STEPS,
  retryStep,
  stepActs,
  taskStats,
  toIssueRow,
  totalsBrief,
  totalsOf,
  totalsRows,
  withNote,
  type Ask,
  type ItemView,
  type Stats,
  type Step,
  type StepAct,
} from './cards'
import { setRegistry } from './registry'
import { summed } from '../pages/kit/fixtures'

const card = (over: Partial<ItemView>): ItemView =>
  summed({
    id: 7,
    created: 1000,
    updated: 1000,
    kind: 'issue',
    category: 'friction',
    origin: 'user',
    title: 'line one',
    state: 'new',
    waiting: {},
    shape: { plan: false, review: '', rounds: 0, design: '', land: '' },
    files: [],
    attempt: 0,
    ...over,
  })

describe('toIssueRow landed state', () => {
  it('keeps landed as the row state', () => {
    expect(toIssueRow(card({ state: 'landed' }), 2000).state).toBe('landed')
  })
})

describe('answerConfirm of a review', () => {
  it.each([
    ['post', { n: 1, mr: '!41' }, 'Post 1 comment to !41?'],
    ['post', { mr: '!41' }, 'Post the findings to !41?'],
    ['approve', { mr: '!41', blockers: 0 }, 'Approve !41?'],
    ['approve', { mr: '!41', blockers: 2 }, 'Approve !41 with 2 blockers open?'],
    ['need-work', { mr: '!41', blockers: 2 }, 'Request changes on !41?'],
    ['retry', { mr: '!41' }, 'Run Post again? It posts the comments to !41.'],
    ['reply', { mr: '!41' }, undefined],
  ])('asks before %s with %o on a desk alone', (action, desk, want) => {
    expect(answerConfirm('review', action, { key: '', ...desk })).toBe(want)
    expect(answerConfirm('review', action)).toBeUndefined()
  })
})

describe('commentCount', () => {
  it('reads the banter rows the card counts, the filed row alone without a count', () => {
    expect(commentCount(toIssueRow(card({ state: 'done', lean: true, banter: 7 }), 2000))).toBe(7)
    expect(commentCount(toIssueRow(card({}), 2000))).toBe(1)
  })
})

describe('toIssueRow stage', () => {
  setRegistry({
    roles: [],
    steps: [
      { key: 'design', stage: 'design', role: 'designer' },
      { key: 'code', stage: 'code', role: 'coder' },
      { key: 'review', stage: 'review', role: 'reviewer' },
    ],
    stages: ['code', 'review', 'design', 'land'],
    routes: [],
    moved: {},
  })
  const step = (name: string, started: number): Step => ({
    id: started,
    item: 7,
    attempt: 1,
    step: name,
    round: 1,
    role: 'x',
    started,
    output: {},
  })
  const land: Ask = {
    id: 1,
    item: 7,
    at: 150,
    question: 'Land?',
    options: [{ key: 'a', label: 'Land', action: 'land' }],
    answered: 200,
    answer_key: 'a',
  }

  it('keeps the last step before a Land answer', () => {
    const row = toIssueRow(card({ attempt: 1, state: 'working', steps: [step('design', 100)] }), 2000)
    expect(row.stage).toBe('design')
  })

  it('shows land once the Land ask is answered', () => {
    const row = toIssueRow(card({ attempt: 1, state: 'working', steps: [step('design', 100)], asks: [land] }), 2000)
    expect(row.stage).toBe('land')
  })

  it('gives a later step its own stage back', () => {
    const steps = [step('design', 100), step('code', 300)]
    const row = toIssueRow(card({ attempt: 1, state: 'working', steps, asks: [land] }), 2000)
    expect(row.stage).toBe('code')
  })

  it('shows land while a land move is set, after any step', () => {
    const working = card({ attempt: 1, state: 'working', steps: [step('code', 100)], move: 'committing' })
    expect(toIssueRow(working, 2000).stage).toBe('land')
  })

  it('shows the step waiting for a slot over an answered Land and a leftover land move', () => {
    const base = { attempt: 1, state: 'working' as const, steps: [step('design', 100)], asks: [land] }
    expect(toIssueRow(card({ ...base, next_step: 'review' }), 2000).stage).toBe('review')
    expect(toIssueRow(card({ ...base }), 2000).stage).toBe('land')
    expect(toIssueRow(card({ ...base, next_step: 'review', move: 'rebasing onto main' }), 2000).stage).toBe('review')
  })

  it('puts an open land ask on land, below a waiting step and above the last step', () => {
    const open: Ask = { ...land, answered: undefined, answer_key: undefined }
    const base = { attempt: 1, state: 'asking' as const, steps: [step('code', 100)] }
    expect(toIssueRow(card({ ...base, asks: [open] }), 2000).stage).toBe('land')
    expect(toIssueRow(card({ ...base, asks: [open], next_step: 'review' }), 2000).stage).toBe('review')
    const cap: Ask = { ...open, options: [{ key: 's', label: 'Skip to Land', action: 'accept' }] }
    expect(toIssueRow(card({ ...base, asks: [cap] }), 2000).stage).toBe('code')
  })

  it('moves past the passed review while the preview before design builds', () => {
    const steps = [{ ...step('review', 100), ended: 150, result: 'clean' }]
    const row = toIssueRow(card({ attempt: 1, state: 'working', steps, trail: steps, preparing: 'design' }), 2000)
    expect(row.stage).toBe('design')
  })

  it('keeps the step stage when the land move is empty', () => {
    const working = card({ attempt: 1, state: 'working', steps: [step('code', 100)], move: '' })
    expect(toIssueRow(working, 2000).stage).toBe('code')
  })
})

const statsOf = (over: Partial<Stats>): Stats => ({
  attempts: 1,
  stages: {},
  rounds: 0,
  findings: {},
  changes: 0,
  states: {},
  asked: 0,
  wait: 0,
  tokens: 0,
  minutes: 0,
  roles: {},
  models: {},
  experts: {},
  ...over,
})

describe('taskStats', () => {
  it('sums the parts, adds planner and merges the experts', () => {
    const a = card({
      stats: statsOf({
        tokens: 100_000,
        minutes: 10,
        rounds: 3,
        asked: 1,
        wait: 60,
        experts: { sage: { steps: 1, tokens: 9, minutes: 1 } },
      }),
    })
    const b = card({
      stats: statsOf({
        tokens: 50_000,
        minutes: 5,
        rounds: 2,
        asked: 1,
        wait: 30,
        asks: [{ id: 2, at: 900, wait: 0, open: true }],
      }),
    })
    const total = taskStats(
      [a, b],
      { steps: 2, tokens: 20_000, minutes: 4 },
      { sage: { steps: 2, tokens: 5, minutes: 2 }, lead: { steps: 1, tokens: 1, minutes: 1 } },
    )
    expect(totalsOf(total, 1000)).toEqual([
      '170k tokens',
      '19 min',
      '7 rounds',
      '2 asks · waited 3m',
      '3 sage',
      '1 lead',
    ])
  })

  it('has no line without usage', () => {
    expect(taskStats([card({})], { steps: 0, tokens: 0, minutes: 0 })).toBeUndefined()
    expect(totalsOf(taskStats([], undefined, undefined), 1000)).toEqual([])
  })
})

describe('totalsRows', () => {
  const used = statsOf({
    tokens: 259_000,
    minutes: 15,
    rounds: 4,
    asked: 1,
    wait: 60,
    asks: [{ id: 1, at: 900, wait: 0, open: true }],
    experts: { sage: { steps: 2, tokens: 5, minutes: 1 } },
  })

  it('labels every metric with a hint, an open ask waiting up to now', () => {
    const rows = totalsRows(used, 1000)
    expect(rows.map(r => [r.label, r.value])).toEqual([
      ['Tokens', '259k'],
      ['Active time', '15 min'],
      ['Rounds', '4'],
      ['Asks', '1 · waited 2m'],
      ['sage', '2'],
    ])
    expect(rows.every(r => r.hint.length > 0)).toBe(true)
    expect(totalsRows(used, 1100)[3].value).toBe('1 · waited 4m')
  })

  it('skips a zero metric', () => {
    expect(totalsRows(statsOf({ tokens: 2000 }), 0).map(r => r.label)).toEqual(['Tokens'])
  })

  it('is empty without usage', () => {
    expect(totalsRows(undefined, 0)).toEqual([])
    expect(totalsBrief(undefined)).toBe('')
    expect(totalsBrief(statsOf({}))).toBe('')
    expect(hasCost(undefined)).toBe(false)
  })

  it('briefs tokens and minutes', () => {
    expect(totalsBrief(used)).toBe('259k tokens · 15 min')
    expect(totalsBrief(statsOf({ minutes: 3 }))).toBe('3 min')
  })
})

describe('retryStep', () => {
  const step = (id: number, name: string, result?: string, ended = 100 + id): Step => ({
    id,
    item: 7,
    attempt: 1,
    step: name,
    round: 1,
    role: 'coder',
    started: 100,
    ended: result === undefined ? undefined : ended,
    result,
    output: {},
  })
  const part = RETRY_STEPS.part

  it('names the newest ended step that failed, stopped, got lost or ended blocked', () => {
    for (const result of ['failed', 'stopped', 'lost', 'blocked']) {
      const steps = [step(1, 'code', 'done'), step(2, 'ship', result)]
      expect(retryStep({ steps, state: 'working' }, part)).toBe('ship')
    }
  })

  it('offers the step after a question', () => {
    const steps = [step(1, 'plan', 'done'), step(2, 'code', 'question')]
    expect(retryStep({ steps, state: 'working' }, RETRY_STEPS.issue)).toBe('code')
  })

  it('takes the newest step by order whatever its attempt', () => {
    const steps = [step(3, 'ci', 'failed'), step(1, 'code', 'failed'), step(2, 'ship', 'pushed')]
    expect(retryStep({ steps, state: 'working' }, part)).toBe('ci')
  })

  it('hides while a step runs, for a settled or asking item and for a step that passed', () => {
    const failed = step(2, 'ship', 'failed')
    expect(retryStep({ steps: [failed, step(3, 'ci')], state: 'working' }, part)).toBeUndefined()
    for (const state of ['asking', 'waiting', 'done', 'wontfix', 'merged']) {
      expect(retryStep({ steps: [failed], state }, part)).toBeUndefined()
    }
    expect(retryStep({ steps: [step(2, 'ship', 'pushed')], state: 'working' }, part)).toBeUndefined()
    expect(retryStep({ state: 'working' }, part)).toBeUndefined()
  })

  it('hides a blocked step of an item that is not working', () => {
    const steps = [step(2, 'test', 'blocked')]
    for (const state of ['done', 'waiting']) expect(retryStep({ steps, state }, part)).toBeUndefined()
  })

  it('hides a step outside the route', () => {
    const steps = [step(2, 'ship', 'failed')]
    expect(retryStep({ steps, state: 'working' }, RETRY_STEPS.review)).toBeUndefined()
    expect(retryStep({ steps: [step(2, 'post', 'failed')], state: 'working' }, RETRY_STEPS.review)).toBe('post')
  })
})

describe('stepActs', () => {
  const all = { stop: true, retry: 'team-review', skip: 'ci', reset: true }

  it('builds each kind’s commands, the skip alone requiring a comment', () => {
    expect(stepActs('part', 5, all)).toEqual([
      { cmd: 'part-stop', args: { id: 5 }, label: 'Stop' },
      { cmd: 'part-retry', args: { id: 5, step: 'team-review' }, label: 'Retry team review', confirm: undefined },
      { cmd: 'part-skip', args: { id: 5, step: 'ci' }, label: 'Skip ci', required: true },
      { cmd: 'part-reset', args: { id: 5 }, label: 'Reset to plan' },
    ])
    expect(stepActs('issue', 7, { stop: true, reset: true }).map(a => [a.cmd, a.label])).toEqual([
      ['issue-stop', 'Stop'],
      ['issue-reset', 'Reset to groom'],
    ])
  })

  it('offers a review no skip and resets it to review', () => {
    const acts = stepActs('review', 9, all)
    expect(acts.map(a => a.cmd)).toEqual(['review-stop', 'review-retry', 'review-reset'])
    expect(acts.at(-1)?.label).toBe('Reset to review')
    expect(acts.some(a => a.required)).toBe(false)
  })

  it('leaves out an option that is not given and keeps a retry’s confirm', () => {
    expect(stepActs('part', 5, {})).toEqual([])
    expect(stepActs('part', 5, { retry: 'ship', retryConfirm: 'Sure?' })[0].confirm).toBe('Sure?')
  })
})

describe('withNote', () => {
  it('sets the trimmed comment as the note or text field and leaves a blank one out', () => {
    const retry: StepAct = { cmd: 'part-retry', args: { id: 5, step: 'ship' }, label: 'Retry' }
    expect(withNote(retry, '  the cause is fixed ')).toEqual({ id: 5, step: 'ship', note: 'the cause is fixed' })
    expect(withNote(retry, '   ')).toEqual({ id: 5, step: 'ship' })
    const skip: StepAct = { cmd: 'part-skip', args: { id: 5 }, label: 'Skip' }
    expect(withNote(skip, 'done by hand')).toEqual({ id: 5, text: 'done by hand' })
  })
})
