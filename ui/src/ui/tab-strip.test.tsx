import { act, fireEvent, render, screen } from '@testing-library/react'
import { useState } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { PanelContext } from '../lib/route'
import { updateTrail } from '../lib/update-trail'
import { freezeTrailClock } from '../test-clock'
import { TabStrip, type TabItem } from './tab-strip'

const tabs: TabItem[] = [
  { id: 'a', label: 'Alpha', count: 1 },
  { id: 'b', label: 'Beta', count: '' },
  { id: 'c', label: 'Gamma' },
]

function Harness({ onAnchor }: { onAnchor?: (a: string) => string | undefined }) {
  const [v, setV] = useState('a')
  return <TabStrip tabs={tabs} value={v} onChange={setV} onAnchor={onAnchor} label="Tabs" />
}

beforeEach(() => {
  Element.prototype.scrollIntoView = vi.fn()
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe() {}
      disconnect() {}
      unobserve() {}
    },
  )
})
afterEach(() => {
  location.hash = ''
  vi.unstubAllGlobals()
})

describe('TabStrip', () => {
  it('roves: one tab stop, arrows wrap, Home and End jump', () => {
    render(<Harness />)
    expect(screen.getByRole('tablist', { name: 'Tabs' })).toBeTruthy()
    const stops = () => screen.getAllByRole('button').filter(b => b.tabIndex === 0)
    expect(stops().map(b => b.getAttribute('aria-label'))).toEqual(['Alpha'])
    const press = (key: string) => fireEvent.keyDown(document.activeElement ?? document.body, { key })
    screen.getByRole('button', { name: 'Alpha' }).focus()
    press('ArrowRight')
    expect(stops().map(b => b.getAttribute('aria-label'))).toEqual(['Beta'])
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Beta' }))
    press('End')
    expect(stops().map(b => b.getAttribute('aria-label'))).toEqual(['Gamma'])
    press('ArrowRight')
    expect(stops().map(b => b.getAttribute('aria-label'))).toEqual(['Alpha'])
    press('ArrowLeft')
    expect(stops().map(b => b.getAttribute('aria-label'))).toEqual(['Gamma'])
    press('Home')
    expect(stops().map(b => b.getAttribute('aria-label'))).toEqual(['Alpha'])
  })

  it('only focuses a tab by the arrows in Bridge, and leaves the arrow at an end to the page', () => {
    render(
      <PanelContext.Provider value={false}>
        <Harness />
      </PanelContext.Provider>,
    )
    const press = (key: string) => fireEvent.keyDown(document.activeElement ?? document.body, { key })
    const at = () => document.activeElement?.getAttribute('aria-label')
    const open = () => document.querySelector('[role="tablist"] [aria-current]')?.getAttribute('aria-label')
    screen.getByRole('button', { name: 'Alpha' }).focus()
    expect(press('ArrowLeft')).toBe(true)
    expect(press('ArrowRight')).toBe(false)
    expect([at(), open()]).toEqual(['Beta', 'Alpha'])
    press('End')
    expect(press('ArrowRight')).toBe(true)
    expect([at(), open()]).toEqual(['Gamma', 'Alpha'])
    fireEvent.click(document.activeElement ?? document.body)
    expect(open()).toBe('Gamma')
  })

  it('reserves the count slot for an empty count and none without the field', () => {
    render(<Harness />)
    const slot = (name: string) => screen.getByRole('button', { name }).querySelector('.tabular-nums')
    expect(slot('Alpha')?.className).toContain('min-w-[2ch]')
    expect(slot('Beta')?.className).toContain('min-w-[2ch]')
    expect(slot('Gamma')).toBeNull()
  })

  it('switches to the tab an anchor names', () => {
    location.hash = '#/x#row'
    render(<Harness onAnchor={a => (a === 'row' ? 'c' : undefined)} />)
    expect(screen.getByRole('button', { name: 'Gamma' }).getAttribute('aria-current')).toBe('true')
  })

  it('ignores an anchor no tab owns', () => {
    location.hash = '#/x#row'
    render(<Harness onAnchor={() => undefined} />)
    expect(screen.getByRole('button', { name: 'Alpha' }).getAttribute('aria-current')).toBe('true')
  })

  it('fades only the hiding edge', () => {
    const w = vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockReturnValue(500)
    const c = vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(200)
    render(<Harness />)
    const mask = screen.getByRole('tablist').style.maskImage
    w.mockRestore()
    c.mockRestore()
    expect(mask).toMatch(
      /^linear-gradient\(to right, rgb\(0, 0, 0\), rgb\(0, 0, 0\) calc\(100% - 1\.5rem\), transparent\)$/,
    )
  })

  it('notes a changed edge flag only in the update trail', () => {
    freezeTrailClock()
    const noted = () => Number(updateTrail().split('useEdges×')[1]?.split(',')[0] ?? 0)
    const runs: (() => void)[] = []
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(run: () => void) {
          runs.push(run)
        }
        observe() {}
        disconnect() {}
      },
    )
    const fire = () => runs.forEach(run => run())
    const w = vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockReturnValue(0)
    render(<Harness />)
    const before = noted()
    act(fire)
    expect(noted()).toBe(before)
    w.mockReturnValue(500)
    act(fire)
    act(fire)
    expect(noted()).toBe(before + 1)
    w.mockRestore()
  })

  it('keeps the selected tab in view by scrolling only the strip', () => {
    const runs: (() => void)[] = []
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(run: () => void) {
          runs.push(run)
        }
        observe() {}
        disconnect() {}
      },
    )
    render(<Harness />)
    const strip = screen.getByRole('tablist')
    strip.style.scrollPaddingLeft = '24px'
    const rect = (left: number, right: number) => () => new DOMRect(left, 0, right - left, 0)
    strip.getBoundingClientRect = rect(0, 200)
    const tab = screen.getByRole('button', { name: 'Alpha' })
    const after = (left: number, right: number) => {
      tab.getBoundingClientRect = rect(left, right)
      strip.scrollLeft = 100
      act(() => runs.forEach(run => run()))
      return strip.scrollLeft
    }
    expect(after(-50, 10)).toBe(26)
    expect(after(220, 280)).toBe(204)
    expect(after(50, 110)).toBe(100)
    expect(Element.prototype.scrollIntoView).not.toHaveBeenCalled()
  })

  it('draws no fade without overflow', () => {
    render(<Harness />)
    expect(screen.getByRole('tablist').style.maskImage).toBeFalsy()
  })
})
