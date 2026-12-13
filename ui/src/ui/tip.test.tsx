import { act, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { updateTrail } from '../lib/update-trail'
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
