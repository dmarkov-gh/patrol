import { act, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { updateTrail } from '../lib/update-trail'
import { DeskRow } from './desk'
import { Tips } from './tip'

afterEach(() => vi.useRealTimers())

const noted = () => Number(updateTrail().split('Tips×')[1]?.split(',')[0] ?? 0)

describe('Tips in the update trail', () => {
  it('notes a placed tip, not a hidden one', () => {
    vi.useFakeTimers()
    render(
      <>
        <button type="button" title="A longer tip">
          x
        </button>
        <Tips />
      </>,
    )
    const before = noted()
    fireEvent.pointerOver(screen.getByRole('button'))
    act(() => {
      vi.advanceTimersByTime(200)
    })
    expect(screen.getByRole('tooltip')).toBeTruthy()
    expect(noted()).toBe(before + 1)
    fireEvent.keyDown(document, { key: 'Escape' })
    expect(noted()).toBe(before + 1)
  })
})

describe('Tips on a desk row', () => {
  it('tips only when cut, beside the row, never the picked one', async () => {
    vi.useFakeTimers()
    const page = (on?: boolean) => (
      <>
        <ul>
          <DeskRow refText="#7" title="A long title" state="working" tone="work" on={on} onPick={() => {}} />
        </ul>
        <Tips />
      </>
    )
    const { rerender } = render(page())
    const row = screen.getByRole('button')
    const cut = (text: string) => {
      const el = screen.getByText(text)
      Object.defineProperty(el, 'scrollWidth', { configurable: true, value: 100 })
      Object.defineProperty(el, 'clientWidth', { configurable: true, value: 50 })
    }
    const hover = () => {
      fireEvent.pointerOver(row)
      act(() => {
        vi.advanceTimersByTime(200)
      })
    }
    row.getBoundingClientRect = () => new DOMRect(0, 100, 300, 28)
    vi.spyOn(document.documentElement, 'clientWidth', 'get').mockReturnValue(1024)

    cut('working')
    hover()
    expect(screen.queryByRole('tooltip')).toBeNull()

    fireEvent.keyDown(document, { key: 'Escape' })
    cut('A long title')
    hover()
    expect(screen.getByRole('tooltip').textContent).toBe('#7 A long title')
    expect(parseFloat(screen.getByRole('tooltip').style.left)).toBeGreaterThan(300)

    await act(async () => rerender(page(true)))
    expect(screen.queryByRole('tooltip')).toBeNull()
    fireEvent.pointerOver(document.body)
    hover()
    expect(screen.queryByRole('tooltip')).toBeNull()
  })
})

describe('Tips on a reused element', () => {
  it('drops the tip when the hovered element loses its title', async () => {
    vi.useFakeTimers()
    const page = (title?: string) => (
      <>
        <button type="button" title={title}>
          x
        </button>
        <Tips />
      </>
    )
    const { rerender } = render(page('Edit pins'))
    const button = screen.getByRole('button')
    fireEvent.pointerOver(button)
    act(() => {
      vi.advanceTimersByTime(200)
    })
    expect(screen.getByRole('tooltip')).toBeTruthy()
    await act(async () => rerender(page()))
    expect(screen.queryByRole('tooltip')).toBeNull()
    expect(button.hasAttribute('data-tip')).toBe(false)
    expect(button.hasAttribute('title')).toBe(false)
  })
})
