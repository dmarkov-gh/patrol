import { act, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { DownScreen, NarrowScreen, RefusedScreen } from './broken'

const reconnect = vi.hoisted(() => vi.fn())
vi.mock('../lib/store', async () => {
  const { useState, useEffect } = await import('react')
  const useNow = (every = 1000) => {
    const [now, setNow] = useState(Date.now)
    useEffect(() => {
      const t = setInterval(() => setNow(Date.now()), every)
      return () => clearInterval(t)
    }, [every])
    return now
  }
  return { reconnect, useNow }
})

const at = new Date(2026, 0, 1, 12, 4).getTime()
const now = new Date(2026, 0, 1, 12, 10).getTime()

describe('DownScreen', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(now)
  })
  afterEach(() => vi.useRealTimers())

  it('reads the time of loss and the age of the last board', () => {
    const { container, rerender } = render(<DownScreen lostAt={at} at={now - 31000} />)
    expect(screen.getByText('patrol is not answering')).toBeTruthy()
    expect(container.querySelector('pre')?.textContent).toBe('since 12:04 · last board 31 s ago')
    rerender(<DownScreen lostAt={at} at={now - (5 * 60000 + 3000)} />)
    expect(container.querySelector('pre')?.textContent).toBe('since 12:04 · last board 5 min ago')
  })

  it('grows the age of the last board on its own clock', () => {
    const { container } = render(<DownScreen lostAt={at} at={now - 31000} />)
    act(() => {
      vi.advanceTimersByTime(2000)
    })
    expect(container.querySelector('pre')?.textContent).toBe('since 12:04 · last board 33 s ago')
  })

  it('has no last board part before a board arrived', () => {
    const { container } = render(<DownScreen lostAt={at} at={0} />)
    expect(container.querySelector('pre')?.textContent).toBe('since 12:04')
  })

  it('rocks the robot and reconnects on Retry', () => {
    const { container } = render(<DownScreen lostAt={at} at={0} />)
    expect(container.querySelector('.robot-rock')).not.toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(reconnect).toHaveBeenCalledTimes(1)
  })

  it('covers a paired phone with its own screen, the same times and Retry', () => {
    const metas = [
      ['patrol-entry', 'tailnet'],
      ['patrol-token', 'tail-tok'],
    ].map(([name, content]) =>
      document.head.appendChild(Object.assign(document.createElement('meta'), { name, content })),
    )
    try {
      reconnect.mockClear()
      render(<DownScreen lostAt={at} at={now - 31000} />)
      expect(screen.getByRole('alert').querySelector('pre')?.textContent).toBe('since 12:04 · last board 31 s ago')
      fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
      expect(reconnect).toHaveBeenCalledTimes(1)
    } finally {
      for (const m of metas) m.remove()
    }
  })
})

describe('RefusedScreen', () => {
  afterEach(() => history.replaceState(null, '', '/'))

  it('focuses Reload, and names its key in Bridge alone', () => {
    const { unmount } = render(<RefusedScreen text="open the page again" />)
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Reload' }))
    unmount()
    history.replaceState(null, '', '/patrol?in=cmux&bridge')
    render(<RefusedScreen text="open the page again" />)
    expect(document.activeElement?.querySelector('kbd')?.textContent).toBe('⏎')
  })
})

describe('NarrowScreen', () => {
  it('rocks the robot and asks to widen the window', () => {
    const { container } = render(<NarrowScreen width={380} target={430} />)
    expect(container.querySelector('.robot-rock')).not.toBeNull()
    expect(screen.getByText('Widen the window')).toBeTruthy()
    expect(container.querySelector('pre')).toBeNull()
  })

  it('shows the width, the target and the share of 430 in the bar', () => {
    const { container } = render(<NarrowScreen width={380} target={430} />)
    expect(container.textContent).toContain('380 → 430')
    expect(container.textContent).toContain('50px to go')
    expect(screen.getByTestId('narrow-bar').style.width).toBe(`${(380 / 430) * 100}%`)
    expect(container.querySelector('.widen-glint')).not.toBeNull()
  })

  it('takes the target from the prop', () => {
    const { container } = render(<NarrowScreen width={600} target={768} />)
    expect(container.textContent).toContain('600 → 768')
    expect(container.textContent).toContain('168px to go')
    expect(screen.getByTestId('narrow-bar').style.width).toBe(`${(600 / 768) * 100}%`)
    expect(screen.getByRole('progressbar').getAttribute('aria-valuemax')).toBe('768')
  })

  it('has no fixed-width meter', () => {
    render(<NarrowScreen width={200} target={430} />)
    const meter = screen.getByRole('progressbar').parentElement
    expect(meter?.classList.contains('w-full')).toBe(true)
    expect(meter?.classList.contains('max-w-56')).toBe(true)
    expect(meter?.classList.contains('w-56')).toBe(false)
  })
})
