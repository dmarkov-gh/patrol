import { cleanup, fireEvent, render, renderHook, screen } from '@testing-library/react'
import { Blocks } from 'lucide-react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { NavRow } from './nav-row'
import { followsFocus, PairContext, useWideSync, type Pair } from './wide-link'

const route = vi.hoisted(() => ({ openWide: vi.fn(), replaceRoute: vi.fn() }))
vi.mock('../lib/route', async orig => ({ ...(await orig<typeof import('../lib/route')>()), ...route }))
vi.mock('../lib/api', () => ({ beaconWide: vi.fn(), reportWide: vi.fn() }))

const paired = (wideRoute = ''): Pair => ({ paired: true, wideRoute })

beforeEach(() => {
  route.openWide.mockClear()
  route.replaceRoute.mockClear()
})

afterEach(cleanup)

describe('useWideSync', () => {
  it('keeps a task page in the panel and opens it wide', () => {
    renderHook(() => useWideSync(paired('tasks'), ['task', 'K-1'], ''))
    expect(route.openWide).toHaveBeenCalledWith('task', 'K-1')
    expect(route.replaceRoute).not.toHaveBeenCalled()
  })

  it('opens nothing while the wide tab already shows the task', () => {
    for (const shown of ['task/K-1', 'task/K-1/changes', 'task/K-1/files/x.md']) {
      renderHook(() => useWideSync(paired(shown), ['task', 'K-1'], ''))
    }
    expect(route.openWide).not.toHaveBeenCalled()
  })

  it('opens another task wide', () => {
    renderHook(() => useWideSync(paired('task/K-10'), ['task', 'K-1'], ''))
    expect(route.openWide).toHaveBeenCalledWith('task', 'K-1')
  })

  it('still sends a review back to its main page', () => {
    renderHook(() => useWideSync(paired(), ['reviews', '1'], ''))
    expect(route.openWide).toHaveBeenCalledWith('reviews', '1')
    expect(route.replaceRoute).toHaveBeenCalledWith('reviews')
  })

  it('leaves the wide tab on its task when the panel goes back to Tasks', () => {
    const { rerender } = renderHook(({ r }) => useWideSync(paired('task/K-1'), r, ''), {
      initialProps: { r: ['task', 'K-1'] },
    })
    rerender({ r: ['tasks'] })
    expect(route.openWide).not.toHaveBeenCalled()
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
