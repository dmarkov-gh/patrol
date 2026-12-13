import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { Load, loadSeries } from './load'

import type { LoadPoint, MachineView } from '../../sdk'

const runMock = vi.hoisted(() => vi.fn(async () => true))
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), run: runMock }))

afterEach(cleanup)

const GIB = 1 << 30
const point = (at: number, p: number, s: number): LoadPoint => ({
  at,
  host: true,
  tiers: [
    { label: 'P', active: p },
    { label: 'S', active: s },
  ],
  ram_used: 8 * GIB,
  ram_total: 16 * GIB,
  swap_used: GIB,
  swap_total: 4 * GIB,
  cpu_temp: 55,
  sys_power: 12,
})

const view: MachineView = {
  samples: [point(1000, 0.5, 0.1), { at: 1060, host: false }, point(1120, 0.9, 0.2)],
  now: [
    {
      pid: 1,
      cpu: 120,
      rss: GIB,
      command: 'node vitest run',
      owner: 'item',
      item: 7,
      step: 'checks',
      session: 'item:7:checker:1',
    },
    { pid: 2, cpu: 30, rss: GIB, footprint: GIB / 2, command: 'patrol run', owner: 'patrol' },
    { pid: 3, cpu: 10, rss: GIB, command: 'Slack' },
    { pid: 4, cpu: 5, rss: GIB, command: 'DEMO-5 runner', owner: 'DEMO-5' },
  ],
  worst: {
    at: 1060,
    cpu: 80,
    procs: [
      {
        pid: 9,
        cpu: 300,
        rss: GIB,
        footprint: 19 * GIB,
        over: true,
        command: 'go test',
        owner: 'item',
        item: 8,
        step: 'code',
        session: 's8',
      },
    ],
  },
}

describe('Load', () => {
  it('draws a chart per tier label with a gap, and memory, swap, temperature and power', () => {
    expect(loadSeries(view.samples).map(s => s.key)).toEqual(['cpu-P', 'cpu-S', 'ram', 'swap', 'temp', 'power'])
    expect(loadSeries(view.samples)[0].points).toEqual([0.5, undefined, 0.9])
    const { container } = render(<Load view={view} />)
    expect(container.querySelectorAll('[data-series]')).toHaveLength(6)
    expect(container.querySelector('[data-series="cpu-P"]')?.textContent).toContain('90%')
    expect(container.querySelector('[data-series="power"]')?.textContent).toContain('12.0 W')
  })

  it('lists the processes now and of the worst minute, linking item and step', () => {
    const { container } = render(<Load view={view} />)
    expect(screen.getByText('Worst minute')).toBeTruthy()
    expect(container.textContent).toContain('80% CPU')
    const row = container.querySelector('[data-proc="1"]')
    const links = [...(row?.querySelectorAll('a') ?? [])].map(a => a.getAttribute('href'))
    expect(links.some(h => h?.endsWith('/record/item/7'))).toBe(true)
    expect(links.some(h => h?.endsWith('/record/session/item%3A7%3Achecker%3A1'))).toBe(true)
    expect(container.querySelector('[data-proc="2"]')?.textContent).toContain('patrol')
    expect(container.querySelector('[data-proc="3"] a')).toBeNull()
    expect(container.querySelector('[data-proc="4"] a')?.getAttribute('href')).toContain('DEMO-5')
  })

  it('shows footprint beside RSS, says when it is unread and marks a row over the limit', () => {
    const { container } = render(<Load view={view} />)
    const row = (pid: number) => container.querySelector(`[data-proc="${pid}"]`)
    expect(row(2)?.textContent).toContain('footprint 512 MiB')
    expect(row(2)?.textContent).toContain('RSS 1.0 GiB')
    expect(row(1)?.textContent).toContain('footprint unreadable')
    expect(row(2)?.hasAttribute('data-over')).toBe(false)
    expect(row(9)?.textContent).toContain('footprint 19.0 GiB')
    expect(row(9)?.textContent).toContain('RSS 1.0 GiB')
    expect(row(9)?.hasAttribute('data-over')).toBe(true)
    expect(row(9)?.querySelector('.text-fail')?.textContent).toContain('19.0 GiB')
  })

  it('is one line without samples', () => {
    const { container } = render(<Load view={{ samples: [], now: [] }} />)
    expect(container.textContent).toContain('No samples yet')
    expect(container.querySelector('[data-series]')).toBeNull()
  })

  it('says the board holds no load data', () => {
    const { container } = render(<Load />)
    expect(container.textContent).toContain('no load data')
    expect(container.querySelector('[data-series], [data-proc]')).toBeNull()
  })

  it('posts profile-capture from the Load head, with and without samples', async () => {
    render(<Load view={{ samples: [], now: [] }} />)
    expect(screen.getByRole('button', { name: /Profile CPU/ })).toBeTruthy()
    cleanup()
    render(<Load view={view} />)
    fireEvent.click(screen.getByRole('button', { name: /Profile CPU/ }))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('profile-capture', undefined))
  })
})
