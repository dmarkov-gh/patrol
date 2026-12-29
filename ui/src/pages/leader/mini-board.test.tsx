import { act, cleanup, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { FOREMAN, INSPECTOR, STEWARD } from './leader'
import { capCount, MiniBoard, rowsOf } from './mini-board'

import type { StepperGroup } from './board'

afterEach(cleanup)

const rows = [
  { label: 'Your move', n: 1, tone: 'you' as const },
  { label: 'In work', n: 2, tone: 'work' as const },
  { label: 'Queued', n: 0 },
]

describe('MiniBoard', () => {
  it.each([
    [STEWARD, '#/issues/board'],
    [FOREMAN, '#/tasks/board'],
    [INSPECTOR, '#/reviews/board'],
  ])('opens the Board of %s', (role, to) => {
    render(<MiniBoard role={role} rows={rows} />)
    expect(screen.getByRole('link').getAttribute('href')).toBe(to)
  })

  it('opens `to` in place of the leader’s Board', () => {
    render(<MiniBoard role={FOREMAN} rows={rows} to="#/task/K-1/parts" />)
    expect(screen.getByRole('link').getAttribute('href')).toBe('#/task/K-1/parts')
  })

  it('shows each group with its count and no `+N in work`', () => {
    render(<MiniBoard role={FOREMAN} rows={rows} />)
    expect(screen.getAllByText('In work')[0].nextElementSibling?.textContent).toBe('2')
    expect(screen.queryByText(/\+\d+ in work/)).toBeNull()
    expect(screen.queryByText('Open board')).toBeNull()
  })

  it('carries the hover statistics: notes and counts, no refs, opening leftwards', () => {
    render(<MiniBoard role={FOREMAN} rows={rows} />)
    const tip = screen.getByRole('tooltip')
    expect(tip.textContent).toContain('In work · 2')
    expect(tip.textContent).not.toContain('slots')
    expect(tip.textContent).not.toContain('#8')
    expect(tip.classList.contains('right-full')).toBe(true)
    expect(tip.classList.contains('top-0')).toBe(true)
    expect(tip.classList.contains('top-full')).toBe(false)
    expect(tip.classList.contains('@max-[480px]:bottom-full')).toBe(true)
    expect(tip.classList.contains('@max-[480px]:top-auto')).toBe(true)
    expect(tip.classList.contains('@max-[480px]:top-full')).toBe(false)
    expect(tip.classList.contains('w-max')).toBe(true)
    expect(tip.classList.contains('w-56')).toBe(false)
  })

  it('says there is nothing on the Board with no item', () => {
    render(<MiniBoard role={STEWARD} rows={[{ label: 'In work', n: 0 }]} />)
    expect(screen.getAllByText('Nothing on the Board').length).toBeGreaterThan(0)
    expect(screen.getByRole('link').getAttribute('href')).toBe('#/issues/board')
    expect(screen.queryByText(/\+\d+ in work/)).toBeNull()
  })

  it('flashes once on a changed count, never on mount, a first fill or another Board', () => {
    vi.useFakeTimers()
    const flash = () => screen.getByRole('link').getAttribute('data-flash')
    const at = (yours: number, work: number, closed: number, to?: string) => (
      <MiniBoard
        role={FOREMAN}
        to={to}
        rows={[
          { id: 'yours', label: 'Your move', n: yours },
          { id: 'work', label: 'In work', n: work },
          { id: 'closed', label: 'Closed', n: closed },
        ]}
      />
    )
    const { rerender } = render(<MiniBoard role={FOREMAN} />)
    rerender(at(0, 1, 0))
    expect(flash()).toBeNull()
    rerender(at(0, 1, 0))
    expect(flash()).toBeNull()
    rerender(at(0, 2, 0))
    expect(flash()).toBe('work')
    act(() => {
      vi.advanceTimersByTime(999)
    })
    expect(flash()).toBeNull()
    rerender(at(1, 3, 1))
    expect(flash()).toBe('you')
    rerender(at(1, 2, 2))
    expect(flash()).toBe('done')
    rerender(at(1, 1, 2))
    expect(flash()).toBe('idle')
    rerender(at(2, 1, 2, '#/task/K-1/parts'))
    expect(flash()).toBeNull()
    vi.useRealTimers()
  })

  it('draws no row at all without rows', () => {
    render(<MiniBoard role={STEWARD} />)
    expect(screen.getByText('Nothing on the Board')).toBeTruthy()
  })
})

describe('MiniBoard icon rows', () => {
  it('draws an icon for a row with an id and keeps the word in title and aria-label', () => {
    const { container } = render(<MiniBoard role={FOREMAN} rows={[{ id: 'yours', label: 'Your move', n: 3 }]} />)
    const row = container.querySelector('[title="Your move"]')
    expect(row?.getAttribute('aria-label')).toBe('Your move')
    expect(row?.querySelector('svg.lucide-hand')).not.toBeNull()
    expect(row?.textContent).toBe('3')
  })

  it('keeps the word for a row without an id', () => {
    const { container } = render(<MiniBoard role={FOREMAN} rows={[{ label: 'Queued', n: 1 }]} />)
    expect(container.querySelector('a > span svg')).toBeNull()
    expect(screen.getAllByText('Queued').length).toBeGreaterThan(0)
  })

  it('caps the count in the row and the tip', () => {
    render(<MiniBoard role={FOREMAN} rows={[{ label: 'Queued', n: 120 }]} />)
    expect(screen.getByRole('tooltip').textContent).toContain('Queued · 99+')
    expect(screen.getAllByText('99+').length).toBeGreaterThan(0)
  })
})

describe('capCount', () => {
  it.each([
    [99, '99'],
    [100, '99+'],
  ])('%i → %s', (n, want) => {
    expect(capCount(n)).toBe(want)
  })
})

describe('rowsOf', () => {
  it('maps a group to a row with its tone, its count note', () => {
    const g = (id: StepperGroup['id'], over: Partial<StepperGroup> = {}): StepperGroup => ({
      id,
      title: id,
      n: 1,
      body: null,
      ...over,
    })
    expect(
      rowsOf([g('yours'), g('work', { count: '1/4', refs: ['#1'] }), g('queued'), g('closed', { tone: 'idle' })]),
    ).toEqual([
      { id: 'yours', label: 'yours', n: 1, tone: 'you', note: undefined },
      { id: 'work', label: 'work', n: 1, tone: 'work', note: '1/4' },
      { id: 'queued', label: 'queued', n: 1, tone: undefined, note: undefined },
      { id: 'closed', label: 'closed', n: 1, tone: 'idle', note: undefined },
    ])
  })
})
