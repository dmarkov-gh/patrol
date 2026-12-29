import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { updateTrail } from '../lib/update-trail'
import { Fold } from './fold'

let height = 100
const scrollIntoView = vi.fn()

beforeEach(() => {
  localStorage.clear()
  height = 100
  scrollIntoView.mockClear()
  Object.defineProperty(HTMLElement.prototype, 'scrollHeight', { configurable: true, get: () => height })
  Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', { configurable: true, value: scrollIntoView })
})
afterEach(cleanup)

const body = (c: HTMLElement) => c.querySelector<HTMLElement>('[data-fold]')

describe('Fold', () => {
  it('renders a short text whole with no control', () => {
    const { container } = render(<Fold>short</Fold>)
    expect(screen.queryByRole('button')).toBeNull()
    expect(body(container)?.dataset.fold).toBe('whole')
    expect(body(container)?.style.maxHeight).toBe('')
  })

  it('clips a long text and expands and collapses it', () => {
    height = 500
    const { container } = render(<Fold>long</Fold>)
    expect(body(container)?.dataset.fold).toBe('clipped')
    expect(body(container)?.style.maxHeight).toBe('240px')
    fireEvent.click(screen.getByRole('button', { name: 'Show all' }))
    const less = screen.getByRole('button', { name: 'Show less' })
    expect(less.getAttribute('aria-expanded')).toBe('true')
    expect(body(container)?.dataset.fold).toBe('whole')
    fireEvent.click(less)
    expect(body(container)?.dataset.fold).toBe('clipped')
    expect(screen.getByRole('button', { name: 'Show all' }).getAttribute('aria-expanded')).toBe('false')
  })

  it('folds at a shorter clip a text the default leaves whole', () => {
    height = 250
    const { container, rerender } = render(<Fold>text</Fold>)
    expect(body(container)?.dataset.fold).toBe('whole')
    rerender(<Fold clip={120}>text</Fold>)
    expect(body(container)?.style.maxHeight).toBe('120px')
    rerender(<Fold>text</Fold>)
    expect(body(container)?.dataset.fold).toBe('whole')
  })

  const heightByFold = (whole: () => number, clipped: () => number) =>
    Object.defineProperty(HTMLElement.prototype, 'scrollHeight', {
      configurable: true,
      get(this: HTMLElement) {
        return this.dataset.fold === 'clipped' ? clipped() : whole()
      },
    })

  it('stays clipped when clipping itself shortens the text below the threshold', () => {
    heightByFold(
      () => 340,
      () => 300,
    )
    const { container, rerender } = render(<Fold>text</Fold>)
    rerender(<Fold>text</Fold>)
    rerender(<Fold>text</Fold>)
    expect(body(container)?.dataset.fold).toBe('clipped')
    expect(screen.getByRole('button', { name: 'Show all' })).toBeTruthy()
  })

  it('unfolds a held text once its content shrinks', () => {
    let whole = 340
    let clipped = 300
    heightByFold(
      () => whole,
      () => clipped,
    )
    const { container, rerender } = render(<Fold>text</Fold>)
    whole = clipped = 100
    rerender(<Fold>less</Fold>)
    expect(body(container)?.dataset.fold).toBe('whole')
    expect(screen.queryByRole('button')).toBeNull()
    whole = clipped = 310
    rerender(<Fold>more</Fold>)
    expect(body(container)?.dataset.fold).toBe('whole')
  })

  it('names the row count on Show all and insets the button, Show less stays bare', () => {
    height = 500
    render(
      <Fold count={12} inset>
        long
      </Fold>,
    )
    const all = screen.getByRole('button', { name: 'Show all 12' })
    expect(all.className).toContain('px-3')
    fireEvent.click(all)
    expect(screen.getByRole('button', { name: 'Show less' })).toBeTruthy()
  })

  it('notes only a changed long', () => {
    vi.useFakeTimers()
    vi.advanceTimersByTime(10_000)
    const { rerender } = render(<Fold>short</Fold>)
    expect(updateTrail()).toBe('')
    height = 500
    rerender(<Fold>long</Fold>)
    expect(updateTrail()).toBe('Fold×1')
    rerender(<Fold>longer</Fold>)
    expect(updateTrail()).toBe('Fold×1')
    vi.useRealTimers()
  })

  it('resets to clipped after a remount', () => {
    height = 500
    const first = render(<Fold>long</Fold>)
    fireEvent.click(screen.getByRole('button', { name: 'Show all' }))
    expect(body(first.container)?.dataset.fold).toBe('whole')
    first.unmount()
    const again = render(<Fold>long</Fold>)
    expect(body(again.container)?.dataset.fold).toBe('clipped')
  })

  it('scrolls the top into view on Show less only when it is above the viewport', () => {
    height = 500
    const { container } = render(<Fold>long</Fold>)
    const outer = container.querySelector('div')
    if (!outer) throw new Error('no fold')
    fireEvent.click(screen.getByRole('button', { name: 'Show all' }))
    outer.getBoundingClientRect = () => DOMRect.fromRect({ y: 100 })
    fireEvent.click(screen.getByRole('button', { name: 'Show less' }))
    expect(scrollIntoView).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: 'Show all' }))
    outer.getBoundingClientRect = () => DOMRect.fromRect({ y: -50 })
    fireEvent.click(screen.getByRole('button', { name: 'Show less' }))
    expect(scrollIntoView).toHaveBeenCalledTimes(1)
  })

  it('keeps the button of a wide Fold in view on Show all', () => {
    height = 500
    render(<Fold wide>long</Fold>)
    fireEvent.click(screen.getByRole('button', { name: 'Show all' }))
    expect(scrollIntoView).toHaveBeenCalledExactlyOnceWith({ block: 'nearest' })
    expect(scrollIntoView.mock.contexts[0]).toBe(screen.getByRole('button', { name: 'Show less' }))
  })

  it('measures against the top of the scrolling ancestor, not the window', () => {
    height = 500
    const { container } = render(
      <div style={{ overflowY: 'auto' }}>
        <Fold>long</Fold>
      </div>,
    )
    const scroller = container.firstElementChild
    const outer = scroller?.firstElementChild
    if (!(scroller instanceof HTMLElement) || !(outer instanceof HTMLElement)) throw new Error('no fold')
    scroller.getBoundingClientRect = () => DOMRect.fromRect({ y: 45 })
    fireEvent.click(screen.getByRole('button', { name: 'Show all' }))
    outer.getBoundingClientRect = () => DOMRect.fromRect({ y: 60 })
    fireEvent.click(screen.getByRole('button', { name: 'Show less' }))
    expect(scrollIntoView).toHaveBeenCalledTimes(1)
    fireEvent.click(screen.getByRole('button', { name: 'Show all' }))
    outer.getBoundingClientRect = () => DOMRect.fromRect({ y: 120 })
    fireEvent.click(screen.getByRole('button', { name: 'Show less' }))
    expect(scrollIntoView).toHaveBeenCalledTimes(1)
  })
})
