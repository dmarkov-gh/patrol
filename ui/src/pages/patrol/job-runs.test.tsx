import { act, cleanup, fireEvent, render, renderHook, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { JobRuns, useJobRuns } from './job-runs'

import type { Page, Run } from '../../api/jobrun'
import type { RecordView } from '../../api/web'

const getJobRuns = vi.hoisted(() => vi.fn())
const getRecord = vi.hoisted(() => vi.fn())
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), getJobRuns, getRecord }))

const NOW = Math.floor(Date.now() / 1000)

const run = (id: number, over: Partial<Run> = {}): Run => ({
  id,
  job: 'keeper/check',
  owner: 'keeper',
  started: NOW - id * 60,
  ended: NOW - id * 60 + 5,
  exit: 0,
  ...over,
})

const page = (ids: number[], total: number, over: Partial<Run> = {}): Page => ({
  runs: ids.map(id => run(id, over)),
  total,
})

const FAILED: RecordView = {
  table: 'job_run',
  id: '9',
  owner: 'jobs',
  in: [],
  fields: [
    { name: 'id', type: 'INTEGER', value: 9 },
    { name: 'status', type: 'TEXT', value: 'failed' },
    { name: 'took', type: 'INTEGER', value: 5 },
    { name: 'error', type: 'TEXT', value: 'script failed' },
  ],
}

beforeEach(() => localStorage.clear())

afterEach(() => {
  cleanup()
  getJobRuns.mockReset()
  getRecord.mockReset()
})

const openHistory = () => fireEvent.click(screen.getByRole('button', { name: /^History/ }))

