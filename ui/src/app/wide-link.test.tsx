import { cleanup, fireEvent, render, renderHook, screen } from '@testing-library/react'
import { Blocks } from 'lucide-react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { NavRow } from './nav-row'
import { followsFocus, goHash, PairContext, useWideClicks, useWideReport, useWideSync, type Pair } from './wide-link'

const route = vi.hoisted(() => ({ go: vi.fn(), openWide: vi.fn(), replaceRoute: vi.fn() }))
vi.mock('../lib/route', async orig => ({ ...(await orig<typeof import('../lib/route')>()), ...route }))
const api = vi.hoisted(() => ({ beaconWide: vi.fn(), reportWide: vi.fn(), isDry: () => false }))
vi.mock('../lib/api', () => api)

const paired = (wideRoute = ''): Pair => ({ paired: true, wideRoute })

const follow = (wideRoute: string, r: string[], on = true) =>
  renderHook(({ on, w, r, a }) => useWideSync({ paired: on, wideRoute: w }, r, a), {
    initialProps: { on, w: wideRoute, r, a: '' },
  })

beforeEach(() => {
  route.go.mockClear()
  route.openWide.mockClear()
  route.replaceRoute.mockClear()
})

afterEach(cleanup)

describe('useWideSync', () => {
  it('moves the panel to a page picked in the wide tab', () => {
    for (const [from, to, want] of [
      ['tasks', 'task/K-1', ['task', 'K-1']],
      ['', 'task/K-1/changes', ['task', 'K-1']],
      ['issues', 'issues/issue/5', ['issues', 'issue', '5']],
      ['reviews', 'reviews/1', ['reviews', '1']],
      ['task/K-1', 'tasks', ['tasks']],
    ] as const) {
      const r = from.startsWith('task/') ? ['task', 'K-1'] : [from || 'tasks']
      const { rerender } = follow(from, r)
      rerender({ on: true, w: to, r, a: '' })
      expect(route.go).toHaveBeenLastCalledWith(...want)
    }
    expect(route.openWide).not.toHaveBeenCalled()
  })

  it('moves nothing on a block view, an empty or unchanged page, or a tab of the shown task', () => {
    for (const [from, to] of [
      ['task/K-1', 'task/K-1'],
      ['tasks', 'patrol/garage'],
      ['patrol/garage', 'patrol'],
      ['task/K-1', ''],
      ['task/K-1', 'task/K-1/changes'],
    ]) {
      const { rerender } = follow(from, ['tasks'])
      route.go.mockClear()
      rerender({ on: true, w: to, r: ['tasks'], a: '' })
      expect(route.go).not.toHaveBeenCalled()
    }
  })

  it('opens a panel page wide and keeps it', () => {
    const { rerender } = follow('tasks', ['tasks'])
    for (const r of [['reviews', '1'], ['issues', 'issue', '5'], ['issues']]) {
      rerender({ on: true, w: 'tasks', r, a: '' })
      expect(route.openWide).toHaveBeenLastCalledWith(...r)
    }
    expect(route.replaceRoute).not.toHaveBeenCalled()
  })

  it('opens nothing while the wide tab is on the page, unless an anchor names a block of it', () => {
    for (const shown of ['task/K-1', 'task/K-1/changes']) {
      const { rerender } = follow(shown, ['tasks'])
      rerender({ on: true, w: shown, r: ['task', 'K-1'], a: '' })
    }
    expect(route.openWide).not.toHaveBeenCalled()
    const { rerender } = follow('patrol', ['patrol'])
    rerender({ on: true, w: 'patrol', r: ['patrol'], a: 'patrol-engine' })
    expect(route.openWide).toHaveBeenCalledWith('patrol#patrol-engine')
  })

  it("lets the wide tab's page win when pairing starts", () => {
    const { rerender } = follow('', ['reviews', '1'], false)
    rerender({ on: true, w: 'task/K-1', r: ['reviews', '1'], a: '' })
    expect(route.go).toHaveBeenCalledWith('task', 'K-1')
    expect(route.openWide).not.toHaveBeenCalled()
  })

  it('ignores a late report of a page the panel left', () => {
    const { rerender } = follow('tasks', ['tasks'])
    rerender({ on: true, w: 'tasks', r: ['task', 'K-1'], a: '' })
    rerender({ on: true, w: 'tasks', r: ['tasks'], a: '' })
    expect(route.openWide.mock.calls).toEqual([['task', 'K-1'], ['tasks']])
    rerender({ on: true, w: 'task/K-1', r: ['tasks'], a: '' })
    rerender({ on: true, w: 'tasks', r: ['tasks'], a: '' })
    expect(route.go).not.toHaveBeenCalled()
  })

  it('reports the start page as tasks', () => {
    history.replaceState(null, '', '/?wide')
    renderHook(() => useWideReport([], false, true))
    expect(api.reportWide).toHaveBeenCalledWith(expect.any(String), 'tasks')
    cleanup()
    history.replaceState(null, '', '/')
  })
})

