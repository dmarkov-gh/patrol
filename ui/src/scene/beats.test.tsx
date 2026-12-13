import { act, cleanup, render, screen } from '@testing-library/react'
import { useRef, type ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { POINT_MS, Signals, Sockets, SOCKETS_MAX, useAskTurn, type SlotItem } from './beats'

import type { HeroBeat } from '../app/nav-marks'

const motion = vi.hoisted(() => ({ calm: false }))

vi.mock('motion/react', async importOriginal => ({
  ...(await importOriginal<typeof import('motion/react')>()),
  useReducedMotion: () => motion.calm,
}))

const AT: Record<string, [number, number]> = {
  root: [0, 0],
  run: [10, 20],
  made: [30, 40],
  home: [100, 50],
  slot: [60, 5],
  slots: [70, 5],
}

beforeEach(() => {
  motion.calm = false
  vi.useFakeTimers()
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
    const key = this.dataset.testid ?? this.dataset.anchor ?? Object.keys(this.dataset).find(k => k in AT) ?? ''
    const [x, y] = AT[key] ?? [0, 0]
    return new DOMRect(x, y, 10, 10)
  })
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.useRealTimers()
})

const item = (id: string, tone: SlotItem['tone'] = 'work', items = [1]): SlotItem => ({ id, tone, items })

describe('Sockets', () => {
  it('draws a socket per slot, filled for each item with its id, items and tone, and counts the items', () => {
    const { container } = render(<Sockets items={[item('#1', 'you', [1, 2]), item('#2')]} slots={3} />)
    const box = screen.getByTestId('slot-sockets')
    expect(box.getAttribute('aria-label')).toBe('2/3 slots')
    expect(box.getAttribute('title')).toBe('2/3 slots')
    expect(box.children).toHaveLength(3)
    expect(container.querySelectorAll('[data-slot]')).toHaveLength(2)
    const first = container.querySelector('[data-slot="#1"]')
    expect(first?.getAttribute('data-items')).toBe('1 2')
    expect(first?.classList.contains('t-you')).toBe(true)
  })

  it('draws no socket for an item that is no holder: none are given and none are padded', () => {
    const { container } = render(<Sockets items={[]} slots={2} />)
    expect(container.querySelectorAll('[data-slot]')).toHaveLength(0)
    expect(screen.getByTestId('slot-sockets').getAttribute('aria-label')).toBe('0/2 slots')
  })

  it('keeps each item in its socket when an earlier one frees, and gives a new item the free socket', () => {
    const at = (c: HTMLElement) => [...c.querySelectorAll('[data-testid="slot-sockets"] > span')]
    const { container, rerender } = render(<Sockets items={[item('#1'), item('#2')]} slots={3} still />)
    const second = container.querySelector('[data-slot="#2"]')
    rerender(<Sockets items={[item('#2')]} slots={3} still />)
    expect(container.querySelector('[data-slot="#2"]')).toBe(second)
    expect(at(container)[1].contains(second)).toBe(true)
    rerender(<Sockets items={[item('#2'), item('#3')]} slots={3} still />)
    expect(at(container)[0].querySelector('[data-slot="#3"]')).not.toBeNull()
  })

  it('draws the words with the items’ count for more than four slots', () => {
    render(<Sockets items={[item('#1'), item('#2')]} slots={SOCKETS_MAX + 1} />)
    expect(screen.queryByTestId('slot-sockets')).toBeNull()
    expect(screen.getByText('2/5 slots')).toBeTruthy()
  })
})

const stage = (spots: string[] = [], slots = false) => (
  <>
    {spots.map(s => (
      <span key={s} data-anchor={s} />
    ))}
    <span data-home />
    {slots && (
      <>
        <span data-slots />
        <span data-slot="#1" data-items="1 2" />
      </>
    )}
  </>
)

type Props = { beats?: HeroBeat[]; still?: boolean; pose?: (k: 'ok' | 'fail') => void; children?: ReactNode }

function Harness({ beats = [], still, pose = () => {}, children }: Props) {
  const root = useRef<HTMLDivElement>(null)
  return (
    <div ref={root} data-testid="root">
      {children}
      <Signals beats={beats} root={root} onPose={pose} still={still} />
    </div>
  )
}

const dots = () => [...document.querySelectorAll<HTMLElement>('[data-signal]')]
const lands = () => act(() => void vi.advanceTimersByTime(800))