describe('JobRuns', () => {
  it('reads nothing until History opens, then lists the runs newest first with state, took, age and a record link', async () => {
    getJobRuns.mockResolvedValue({
      runs: [run(9, { exit: 3 }), run(8), run(7, { exit: -1 })],
      total: 3,
    } satisfies Page)
    render(<JobRuns job="keeper/check" />)
    expect(getJobRuns).not.toHaveBeenCalled()

    openHistory()

    expect(await screen.findByRole('button', { name: 'History' })).toBeTruthy()
    expect(getJobRuns).toHaveBeenCalledWith('keeper/check', 0, expect.anything())
    const rows = screen.getAllByRole('listitem')
    expect(rows.map(r => r.textContent)).toEqual([
      expect.stringMatching(/failed.*exit 3.*5s/),
      expect.stringMatching(/ok.*5s/),
      expect.stringMatching(/lost.*5s/),
    ])
    expect(screen.getByRole('link', { name: 'job_run 9' }).getAttribute('href')).toContain('job_run/9')
  })

  it("links a deep job run's area run and shows an ok run's output", async () => {
    getJobRuns.mockResolvedValue({
      runs: [
        run(5, { job: 'keeper/deep', output: 'queued', area_run: 12 }),
        run(4, { job: 'keeper/deep', output: 'no change' }),
      ],
      total: 2,
    } satisfies Page)
    render(<JobRuns job="keeper/deep" />)
    openHistory()

    expect((await screen.findByRole('link', { name: 'run 12' })).getAttribute('href')).toContain('area_run/12')
    const rows = screen.getAllByRole('listitem')
    expect(rows[1]?.textContent).toContain('no change')
    expect(rows[1]?.querySelector('a[href*="area_run"]')).toBeNull()
  })

  it('shows more: reads below the last id, appends the rest and drops the button once all are shown', async () => {
    const ids = Array.from({ length: 20 }, (_, i) => 30 - i)
    getJobRuns.mockResolvedValueOnce(page(ids, 25))
    render(<JobRuns job="keeper/check" />)
    openHistory()

    const more = await screen.findByRole('button', { name: 'Show more 5' })
    getJobRuns.mockResolvedValueOnce(page([10, 9, 8, 7, 6], 25))
    fireEvent.click(more)

    await waitFor(() => expect(screen.getAllByRole('listitem')).toHaveLength(25))
    expect(getJobRuns).toHaveBeenLastCalledWith('keeper/check', 11)
    expect(screen.queryByRole('button', { name: /^Show more/ })).toBeNull()
  })

  it('stops offering more when a page comes back empty', async () => {
    getJobRuns.mockResolvedValueOnce(page([5, 4], 9))
    render(<JobRuns job="keeper/check" />)
    openHistory()

    const more = await screen.findByRole('button', { name: 'Show more 7' })
    getJobRuns.mockResolvedValueOnce({ runs: [], total: 9 })
    fireEvent.click(more)

    await waitFor(() => expect(screen.queryByRole('button', { name: /^Show more/ })).toBeNull())
    expect(screen.getAllByRole('listitem')).toHaveLength(2)
  })

  it('keeps the History label before and after the first open', async () => {
    getJobRuns.mockResolvedValue(page([9, 8], 2))
    render(<JobRuns job="keeper/check" />)
    expect(screen.getByRole('button', { name: 'History' })).toBeTruthy()
    openHistory()
    await screen.findAllByRole('listitem')
    expect(screen.getByRole('button', { name: 'History' })).toBeTruthy()
  })

  it('does not expand a run: no expand button, the link targets its record', async () => {
    getJobRuns.mockResolvedValue(page([9], 1, { exit: 3 }))
    render(<JobRuns job="keeper/check" />)
    openHistory()

    const link = await screen.findByRole('link', { name: 'job_run 9' })
    expect(screen.queryByRole('button', { name: 'Run 9' })).toBeNull()
    expect(screen.getAllByRole('button')).toHaveLength(1)
    fireEvent.click(link)
    expect(getRecord).not.toHaveBeenCalled()
    expect(link.getAttribute('href')).toContain('job_run/9')
  })

  it('reads the run record only when its link is focused', async () => {
    getJobRuns.mockResolvedValue(page([9], 1, { exit: 3 }))
    getRecord.mockResolvedValue(FAILED)
    render(<JobRuns job="keeper/check" />)
    openHistory()

    const link = await screen.findByRole('link', { name: 'job_run 9' })
    expect(getRecord).not.toHaveBeenCalled()
    act(() => link.focus())

    expect(await screen.findByText('script failed')).toBeTruthy()
    expect(getRecord).toHaveBeenCalledWith('job_run', '9', expect.anything())
    expect(screen.getByText('failed', { selector: 'span.font-mono' })).toBeTruthy()
  })

  it('reads through the injected load, not getJobRuns', async () => {
    const load = vi
      .fn()
      .mockResolvedValueOnce(page([9, 8], 3))
      .mockResolvedValueOnce(page([7], 3))
    render(<JobRuns job="keeper/check" load={load} defaultOpen />)

    fireEvent.click(await screen.findByRole('button', { name: 'Show more 1' }))

    await waitFor(() => expect(screen.getAllByRole('listitem')).toHaveLength(3))
    expect(load).toHaveBeenNthCalledWith(1, 0, expect.anything())
    expect(load).toHaveBeenNthCalledWith(2, 8)
    expect(getJobRuns).not.toHaveBeenCalled()
  })

  it('retries a failed Show more with the older page, not the newest', async () => {
    getJobRuns.mockResolvedValueOnce(page([9, 8], 3)).mockRejectedValueOnce(new Error('503 down'))
    render(<JobRuns job="keeper/check" defaultOpen />)
    fireEvent.click(await screen.findByRole('button', { name: 'Show more 1' }))

    getJobRuns.mockResolvedValueOnce(page([7], 3))
    fireEvent.click(await screen.findByRole('button', { name: 'Retry' }))

    await waitFor(() => expect(screen.getAllByRole('listitem')).toHaveLength(3))
    expect(getJobRuns).toHaveBeenLastCalledWith('keeper/check', 8)
  })

  it.each([
    ['first read', 0],
    ['Show more', 8],
  ])('shows the read on Retry of a failed %s, reads once and shows the same error again', async (_, before) => {
    if (before) getJobRuns.mockResolvedValueOnce(page([9, 8], 3))
    getJobRuns.mockRejectedValueOnce(new Error('503 down'))
    render(<JobRuns job="keeper/check" defaultOpen />)
    if (before) fireEvent.click(await screen.findByRole('button', { name: 'Show more 1' }))
    const retry = await screen.findByRole('button', { name: 'Retry' })
    const calls = getJobRuns.mock.calls.length
    let fail = (_: Error) => {}
    getJobRuns.mockReturnValueOnce(new Promise((_, reject) => (fail = reject)))

    retry.focus()
    fireEvent.click(retry)
    fireEvent.click(retry)

    expect(screen.getByRole('status')).toBeTruthy()
    expect(retry.getAttribute('aria-busy')).toBe('true')
    expect(document.activeElement).toBe(retry)
    expect(getJobRuns).toHaveBeenCalledTimes(calls + 1)
    expect(getJobRuns.mock.calls.at(-1)?.[1]).toBe(before)

    await act(async () => fail(new Error('503 down')))

    expect(screen.getByRole('alert').textContent).toContain('503 down')
    expect(screen.queryByRole('status')).toBeNull()
  })

  it('keeps the read pages when a new run ends', async () => {
    getJobRuns.mockResolvedValueOnce(page([9, 8], 4)).mockResolvedValueOnce(page([7, 6], 4))
    const { result, rerender } = renderHook(({ stamp }) => useJobRuns('keeper/check', { stamp }), {
      initialProps: { stamp: 1 },
    })
    const ids = () => result.current.runs.map(r => r.id)
    await waitFor(() => expect(ids()).toEqual([9, 8]))
    await act(async () => expect((await result.current.more())?.id).toBe(7))

    getJobRuns.mockResolvedValueOnce(page([10, 9], 5))
    rerender({ stamp: 2 })

    await waitFor(() => expect(ids()).toEqual([10, 9, 8, 7, 6]))
    expect(result.current.hidden).toBe(0)
  })

  it('says no runs yet for an empty answer and shows a failed read', async () => {
    getJobRuns.mockResolvedValueOnce({ runs: [], total: 0 })
    render(<JobRuns job="keeper/check" />)
    openHistory()
    expect(await screen.findByText('no runs yet')).toBeTruthy()

    cleanup()
    getJobRuns.mockRejectedValueOnce(new Error('503 patrol is not running'))
    render(<JobRuns job="keeper/check" />)
    openHistory()
    expect(await screen.findByText('503 patrol is not running')).toBeTruthy()
  })
})