describe('a block view', () => {
  afterEach(() => history.replaceState(null, '', '/'))

  it('opens wide only', () => {
    renderHook(() => useWideClicks(true))
    render(<a href="#/patrol/garage">link</a>)
    expect(fireEvent.click(screen.getByRole('link'))).toBe(false)
    goHash('#/patrol/garage', true)
    expect(location.hash).toBe('')
    expect(route.openWide.mock.calls).toEqual([
      ['patrol', 'garage'],
      ['patrol', 'garage'],
    ])
  })

  it('reached by the panel route opens wide and returns to Patrol', () => {
    follow('tasks', ['patrol', 'garage'])
    expect(route.openWide).toHaveBeenCalledWith('patrol', 'garage')
    expect(route.replaceRoute).toHaveBeenCalledWith('patrol')
  })
})

describe('NavRow in a paired panel', () => {
  const row = (to: string[], anchor: string | undefined, pair: Pair) =>
    render(
      <PairContext.Provider value={pair}>
        <NavRow to={to} anchor={anchor} icon={Blocks} label="Row" note="note" />
      </PairContext.Provider>,
    )

  it('opens the wide tab at the block from an anchor row on a main page', () => {
    row(['patrol'], 'patrol-engine', paired('patrol'))
    const clicked = fireEvent.click(screen.getByRole('link'))
    expect(route.openWide).toHaveBeenCalledWith('patrol#patrol-engine')
    expect(clicked).toBe(false)
  })

  it('collapses a shown block row and links a hidden one to its block', () => {
    const block = (wideRoute: string) =>
      render(
        <PairContext.Provider value={paired(wideRoute)}>
          <NavRow to={['patrol', 'garage']} icon={Blocks} label="Row" note="note" block />
        </PairContext.Provider>,
      )
    block('patrol/garage')
    expect(screen.getByRole('link').getAttribute('href')).toBe('#/patrol')
    expect(fireEvent.click(screen.getByRole('link'))).toBe(false)
    expect(route.openWide).toHaveBeenCalledWith('patrol')
    cleanup()
    block('patrol')
    expect(screen.getByRole('link').getAttribute('href')).toBe('#/patrol/garage')
  })

  it('keeps the link of every other row', () => {
    row(['patrol', 'feature', 'prompts'], 'x', paired('patrol'))
    expect(fireEvent.click(screen.getByRole('link'))).toBe(true)
    cleanup()
    row(['patrol'], 'patrol-engine', { paired: false, wideRoute: '' })
    expect(fireEvent.click(screen.getByRole('link'))).toBe(true)
    expect(route.openWide).not.toHaveBeenCalled()
  })
})

describe('followsFocus', () => {
  it('follows a task focus while paired', () => {
    expect(followsFocus(true, 'task/K-1')).toBe(true)
    for (const f of ['patrol', 'reviews/1', '', undefined]) expect(followsFocus(true, f)).toBe(false)
  })

  it('always follows unpaired', () => {
    for (const f of ['task/K-1', 'patrol', '', undefined]) expect(followsFocus(false, f)).toBe(true)
  })
})
