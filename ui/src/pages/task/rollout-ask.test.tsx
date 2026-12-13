import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../../fixtures/test-board'
import { reviewsDemo } from '../kit/leader-reviews'
import { RolloutAsk, waitingRollouts } from './rollout-ask'
import { PartCard } from '../../features/tasks'

import type { ItemView } from '../../lib/cards'
import type { RolloutRow, TaskDetail } from '../../lib/types'

const OFFER = ['0m', '30m', '1h', '4h', '12h', '24h']

const rowOf = (over: Partial<RolloutRow> = {}): RolloutRow => ({
  id: 5,
  service: 'pictures',
  env: 'stage',
  ref: 'v1.2.4',
  status: 'choosing',
  tone: 'you',
  key: 'K-1',
  mrs: ['https://git.example/g/-/merge_requests/7'],
  checks: [],
  can: { run: true, skip: true },
  offer: OFFER,
  pick: ['0m', '30m'],
  ...over,
})

const boardRef = vi.hoisted(() => ({ rollouts: new Array<RolloutRow>() }))

vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true) }
})
vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const { testBoard } = await import('../../fixtures/test-board')
  const b = testBoard()
  Object.defineProperty(b, 'rollouts', { get: () => boardRef.rollouts })
  return { ...real, useBoard: () => b, useLoadedBoard: () => b }
})

const api = vi.hoisted(() => ({ run: vi.fn((_cmd: string, _arg?: string, _extra?: object) => Promise.resolve(true)) }))
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), ...api }))

// eslint-disable-next-line @typescript-eslint/consistent-type-assertions
const detail = { key: 'K-1', card: '', files: [], journal: [], trees: [] } as unknown as TaskDetail

beforeEach(() => {
  api.run.mockClear()
  boardRef.rollouts = []
})
afterEach(cleanup)

const chip = (name: string) => screen.getByRole('button', { name })

describe('RolloutAsk', () => {
  it('preselects now and 30m and offers 1h to 24h', () => {
    render(<RolloutAsk r={rowOf()} />)
    expect(screen.getByText('Run rollout checks?')).toBeTruthy()
    expect(chip('now').getAttribute('aria-pressed')).toBe('true')
    expect(chip('30m').getAttribute('aria-pressed')).toBe('true')
    for (const o of ['1h', '4h', '12h', '24h']) expect(chip(o).getAttribute('aria-pressed')).toBe('false')
    expect(screen.getByRole('button', { name: 'Run 2 checks' })).toBeTruthy()
  })

  it('runs exactly the picked offsets', async () => {
    render(<RolloutAsk r={rowOf()} />)
    fireEvent.click(chip('4h'))
    fireEvent.click(chip('30m'))
    fireEvent.click(screen.getByRole('button', { name: 'Run 2 checks' }))
    await waitFor(() => expect(api.run).toHaveBeenCalledWith('rollout-run', { id: 5, durations: ['0m', '4h'] }))
  })

  it('sends nothing with no check picked', () => {
    render(<RolloutAsk r={rowOf({ pick: ['0m'] })} />)
    fireEvent.click(chip('now'))
    fireEvent.click(screen.getByRole('button', { name: /^Run 0 checks/ }))
    expect(api.run).not.toHaveBeenCalled()
  })

  it('skips the rollout', async () => {
    render(<RolloutAsk r={rowOf()} />)
    fireEvent.click(screen.getByRole('button', { name: 'Skip' }))
    await waitFor(() => expect(api.run).toHaveBeenCalledWith('rollout-skip', { id: 5 }))
  })
})

describe('the kit item', () => {
  it('draws the default, all picked, none picked, long and boxed states', () => {
    render(reviewsDemo('RolloutAsk', 'default'))
    expect(screen.getAllByText('Run rollout checks?')).toHaveLength(5)
    const runs = screen.getAllByRole('button', { name: 'Run 2 checks' })
    expect(runs).toHaveLength(3)
    for (const run of runs) {
      expect(run.className).toContain('chip-t')
      expect(run.className).not.toContain('bg-[var(--t,var(--accent))]')
    }
    expect(screen.getByRole('button', { name: 'Run 6 checks' })).toBeTruthy()
    const none = screen.getByRole('button', { name: /^Run 0 checks/ })
    expect(none.getAttribute('aria-disabled')).toBe('true')
    expect(none.getAttribute('title')).toBe('No checks picked · pick at least one')
    expect(none.className).not.toContain('bg-[var(--t,var(--accent))]')
    expect(none.className).toContain('text-mute')
    expect(screen.getByText('pictures-lesson-reconciliation-worker')).toBeTruthy()
  })
})

describe('waitingRollouts', () => {
  it('lists the waiting rollouts of the task only', () => {
    const waiting = rowOf()
    const rows = [waiting, rowOf({ id: 6, status: 'running' }), rowOf({ id: 7, key: 'K-2' })]
    expect(waitingRollouts(testBoard({ rollouts: rows }), 'K-1')).toEqual([waiting])
    expect(waitingRollouts(null, 'K-1')).toEqual([])
  })
})

describe('the part whose rollout step waits', () => {
  const part = (step: string, mr: string) =>
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    ({
      id: 5,
      created: 1,
      updated: 1,
      kind: 'part',
      category: '',
      origin: 'user',
      task: 'K-1',
      repo: 'core',
      branch: 'K-1',
      title: 'Part',
      state: 'working',
      waiting: {},
      attempt: 1,
      mr,
      steps: [],
      route: [{ step, status: 'current' }],
    }) as unknown as ItemView

  const show = (p: ItemView) => render(<PartCard taskKey="K-1" id="5" part={p} parts={[p]} detail={detail} />)

  it('asks which checks to run inside its chain, on any step', () => {
    boardRef.rollouts = [rowOf()]
    show(part('rollout', 'https://git.example/g/-/merge_requests/7'))
    const block = document.getElementById('t-chains')
    expect(within(block ?? document.body).getByText('Run rollout checks?')).toBeTruthy()
    cleanup()
    show(part('ci', 'https://git.example/g/-/merge_requests/7'))
    expect(screen.getByText('Run rollout checks?')).toBeTruthy()
  })

  it('does not ask for another MR', () => {
    boardRef.rollouts = [rowOf()]
    show(part('rollout', 'https://git.example/g/-/merge_requests/8'))
    expect(screen.queryByText('Run rollout checks?')).toBeNull()
  })
})
