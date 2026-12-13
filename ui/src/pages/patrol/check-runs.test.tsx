import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest'

import { CheckRuns } from './check-runs'

import type { CheckRun, CheckRunPage } from '../../api/web'

const getCheckRuns = vi.hoisted(() => vi.fn())
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), getCheckRuns }))

const NOW = Math.floor(Date.now() / 1000)

const run = (id: number, over: Partial<CheckRun> = {}): CheckRun => ({
  id,
  at: NOW - (100 - id) * 120,
  state: 'up',
  ok: true,
  ...over,
})

const page = (ids: number[], total: number): CheckRunPage => ({ runs: ids.map(id => run(id)), total })

const ids = (from: number, n: number) => Array.from({ length: n }, (_, i) => from - i)

beforeEach(() => localStorage.clear())

afterEach(() => {
  cleanup()
  getCheckRuns.mockReset()
})

describe('CheckRuns', () => {
  it('lists the attempts newest first with age, state and output, a state change marked', async () => {
    vi.useFakeTimers({ toFake: ['Date'], now: NOW * 1000 })
    onTestFinished(() => void vi.useRealTimers())
    getCheckRuns.mockResolvedValue({
      runs: [run(99, { output: 'ok' }), run(98, { state: 'down', ok: false, output: 'refused', changed: true })],
      total: 2,
    } satisfies CheckRunPage)
    render(<CheckRuns check="internet" />)

    const rows = await screen.findAllByRole('listitem')
    expect(getCheckRuns).toHaveBeenCalledWith('internet', 0, expect.anything())
    await waitFor(() =>
      expect(rows.map(r => r.textContent)).toEqual([
        expect.stringMatching(/2m.*up.*ok/),
        expect.stringMatching(/4m.*down.*refused/),
      ]),
    )
    expect(rows[0].querySelector('[title="state changed"]')).toBeNull()
    expect(rows[1].querySelector('[title="state changed"]')).not.toBeNull()
    expect(screen.queryByRole('button', { name: /^Show more/ })).toBeNull()
  })

  it('shows 10 at first, then the loaded rest, then reads below the last id', async () => {
    getCheckRuns.mockResolvedValueOnce(page(ids(99, 20), 45))
    render(<CheckRuns check="internet" />)

    fireEvent.click(await screen.findByRole('button', { name: 'Show more 35' }))
    expect(screen.getAllByRole('listitem')).toHaveLength(20)
    expect(getCheckRuns).toHaveBeenCalledTimes(1)

    getCheckRuns.mockResolvedValueOnce(page(ids(79, 20), 45))
    fireEvent.click(screen.getByRole('button', { name: 'Show more 25' }))

    await waitFor(() => expect(screen.getAllByRole('listitem')).toHaveLength(40))
    expect(getCheckRuns).toHaveBeenLastCalledWith('internet', 80)
    expect(screen.getByRole('button', { name: 'Show more 5' })).toBeTruthy()
  })

  it('stops offering more when a page comes back empty', async () => {
    const load = vi
      .fn()
      .mockResolvedValueOnce(page(ids(99, 10), 30))
      .mockResolvedValueOnce({ runs: [], total: 30 })
    render(<CheckRuns check="internet" load={load} />)

    fireEvent.click(await screen.findByRole('button', { name: 'Show more 20' }))

    await waitFor(() => expect(screen.queryByRole('button', { name: /^Show more/ })).toBeNull())
    expect(load).toHaveBeenLastCalledWith(90)
    expect(getCheckRuns).not.toHaveBeenCalled()
  })

  it('says no attempts yet for an empty answer and shows a failed read', async () => {
    getCheckRuns.mockResolvedValueOnce({ runs: [], total: 0 })
    render(<CheckRuns check="internet" />)
    expect(await screen.findByText('no attempts yet')).toBeTruthy()

    cleanup()
    getCheckRuns.mockRejectedValueOnce(new Error('503 patrol is not running'))
    render(<CheckRuns check="internet" />)
    expect(await screen.findByText('503 patrol is not running')).toBeTruthy()
  })
})
