import { describe, expect, it } from 'vitest'

import { ExitLost } from '../../api/jobrun'
import { JOB_TONE, jobState } from './areas'

import type { Run } from '../../api/jobrun'

const run = (extra: Partial<Run>): Run => ({
  id: 1,
  job: 'keeper/check',
  owner: 'keeper',
  started: 1,
  ended: 2,
  exit: 0,
  ...extra,
})

describe('jobState', () => {
  it('reads a run by its exit and output', () => {
    expect(jobState(run({ ended: 0 }))).toBe('running')
    expect(jobState(run({}))).toBe('ok')
    expect(jobState(run({ exit: 2, output: 'GO-1' }))).toBe('finding')
    expect(jobState(run({ exit: 2, output: ' \n', error: 'boom' }))).toBe('failed')
    expect(jobState(run({ exit: 2 }))).toBe('failed')
    expect(jobState(run({ exit: ExitLost, output: 'x' }))).toBe('lost')
  })

  it('shows a finding softer than a failure', () => {
    expect(JOB_TONE.finding).toBe('claude')
    expect(JOB_TONE.failed).toBe('fail')
    expect(JOB_TONE.lost).toBe('fail')
  })
})