describe('Signals', () => {
  it('flies a run beat from the run spot to the critter, then poses its kind', () => {
    const pose = vi.fn()
    render(
      <Harness beats={[{ key: 1, run: true, kind: 'ok' }]} pose={pose}>
        {stage(['run'])}
      </Harness>,
    )
    expect(dots().map(d => d.dataset.signal)).toEqual(['done'])
    expect(dots()[0].style.transform).toContain('translateX(15px)')
    expect(pose).not.toHaveBeenCalled()
    lands()
    expect(pose).toHaveBeenCalledWith('ok')
    act(() => void vi.advanceTimersByTime(450))
    expect(dots()).toEqual([])
  })

  it('starts a run beat from where the spot was after it unmounted, red on fail', () => {
    const pose = vi.fn()
    const { rerender } = render(<Harness>{stage(['run'])}</Harness>)
    rerender(
      <Harness beats={[{ key: 1, run: true, kind: 'fail' }]} pose={pose}>
        {stage()}
      </Harness>,
    )
    expect(dots().map(d => d.dataset.signal)).toEqual(['fail'])
    expect(dots()[0].style.transform).toContain('translateX(15px)')
    lands()
    expect(pose).toHaveBeenCalledWith('fail')
  })

  it('poses a run beat at once when no spot was ever seen', () => {
    const pose = vi.fn()
    render(
      <Harness beats={[{ key: 1, run: true, kind: 'ok' }]} pose={pose}>
        {stage()}
      </Harness>,
    )
    expect(dots()).toEqual([])
    expect(pose).toHaveBeenCalledWith('ok')
  })

  it('flies an item beat from its socket, else the sockets, without a pose', () => {
    const pose = vi.fn()
    const beat = (key: number, item: number): HeroBeat => ({ key, item, kind: 'ok' })
    const { rerender } = render(<Harness pose={pose}>{stage([], true)}</Harness>)
    rerender(
      <Harness beats={[beat(1, 2)]} pose={pose}>
        {stage([], true)}
      </Harness>,
    )
    expect(dots()[0].style.transform).toContain('translateX(65px)')
    rerender(
      <Harness beats={[beat(1, 2), beat(2, 9)]} pose={pose}>
        {stage([], true)}
      </Harness>,
    )
    expect(dots()).toHaveLength(2)
    expect(dots()[1].style.transform).toContain('translateX(75px)')
    lands()
    act(() => void vi.advanceTimersByTime(450))
    expect(pose).not.toHaveBeenCalled()
    expect(dots()).toEqual([])
  })

  it('draws an item beat nowhere with neither socket nor sockets', () => {
    render(<Harness beats={[{ key: 1, item: 2, kind: 'fail' }]}>{stage()}</Harness>)
    expect(dots()).toEqual([])
  })

  it('sends a dot from the critter to a spot that appears after the first render', async () => {
    const { rerender } = render(<Harness>{stage(['run'])}</Harness>)
    expect(dots()).toEqual([])
    rerender(<Harness>{stage(['run', 'made'])}</Harness>)
    expect(dots()).toEqual([])
    await act(async () => {})
    expect(dots().map(d => d.dataset.signal)).toEqual(['work'])
    expect(dots()[0].style.transform).toContain('translateX(105px)')
  })

  it('disconnects the anchor observer on unmount', () => {
    const disconnect = vi.spyOn(MutationObserver.prototype, 'disconnect')
    const { unmount } = render(<Harness>{stage(['run'])}</Harness>)
    expect(disconnect).not.toHaveBeenCalled()
    unmount()
    expect(disconnect).toHaveBeenCalled()
  })

  it('draws nothing and poses nothing under reduced motion or still', () => {
    const pose = vi.fn()
    const beats: HeroBeat[] = [{ key: 1, run: true, kind: 'ok' }]
    motion.calm = true
    render(
      <Harness beats={beats} pose={pose}>
        {stage(['run'])}
      </Harness>,
    )
    cleanup()
    motion.calm = false
    render(
      <Harness beats={beats} pose={pose} still>
        {stage(['run'])}
      </Harness>,
    )
    lands()
    expect(screen.queryByTestId('signals')).toBeNull()
    expect(dots()).toEqual([])
    expect(pose).not.toHaveBeenCalled()
  })
})

function Ask({ rows, still }: { rows: string[]; still?: boolean }) {
  const root = useRef<HTMLDivElement>(null)
  const turn = useAskTurn(root, still)
  return (
    <div ref={root} data-turn={turn}>
      {rows.map(r => (
        <i key={r} data-ask={r} />
      ))}
    </div>
  )
}

const turned = (c: HTMLElement) => c.firstElementChild?.getAttribute('data-turn')

describe('useAskTurn', () => {
  it('turns on for a row that appears and off after POINT_MS', async () => {
    const { container, rerender } = render(<Ask rows={['#1']} />)
    expect(turned(container)).toBe('false')
    await act(async () => rerender(<Ask rows={['#1', '#2']} />))
    expect(turned(container)).toBe('true')
    act(() => void vi.advanceTimersByTime(POINT_MS - 1))
    expect(turned(container)).toBe('true')
    act(() => void vi.advanceTimersByTime(1))
    expect(turned(container)).toBe('false')
  })

  it('does not turn for a row that leaves, nor for the rows of the first render', async () => {
    const { container, rerender } = render(<Ask rows={['#1', '#2']} />)
    await act(async () => rerender(<Ask rows={['#1']} />))
    expect(turned(container)).toBe('false')
  })

  it('does not turn under reduced motion or still', async () => {
    motion.calm = true
    const calm = render(<Ask rows={[]} />)
    await act(async () => calm.rerender(<Ask rows={['#1']} />))
    expect(turned(calm.container)).toBe('false')
    cleanup()
    motion.calm = false
    const still = render(<Ask rows={[]} still />)
    await act(async () => still.rerender(<Ask rows={['#1']} still />))
    expect(turned(still.container)).toBe('false')
  })
})
