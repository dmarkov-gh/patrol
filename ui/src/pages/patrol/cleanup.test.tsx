import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../../fixtures/test-board'
import { Cleanup, metaItems, resetConfirm } from './cleanup'

import type { CleanupClass, CommandRow, ResetPlan } from '../../api/web'

const MB = 1024 ** 2

const runMock = vi.hoisted(() => vi.fn(async () => true))
const updateMock = vi.hoisted(() => vi.fn())
const shown: { commands: CommandRow[] } = vi.hoisted(() => ({ commands: [] }))
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), run: runMock }))
vi.mock('../../lib/store', async orig => ({
  ...(await orig<typeof import('../../lib/store')>()),
  useBoard: () => testBoard({ commands: shown.commands }),
  startUpdate: updateMock,
}))

const ROWS: CleanupClass[] = [
  { feature: 'issues', class: 'issues', what: 'settled issues', count: 41, bytes: 6 * MB, settled: true },
  { feature: 'tasks', class: 'tasks', what: 'finished tasks', count: 7, bytes: 3 * MB, on_request: true },
  { feature: 'events', class: 'journal', what: 'journal lines past their keep', count: 0, bytes: 0 },
]

const PLAN: ResetPlan = {
  classes: ROWS,
  stays: [
    { what: 'tasks', count: 4 },
    { what: 'open issues', count: 11 },
  ],
  snapshot: '/work/_tasks/backup/patrol-fresh-2026-11-17.db',
  copies: 3,
}

beforeEach(() => {
  localStorage.clear()
  runMock.mockClear()
  updateMock.mockClear()
  shown.commands = []
})
afterEach(cleanup)

const click = async (name: string) => {
  await act(async () => {
    fireEvent.click(screen.getByRole('button', { name }))
  })
}

describe('Cleanup', () => {
  it('draws a row per class with its count and size, and the total in the head', () => {
    const { container } = render(<Cleanup rows={ROWS} />)
    expect(container.querySelector('h2')?.textContent).toContain('48 · 9 MB')
    const text = container.textContent ?? ''
    expect(text).toContain('41 · 6 MB')
    expect(text).toContain('7 · 3 MB')
    expect(text).toContain('0 · 0 B')
    for (const c of ROWS) expect(screen.getAllByText(c.class).length).toBeGreaterThan(0)
  })

  it('keeps Clean inert at count 0', async () => {
    render(<Cleanup rows={ROWS} />)
    const empty = screen.getByRole('button', { name: 'Clean journal' })
    expect(empty.getAttribute('aria-disabled')).toBe('true')
    await click('Clean journal')
    await click('Clean journal')
    expect(runMock).not.toHaveBeenCalled()
  })

  it('names the count and size on the first tap and sends on the second', async () => {
    render(<Cleanup rows={ROWS} />)
    await click('Clean issues')
    expect(runMock).not.toHaveBeenCalled()
    expect(screen.getAllByText('Drops 41 entries of issues, 6 MB. Open work stays.').length).toBeGreaterThan(0)
    await click('Confirm: Drops 41 entries of issues, 6 MB. Open work stays.')
    expect(runMock).toHaveBeenCalledWith('cleanup', { class: 'issues' })
  })

  it('sends cleanup all only on the second tap', async () => {
    render(<Cleanup rows={ROWS} />)
    await click('Clean all finished')
    expect(runMock).not.toHaveBeenCalled()
    await click('Confirm: Drops 48 entries in 2 classes, 9 MB. Open work stays.')
    expect(runMock).toHaveBeenCalledWith('cleanup', { class: 'all' })
  })

  it('keeps the meta to one line and leaves out a feature equal to the class', () => {
    const [issues, tasks, journal] = ROWS
    expect(metaItems(issues).filter(Boolean)).toEqual(['settled issues'])
    expect(metaItems(journal).filter(Boolean)).toEqual(['journal lines past their keep', 'events'])
    expect(metaItems(tasks).filter(Boolean)).toContain('on request')

    const { container } = render(<Cleanup rows={ROWS} />)
    const meta = container.querySelector('[title^="journal lines past their keep"] > .truncate')
    expect(meta?.textContent).toBe('journal lines past their keep · events')
  })

  it('says nothing is counted before the first Disk job', () => {
    const { container } = render(<Cleanup rows={[]} />)
    expect(container.textContent).toContain('Nothing counted yet')
  })
})

describe('Cleanup › Fresh start', () => {
  it('lists what goes and stays, and starts the reset on the second tap', async () => {
    const { container } = render(<Cleanup rows={ROWS} reset={PLAN} />)
    expect(container.textContent).not.toContain('Snapshot')
    await click('Fresh start')
    const text = container.textContent ?? ''
    expect(text).toContain('Goes · 48 · 9 MB')
    expect(text).toContain('41 · 6 MB')
    expect(text).toContain('Stays')
    expect(text).toContain('open issues')
    expect(text).toContain('patrol-fresh-2026-11-17.db')
    expect(text).toContain('replaces 3 database copies')
    const goes = [...container.querySelectorAll('div')].find(d => d.textContent?.startsWith('Goes ·'))
    expect(goes?.closest('.basis-full')).not.toBeNull()
    expect(updateMock).not.toHaveBeenCalled()
    await click(`Confirm: ${resetConfirm(PLAN)}`)
    expect(updateMock).toHaveBeenCalledWith('reset')
    expect(runMock).not.toHaveBeenCalled()
  })

  it('sends nothing on Cancel', async () => {
    const { container } = render(<Cleanup rows={ROWS} reset={PLAN} />)
    await click('Fresh start')
    await click('Cancel')
    expect(updateMock).not.toHaveBeenCalled()
    expect(runMock).not.toHaveBeenCalled()
    expect(container.textContent).not.toContain('Snapshot')
    expect(screen.queryByRole('button', { name: 'Cancel' })).toBeNull()
  })

  it('shows a running reset', async () => {
    shown.commands = [{ cmd: 'reset', state: 'running', detail: 'Dropping classes · 3 of 5', ts: 1 }]
    const { container } = render(<Cleanup rows={ROWS} reset={PLAN} />)
    expect(screen.getByRole('button', { name: 'Fresh start' }).getAttribute('aria-disabled')).toBe('true')
    expect(container.textContent).toContain('Dropping classes · 3 of 5')
    await click('Fresh start')
    expect(screen.queryByRole('button', { name: 'Cancel' })).toBeNull()
    expect(updateMock).not.toHaveBeenCalled()
  })

  it('stays inert while the board carries no plan', async () => {
    render(<Cleanup rows={ROWS} />)
    expect(screen.getByRole('button', { name: 'Fresh start' }).getAttribute('aria-disabled')).toBe('true')
    await click('Fresh start')
    expect(screen.queryByRole('button', { name: 'Cancel' })).toBeNull()
    expect(updateMock).not.toHaveBeenCalled()
  })
})
