import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { Peek } from '../../ui/peek'
import { CompactLane, StageTrack, type Track } from './compact'

const steps = ['plan', 'code', 'checks', 'review']

const track = (over: Partial<Track> = {}): Track => ({ steps, at: 1, ...over })

describe('StageTrack', () => {
  it('names only the current step in a row, with its label and round', () => {
    const { container } = render(<StageTrack t={track({ label: 'coding', round: 2 })} />)
    expect(container.textContent).toBe('coding×2')
  })

  it('names the current step by its own name without a label, and no round on the first', () => {
    const { container } = render(<StageTrack t={track({ round: 1 })} />)
    expect(container.textContent).toBe('code')
  })

  it('names no step in mini', () => {
    const { container } = render(<StageTrack t={track({ label: 'coding' })} density="mini" />)
    expect(container.textContent).toBe('')
    expect(container.querySelector('[data-track]')).toBeTruthy()
  })

  it('marks the steps before the current one done and a skipped one with a circle-slash', () => {
    const { container } = render(<StageTrack t={track({ at: 2, skipped: n => n === 0 })} />)
    expect(container.querySelectorAll('svg.lucide-check')).toHaveLength(1)
    expect(container.querySelector('[title="plan"] svg.lucide-ban')).toBeTruthy()
    expect(container.querySelector('[title="code"] svg.lucide-check')).toBeTruthy()
  })

  it("marks a you step with '?' only when it asks", () => {
    const asking = render(<StageTrack t={track({ tone: 'you', asks: true })} />)
    expect(asking.container.querySelector('[aria-label="asks you"]')).toBeTruthy()
    asking.unmount()
    const { container } = render(<StageTrack t={track({ tone: 'you' })} />)
    expect(container.querySelector('[aria-label="asks you"]')).toBeNull()
    expect(container.querySelector('[title="code"] span.bg-you')).toBeTruthy()
  })

  it('marks a judged question with the deputy, not the “?”', () => {
    const { container } = render(<StageTrack t={track({ tone: 'you', asks: true, judged: true })} />)
    expect(container.querySelector('.deputy-mark')).toBeTruthy()
    expect(container.querySelector('[aria-label="asks you"]')).toBeNull()
  })

  it('lets the lines of a long route shrink to nothing so the steps stay in the track', () => {
    const long = Array.from({ length: 15 }, (_, n) => `step${n}`)
    const { container } = render(<StageTrack t={{ steps: long, at: 3 }} />)
    const lines = container.querySelectorAll('[data-track] > span[aria-hidden]')
    expect(lines).toHaveLength(14)
    for (const l of lines) expect(l.className).toContain('min-w-0')
  })
})

describe('CompactLane', () => {
  it('puts ref, title and end on line 1, then the run, the track and the meta on line 2', () => {
    const { container } = render(
      <CompactLane
        refText="#7"
        to="#/issues/issue/7"
        title="Retry the poster"
        end={<i data-testid="end" />}
        run={<i data-testid="run" />}
        track={track()}
        meta="after #5"
      />,
    )
    const [ref, title, end, second] = [...(container.firstElementChild?.children ?? [])]
    expect(ref.textContent).toBe('#7')
    expect(title.textContent).toBe('Retry the poster')
    expect(end.querySelector('[data-testid="end"]')).toBeTruthy()
    expect(second.querySelector('[data-testid="run"]')).toBeTruthy()
    expect(second.querySelector('[data-track]')).toBeTruthy()
    expect(second.textContent).toContain('after #5')
    expect(second.textContent).not.toContain('Retry the poster')
  })
})

describe('the wait word of a CompactLane', () => {
  const META = '1 blocker · 2 should · 2 nits · pipeline failed'

  it('is never cut: it wraps under the track and holds its full text in a tip', () => {
    const { container } = render(
      <CompactLane refText="!7" to="#" title="Retry" track={track()} meta={META} run={<i />} />,
    )
    const word = screen.getByText(META)
    expect(word.className).not.toContain('truncate')
    expect(word.getAttribute('title')).toBe(META)
    expect(word.parentElement?.className).toContain('flex-wrap')
    expect(container.querySelector('[data-track]')).toBeTruthy()
  })

  it('draws no empty word without a meta', () => {
    const { container } = render(<CompactLane refText="!7" to="#" title="Retry" track={track()} />)
    expect(container.querySelectorAll('span.text-right')).toHaveLength(0)
  })
})

