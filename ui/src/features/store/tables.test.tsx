import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { PanelContext, recordHref } from '../../sdk'
import { Tables } from './tables'

import type { TableInfo, TablePage, TableRow } from '../../sdk'

const getTables = vi.hoisted(() => vi.fn())
const getTableRows = vi.hoisted(() => vi.fn())
const getRecord = vi.hoisted(() => vi.fn())
vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  getTables,
  getTableRows,
  getRecord,
}))

afterEach(() => {
  cleanup()
  vi.clearAllMocks()
  localStorage.clear()
})

const stray: TableInfo = { table: 'stray_notes', owner: '', rows: 3, bytes: 2048 }
const row = (id: string, refs: TableRow['refs'] = []): TableRow => ({ id, refs })

describe('Tables', () => {
  it('draws a table it does not know: owner unowned, its rows as RecordLinks', async () => {
    getTables.mockResolvedValue([stray, { table: 'delivery', owner: 'bus', rows: 61310, bytes: 40_000_000 }])
    const page: TablePage = {
      rows: [row('3', [{ table: 'event', column: 'seq', id: '4021' }]), row('2'), row('1')],
      total: 3,
    }
    getTableRows.mockResolvedValue(page)
    const { container } = render(<Tables />)
    await screen.findByText('stray_notes')
    expect(container.querySelector('#table-stray_notes')?.textContent).toContain('unowned')
    expect(container.querySelector('#table-delivery a')?.getAttribute('href')).toBe('#/patrol/feature/bus')
    expect(container.textContent).toMatch(/61\s310/)
    fireEvent.click(screen.getByRole('button', { name: 'stray_notes' }))
    await waitFor(() => expect(getTableRows).toHaveBeenCalledWith('stray_notes', '', expect.anything()))
    await screen.findByText('stray_notes 3')
    const hrefs = [...container.querySelectorAll('#table-stray_notes a')].map(a => a.getAttribute('href'))
    expect(hrefs).toEqual([
      recordHref('stray_notes', '3'),
      recordHref('event', '4021'),
      recordHref('stray_notes', '2'),
      recordHref('stray_notes', '1'),
    ])
    expect(screen.queryByText(/Show more/)).toBeNull()
  })

  it('pages by 10 with Show more: fetches below the last id until the rows run out', async () => {
    getTables.mockResolvedValue([stray])
    const all = Array.from({ length: 25 }, (_, i) => String(25 - i))
    getTableRows.mockImplementation(async (_t: string, before: string) => {
      const from = before ? all.indexOf(before) + 1 : 0
      return { rows: all.slice(from, from + 10).map(id => row(id)), total: 25 }
    })
    render(<Tables />)
    fireEvent.click(await screen.findByRole('button', { name: 'stray_notes' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Show more 15' }))
    await screen.findByText('stray_notes 6')
    expect(getTableRows).toHaveBeenLastCalledWith('stray_notes', '16')
    fireEvent.click(screen.getByRole('button', { name: 'Show more 5' }))
    await screen.findByText('stray_notes 1')
    expect(getTableRows).toHaveBeenLastCalledWith('stray_notes', '6')
    expect(screen.queryByText(/Show more/)).toBeNull()
  })

  describe('window', () => {
    const many: TableInfo[] = Array.from({ length: 11 }, (_, i) => ({
      table: 't' + String(i).padStart(2, '0'),
      owner: '',
      rows: 1,
      bytes: 1024,
    }))
    beforeEach(() => {
      getTables.mockResolvedValue(many)
      getTableRows.mockResolvedValue({ rows: [row('7')], total: 1 })
    })
    afterEach(() => {
      location.hash = ''
    })

    it('draws ten tables and the rest on Show more 1', async () => {
      const { container } = render(<Tables />)
      await screen.findByText('t00')
      expect(container.querySelectorAll('[id^="table-"]')).toHaveLength(10)
      fireEvent.click(screen.getByRole('button', { name: 'Show more 1' }))
      expect(container.querySelectorAll('[id^="table-"]')).toHaveLength(11)
    })

    it.each(['#table-t10', '#row-t10-7'])('opens the window to a table an anchor %s names past it', async hash => {
      location.hash = '#/patrol/feature/store/store' + hash
      const { container } = render(<Tables />)
      await screen.findByText('t00')
      expect(container.querySelector('#table-t10')).not.toBeNull()
    })
  })

  it('folds again after the block unmounts and mounts', async () => {
    getTables.mockResolvedValue([stray])
    getTableRows.mockResolvedValue({ rows: [row('3')], total: 1 })
    const first = render(<Tables />)
    fireEvent.click(await screen.findByRole('button', { name: 'stray_notes' }))
    await screen.findByText('stray_notes 3')
    first.unmount()
    render(<Tables />)
    const toggle = await screen.findByRole('button', { name: 'stray_notes' })
    expect(toggle.getAttribute('aria-expanded')).toBe('false')
    expect(screen.queryByText('stray_notes 3')).toBeNull()
  })

  describe('at wide', () => {
    const wide = () =>
      render(
        <PanelContext.Provider value={false}>
          <Tables />
        </PanelContext.Provider>,
      )
    beforeEach(() => {
      location.hash = '#/patrol/feature/store/store'
      getTables.mockResolvedValue([stray])
      getTableRows.mockResolvedValue({ rows: [row('3'), row('2')], total: 2 })
      getRecord.mockImplementation((table: string, id: string) =>
        Promise.resolve({ table, id, owner: '', fields: [], in: [] }),
      )
    })
    afterEach(() => {
      location.hash = ''
    })

    it('picks a row of an open table and shows its record on the right', async () => {
      const { container } = wide()
      fireEvent.click(await screen.findByRole('button', { name: 'stray_notes' }))
      const line = (await screen.findByText('stray_notes 2')).closest('[data-pick]')
      expect(line?.getAttribute('data-pick')).toBe('row-stray_notes-2')
      expect(container.querySelector('#row-stray_notes-3 a')?.getAttribute('href')).toBe(
        '#/patrol/feature/store/store#row-stray_notes-3',
      )
      if (!line) throw new Error('no row')
      fireEvent.click(line)
      expect(location.hash).toBe('#/patrol/feature/store/store#row-stray_notes-2')
      await waitFor(() => expect(getRecord).toHaveBeenCalledWith('stray_notes', '2', expect.anything()))
      expect(await screen.findByText('↑↓ move · Esc clears')).toBeTruthy()
    })

    it('opens the table a row anchor names', async () => {
      location.hash = '#/patrol/feature/store/store#row-stray_notes-3'
      wide()
      const toggle = await screen.findByRole('button', { name: 'stray_notes' })
      await waitFor(() => expect(toggle.getAttribute('aria-expanded')).toBe('true'))
      await waitFor(() => expect(getRecord).toHaveBeenCalledWith('stray_notes', '3', expect.anything()))
      fireEvent.click(toggle)
      expect(toggle.getAttribute('aria-expanded')).toBe('false')
    })
  })
})
