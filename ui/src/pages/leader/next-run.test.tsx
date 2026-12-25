import { act, cleanup, fireEvent, render, renderHook, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../../fixtures/test-board'
import { GridSpots, SpotCell } from '../../scene/spots'
import { FOREMAN } from './leader'
import {
  HOLD_S,
  LEAD_S,
  NextCards,
  leaderNextSpot,
  useNextClock,
  useNextSpot,
  viewsOf,
  working,
  type NextView,
} from './next-run'

import type { NextRun } from '../../api/web'

const NOW = 1_700_000_000

const run = (over: Partial<NextRun> = {}): NextRun => ({
  kind: 'job',
  name: 'stuck',
  does: 'Looks for stalls',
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

describe('viewsOf', () => {
  it('counts down only within 30 seconds of the planned start', () => {
    expect(viewsOf([run({ at: NOW + LEAD_S + 1 })], NOW)).toEqual([])
    expect(viewsOf([run({ at: NOW + LEAD_S })], NOW)).toMatchObject([{ state: 'counting', left: LEAD_S }])
  })

  it('shows no countdown for an entry with no planned start', () => {
    expect(viewsOf([run({ start: NOW - 3600, ended: NOW - 3599 })], NOW)).toEqual([])
  })

  it('says starting for a short while after the planned time', () => {
    expect(viewsOf([run({ at: NOW - 2 })], NOW)).toMatchObject([{ state: 'starting', left: 0 }])
    expect(viewsOf([run({ at: NOW - 60 })], NOW)).toEqual([])
  })

  it('stays while the run goes, counting its elapsed time', () => {
    expect(viewsOf([run({ at: NOW - 40, start: NOW - 20 })], NOW)).toMatchObject([{ state: 'running', left: 20 }])
    expect(working([run({ start: NOW - 20 })])).toBe(true)
  })

  it('keeps a run that ended in under a second for 5 seconds from its start, then goes', () => {
    const quick = run({ start: NOW - 2, ended: NOW - 2 })
    expect(viewsOf([quick], NOW)).toMatchObject([{ state: 'done' }])
    expect(viewsOf([quick], NOW + HOLD_S - 2)).toEqual([])
    expect(working([quick])).toBe(false)
  })

  it('goes as soon as a long run has ended', () => {
    expect(viewsOf([run({ start: NOW - 90, ended: NOW - 1 })], NOW)).toEqual([])
  })

  it('lists a run going first, then the nearest start', () => {
    const list = [run({ name: 'b', at: NOW + 20 }), run({ name: 'a', at: NOW + 5 }), run({ name: 'c', start: NOW - 3 })]
    expect(viewsOf(list, NOW).map(v => v.run.name)).toEqual(['c', 'a', 'b'])
  })
})

const board = (next: NextRun[]) =>
  testBoard({
    leaders: [{ role: FOREMAN, name: 'Foreknick', intake: true, slots: 0, used: 0, busy: 0, cards: [], next }],
  })

describe('leaderNextSpot', () => {
  it('gives no spot while nothing is near', () => {
    expect(leaderNextSpot(board([run({ at: NOW + 3600 })]), FOREMAN, NOW)).toBe(false)
  })

  it('draws the countdown and the name in the grid, the kind and what it does in the hover card', () => {
    const next = [run({ kind: 'deep', name: 'deep pass', does: 'Reads its zone', at: NOW + 20 })]
    render(<GridSpots spots={[leaderNextSpot(board(next), FOREMAN, NOW)]} />)
    const spot = screen.getByTestId('spot')
    expect(spot.textContent).toContain('0:20')
    expect(spot.textContent).toContain('Deep pass')
    fireEvent.focus(spot)
    act(() => void vi.advanceTimersByTime(0))
    const card = screen.getByRole('tooltip').textContent
    expect(card).toContain('deep · deep pass')
    expect(card).toContain('Reads its zone')
  })
})

describe('NextCards', () => {
  const view = (state: NextView['state'], left: number): NextView => ({
    run: run({ kind: 'job', name: 'stuck' }),
    state,
    left,
  })
  const inCell = (cols: number, v: NextView, rows = 2) =>
    render(
      <SpotCell.Provider value={{ rows, cols }}>
        <NextCards views={[v]} />
      </SpotCell.Provider>,
    )

  it('heads the spot with the run name, Next run and the clock when the cell is wide', () => {
    inCell(4, view('counting', 23))
    expect(screen.getByText('Stuck • Next run 0:23')).toBeTruthy()
    expect(screen.getByText('job · stuck')).toBeTruthy()
  })

  it('names a run once in the body when its kind equals its name', () => {
    inCell(4, { run: run({ kind: 'deep', name: 'deep' }), state: 'counting', left: 23 })
    expect(screen.getByText('deep')).toBeTruthy()
    expect(screen.queryByText('deep · deep')).toBeNull()
  })

  it('heads a narrow cell with the run name and puts the clock on its own row, never truncated', () => {
    for (const [v, text] of [
      [view('counting', 23), '0:23'],
      [view('starting', 0), 'starting 0:00'],
      [view('running', 408), 'running 6:48'],
    ] as const) {
      inCell(2, v)
      expect(screen.getByText('Stuck')).toBeTruthy()
      const clock = screen.getByText(text)
      expect(clock.className).not.toContain('truncate')
      expect(clock.className).toContain('whitespace-nowrap')
      cleanup()
    }
  })

  it('is a status named Next run, with a spinner only on a running run', () => {
    inCell(2, view('running', 408))
    expect(screen.getByRole('status', { name: 'Next run' }).querySelector('svg.animate-spin')).not.toBeNull()
    cleanup()
    inCell(2, view('counting', 23))
    expect(screen.getByRole('status', { name: 'Next run' }).querySelector('svg.animate-spin')).toBeNull()
  })

  it('shows the clock alone as the head of a one-row cell', () => {
    inCell(2, view('running', 408), 1)
    expect(screen.getByText('running 6:48')).toBeTruthy()
    expect(screen.queryByText('Stuck')).toBeNull()
  })
})

describe('useNextSpot', () => {
  it('sleeps while no run is near, then ticks once a start comes within the lead', () => {
    const b = board([run({ at: NOW + 100 })])
    let renders = 0
    const { result } = renderHook(() => {
      renders++
      return useNextSpot(b, FOREMAN)
    })
    act(() => {
      vi.advanceTimersByTime(60_000)
    })
    expect(renders).toBe(1)
    expect(result.current).toBe(false)
    act(() => {
      vi.advanceTimersByTime(10_000)
    })
    expect(result.current).toBeTruthy()
  })
})

describe('useNextClock', () => {
  it('reads a fresh time on the render a run appears on an idle page', () => {
    const idle = (): NextRun[] | undefined => undefined
    const { result, rerender } = renderHook(({ list }) => useNextClock(list), { initialProps: { list: idle() } })
    vi.setSystemTime((NOW + 600) * 1000)
    const list = [run({ start: NOW + 597 })]
    rerender({ list })
    const views = viewsOf(list, result.current)
    expect(views).toHaveLength(1)
    expect(views[0].state).toBe('running')
    expect(views[0].left).toBeGreaterThanOrEqual(0)
  })
})
