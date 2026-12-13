import { act, cleanup, render } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { Age, clockTime, fullDate, Until } from './marks'

const NOW = 1_700_000_000

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(NOW * 1000)
})
afterEach(() => {
  cleanup()
  vi.useRealTimers()
})

const tick = (ms: number) => {
  act(() => {
    vi.advanceTimersByTime(ms)
  })
}

describe('Age', () => {
  it('moves with the page clock, with no new board', () => {
    const { container } = render(<Age epoch={NOW} />)
    expect(container.textContent).toBe('now')
    tick(60_000)
    expect(container.textContent).toBe('1m')
    tick(59 * 60_000)
    expect(container.textContent).toBe('1h')
  })

  it('shares one clock between ages', () => {
    const { container } = render(
      <>
        <Age epoch={NOW} />
        <Age epoch={NOW - 3600} />
      </>,
    )
    tick(120_000)
    expect([...container.querySelectorAll('time')].map(t => t.textContent)).toEqual(['2m', '1h'])
  })
})

describe('Until', () => {
  it('counts down on the page clock', () => {
    const { container } = render(<Until epoch={NOW + 600} />)
    expect(container.textContent).toBe('10m')
    tick(60_000)
    expect(container.textContent).toBe('9m')
  })
})

const local = (h: number) => new Date(2026, 0, 5, h, 5, 9).getTime() / 1000

describe('24-hour clock', () => {
  it('fullDate reads 17:05:09 with no AM/PM', () => {
    const s = fullDate(local(17))
    expect(s).toContain('17:05:09')
    expect(s).not.toMatch(/AM|PM/i)
  })

  it('clockTime reads 17:05:09 with no AM/PM, and midnight starts with 00', () => {
    expect(clockTime(local(17))).toBe('17:05:09')
    expect(clockTime(local(0))).toMatch(/^00/)
  })

  it('Age and Until titles use the 24-hour clock', () => {
    const { container } = render(
      <>
        <Age epoch={local(17)} />
        <Until epoch={local(17)} />
      </>,
    )
    for (const t of container.querySelectorAll('time')) {
      expect(t.getAttribute('title')).toBe(fullDate(local(17)))
      expect(t.getAttribute('title')).not.toMatch(/AM|PM/i)
    }
  })
})