describe('Peek', () => {
  afterEach(() => vi.useRealTimers())

  const draw = () =>
    render(
      <Peek card={<span>Why it waits</span>}>
        <a href="#/x">#7</a>
      </Peek>,
    )

  const host = () => {
    const el = screen.getByRole('link').parentElement
    if (!el) throw new Error('the link has no host')
    return el
  }

  it('opens on focus with the card in the body, outside the rendered tree', async () => {
    const { container } = draw()
    expect(screen.queryByRole('tooltip')).toBeNull()
    fireEvent.focus(screen.getByRole('link'))
    const tip = await screen.findByRole('tooltip')
    expect(tip.textContent).toBe('Why it waits')
    expect(container.contains(tip)).toBe(false)
    expect(tip.parentElement).toBe(document.body)
    expect(host().getAttribute('aria-describedby')).toBe(tip.id)
  })

  it('opens on hover after 300ms and closes when the pointer leaves', () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    draw()
    fireEvent.mouseEnter(host())
    act(() => void vi.advanceTimersByTime(299))
    expect(screen.queryByRole('tooltip')).toBeNull()
    act(() => void vi.advanceTimersByTime(1))
    expect(screen.getByRole('tooltip')).toBeTruthy()
    fireEvent.mouseLeave(host())
    act(() => void vi.advanceTimersByTime(100))
    expect(screen.queryByRole('tooltip')).toBeNull()
  })

  it('closes on blur and on Esc', async () => {
    draw()
    const link = screen.getByRole('link')
    fireEvent.focus(link)
    await screen.findByRole('tooltip')
    fireEvent.blur(link)
    await waitFor(() => expect(screen.queryByRole('tooltip')).toBeNull())
    fireEvent.focus(link)
    await screen.findByRole('tooltip')
    await waitFor(() => {
      fireEvent.keyDown(document, { key: 'Escape' })
      expect(screen.queryByRole('tooltip')).toBeNull()
    })
  })

  it('closes when its trigger moves with no resize or scroll', async () => {
    let x = 10
    const spy = vi
      .spyOn(HTMLElement.prototype, 'getBoundingClientRect')
      .mockImplementation(() => DOMRect.fromRect({ x, y: 10, width: 40, height: 20 }))
    draw()
    const link = screen.getByRole('link')
    fireEvent.focus(link)
    await screen.findByRole('tooltip')
    const frames = () => act(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))))
    await frames()
    expect(screen.getByRole('tooltip')).toBeTruthy()
    link.parentElement?.setAttribute('data-nudge', 'right')
    x = 14
    await frames()
    x = 10
    link.parentElement?.removeAttribute('data-nudge')
    await frames()
    expect(screen.getByRole('tooltip')).toBeTruthy()
    x = 60
    await waitFor(() => expect(screen.queryByRole('tooltip')).toBeNull())
    fireEvent.focus(link)
    expect((await screen.findByRole('tooltip')).style.left).toBe('60px')
    spy.mockRestore()
  })

  it('keeps the card inside the viewport at both edges', async () => {
    const rect = (left: number) => () => DOMRect.fromRect({ x: left, y: 10, width: 40, height: 20 })
    const spy = vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(rect(-30))
    const first = draw()
    fireEvent.focus(screen.getByRole('link'))
    expect((await screen.findByRole('tooltip')).style.left).toBe('8px')
    first.unmount()
    spy.mockImplementation(rect(window.innerWidth - 10))
    draw()
    fireEvent.focus(screen.getByRole('link'))
    const tip = await screen.findByRole('tooltip')
    expect(parseFloat(tip.style.left)).toBe(window.innerWidth - 320 - 8)
    spy.mockRestore()
  })

  it('opens on the focus of a row it wraps whole, and of a stage cell of a track', async () => {
    render(
      <Peek card={<span>Row card</span>} block>
        <a href="#/x">row</a>
      </Peek>,
    )
    fireEvent.focus(screen.getByRole('link'))
    expect((await screen.findByRole('tooltip')).textContent).toBe('Row card')
    cleanup()
    const { container } = render(<StageTrack t={track({ peek: n => <span>step {n}</span> })} />)
    const cell = container.querySelectorAll<HTMLElement>('[data-track] span[tabindex]')[2]
    expect(cell.tabIndex).toBe(0)
    fireEvent.focus(cell)
    expect((await screen.findByRole('tooltip')).textContent).toBe('step 2')
  })

  it('draws a child without a card as it is', () => {
    const { container } = render(
      <Peek>
        <a href="#/x">#7</a>
      </Peek>,
    )
    fireEvent.focus(screen.getByRole('link'))
    expect(container.querySelector('[role="tooltip"]')).toBeNull()
  })
})
