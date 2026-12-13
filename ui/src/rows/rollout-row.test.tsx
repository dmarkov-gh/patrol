import { act, cleanup, render } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { NextDue, RolloutLine, rolloutState } from './rollout-row'

import type { RolloutRow } from '../lib/types'

const NOW = 1_700_000_000

const rowOf = (over: Partial<RolloutRow> = {}): RolloutRow => ({
  id: 5,
  service: 'pictures',
  env: 'stage',
  ref: 'v1.2.4',
  status: 'running',
  tone: 'work',
  ts: NOW - 120,
  checks: [
    { name: '0m', mark: '✓', tone: 'done' },
    { name: '30m', mark: '', tone: 'idle', due: NOW + 600 },
  ],
  can: {},
  ...over,
})

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(NOW * 1000)
})
afterEach(() => {
  cleanup()
  vi.useRealTimers()
})

describe('a check that is due', () => {
  it('counts down from its epoch', () => {
    const { container } = render(<NextDue r={rowOf()} />)
    expect(container.textContent).toBe(' in 10m')
    act(() => {
      vi.advanceTimersByTime(60_000)
    })
    expect(container.textContent).toBe(' in 9m')
  })

  it('names the next check in the state, the countdown beside it', () => {
    const r = rowOf()
    expect(rolloutState(r)).toBe('next check 30m')
    const { container } = render(<RolloutLine r={r} />)
    expect(container.textContent).toContain('next check 30m in 10m')
    expect(container.textContent).toContain('30m in 10m')
  })

  it('counts nothing once a check runs or the rollout is done', () => {
    const running = rowOf({ checks: [{ name: '0m', mark: '…', tone: 'work' }, ...rowOf().checks.slice(1)] })
    expect(render(<NextDue r={running} />).container.textContent).toBe('')
    expect(render(<NextDue r={rowOf({ status: 'done' })} />).container.textContent).toBe('')
  })
})
