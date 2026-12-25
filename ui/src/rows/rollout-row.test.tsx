import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { NextDue, RolloutLine, rolloutState } from './rollout-row'

import type { RolloutRow } from '../lib/types'

const runMock = vi.hoisted(() => vi.fn(async () => true))
vi.mock('../lib/api', async orig => ({ ...(await orig<typeof import('../lib/api')>()), run: runMock }))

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

describe('the report', () => {
  it('opens one report of all finished checks', () => {
    const fetched = vi.spyOn(globalThis, 'fetch')
    const r = rowOf({
      checks: [
        { name: '0m', mark: '✓', tone: 'done', text: 'old long record' },
        { name: '15m', mark: '✕', tone: 'fail', text: 'errors up', report: '- pods: 2\n- metrics: p95 up' },
        { name: '30m', mark: '…', tone: 'work' },
        { name: '1h', mark: '', tone: 'idle' },
      ],
    })
    render(<RolloutLine r={r} />)
    fireEvent.click(screen.getByRole('button', { name: 'Report' }))
    const doc = screen.getByRole('dialog')
    expect([...doc.querySelectorAll('h2')].map(h => h.textContent)).toEqual(['0m ✓', '15m ✕'])
    expect(doc.textContent).toContain('old long record')
    expect([...doc.querySelectorAll('li')].map(l => l.textContent)).toEqual(['pods: 2', 'metrics: p95 up'])
    expect(fetched).not.toHaveBeenCalled()
    fetched.mockRestore()
  })
})

const openMenu = () =>
  fireEvent.pointerDown(screen.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })

describe('the chats on the result', () => {
  it.each([
    [{ continue: true, fresh: true }, ['Continue chat', 'New chat']],
    [{ fresh: true }, ['New chat']],
    [{ delete: true }, []],
  ])('with can %o are %o', (can, want) => {
    render(<RolloutLine r={rowOf({ status: 'done', can })} />)
    expect(screen.queryByRole('button', { name: /^(Continue|Fresh)/ })).toBeNull()
    openMenu()
    const names = [...screen.getByRole('menu').children].map(x => x.textContent ?? '')
    expect(names.filter(n => n.endsWith('chat'))).toEqual(want)
  })

  it('sends the rollout as the result', async () => {
    render(<RolloutLine r={rowOf({ status: 'done', can: { fresh: true } })} />)
    openMenu()
    await act(async () => {
      fireEvent.click(screen.getByText('New chat'))
    })
    expect(runMock).toHaveBeenCalledWith('result-chat', { id: '5', kind: 'rollout', session: 'new' })
  })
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
