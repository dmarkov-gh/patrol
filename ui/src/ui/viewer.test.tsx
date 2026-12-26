// @vitest-environment jsdom
import { cleanup, createEvent, fireEvent, render, screen } from '@testing-library/react'
import { useState } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { Viewer } from './viewer'
import { PanelContext } from '../lib/route'

import type { Attachment } from '../lib/types'

const shot = (name: string, more: Partial<Attachment> = {}): Attachment => ({
  kind: 'image',
  url: '/' + name,
  name,
  ...more,
})

const grouped = (caption: string, view: string, width: number, row: number) =>
  shot(`${caption} ${view} ${width} ${row}`, { caption, view, width, row })

const ITEMS = [
  grouped('Before', 'issues', 1280, 1),
  grouped('Variant A', 'issues', 1280, 1),
  grouped('Before', 'issues', 390, 1),
  grouped('Variant A', 'issues', 390, 1),
  grouped('Before', 'issues', 1280, 2),
  shot('upload.png'),
]

const closed = vi.fn()

function Open({ start = 1, items = ITEMS }: { start?: number; items?: Attachment[] }) {
  const [n, setN] = useState(start)
  return (
    <PanelContext.Provider value={false}>
      <Viewer items={items} n={n} onStep={setN} onClose={closed} />
    </PanelContext.Provider>
  )
}

const at = () => screen.getByRole('dialog').getAttribute('aria-label')
const press = (name: string) => fireEvent.click(screen.getByRole('button', { name }))
const key = (code: string) => fireEvent.keyDown(screen.getByRole('dialog'), { code, key: code })
const stage = () => screen.getByRole('dialog').querySelector('.overflow-auto') ?? document.body

function swipe(from: Element, dx: number, dy = 0, fingers = 1) {
  const touches = Array.from({ length: fingers }, () => ({ clientX: 200, clientY: 200 }))
  fireEvent.touchStart(from, { touches })
  const end = createEvent.touchEnd(from, { touches: [], changedTouches: [{ clientX: 200 + dx, clientY: 200 + dy }] })
  fireEvent(from, end)
  return end.defaultPrevented
}

afterEach(() => {
  cleanup()
  localStorage.clear()
  closed.mockClear()
})

describe('swipe', () => {
  it('steps on a horizontal swipe without a zoom or a close', () => {
    render(<Open />)
    expect(swipe(screen.getByRole('img'), -90, 10)).toBe(true)
    expect(at()).toBe(ITEMS[1].name)
    swipe(stage(), 90)
    expect(at()).toBe(ITEMS[0].name)
    expect(screen.getByRole('img').className).toContain('cursor-zoom-in')
    expect(closed).not.toHaveBeenCalled()
  })

  it.each([
    ['a vertical move', () => swipe(screen.getByRole('img'), -90, 80)],
    ['two fingers', () => swipe(screen.getByRole('img'), -90, 0, 2)],
    ['a zoomed image', () => (fireEvent.click(screen.getByRole('img')), swipe(screen.getByRole('img'), -90))],
    [
      'a block that scrolls sideways',
      () => {
        const img = screen.getByRole('img')
        img.style.overflowX = 'auto'
        Object.defineProperty(img, 'scrollWidth', { value: 500 })
        swipe(img, -90)
      },
    ],
  ])('stays on %s', (_, act) => {
    render(<Open />)
    act()
    expect(at()).toBe(ITEMS[0].name)
  })
})

describe('sets', () => {
  it('switches inside one row, view and width by a press or a digit', () => {
    render(<Open />)
    expect(screen.getByRole('group', { name: 'Variant' }).children).toHaveLength(2)
    press('Variant A')
    expect(at()).toBe(ITEMS[1].name)
    key('Digit1')
    expect(at()).toBe(ITEMS[0].name)
    key('Digit3')
    expect(at()).toBe(ITEMS[0].name)
  })

  it('keeps the variant when the width changes', () => {
    render(<Open start={2} />)
    key('KeyW')
    expect(at()).toBe(ITEMS[3].name)
  })

  it('stays side by side over a step, which leaves the set', () => {
    render(<Open />)
    press('Side by side')
    expect(screen.getAllByRole('img')).toHaveLength(2)
    press('Next')
    expect(at()).toBe(ITEMS[2].name)
    expect(screen.getAllByRole('img')).toHaveLength(2)
    screen.getByRole('button', { name: 'Open Variant A' }).focus()
    press('Open Variant A')
    expect(at()).toBe(ITEMS[3].name)
    expect(screen.getAllByRole('img')).toHaveLength(1)
    expect(screen.getByRole('dialog').contains(document.activeElement)).toBe(true)
  })

  it('shows each set once side by side when their shots alternate', () => {
    const items = [ITEMS[0], ITEMS[2], ITEMS[1], ITEMS[3]]
    render(<Open items={items} />)
    press('Side by side')
    press('Next')
    expect(at()).toBe(items[1].name)
    expect(screen.getByRole('button', { name: 'Next' }).getAttribute('aria-disabled')).toBe('true')
    press('Previous')
    expect(at()).toBe(items[0].name)
  })

  it('leaves a pinched page free to pan', () => {
    vi.stubGlobal('visualViewport', Object.assign(new EventTarget(), { scale: 2 }))
    render(<Open />)
    expect(stage().className).not.toContain('touch-pan-y')
    vi.unstubAllGlobals()
  })

  it('draws no set controls for an item without a view', () => {
    render(<Open start={6} />)
    expect(screen.queryByRole('group')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Side by side' })).toBeNull()
    expect(screen.queryByText('View:')).toBeNull()
  })
})
