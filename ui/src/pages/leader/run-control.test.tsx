import type { ReactNode } from 'react'

import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { Before } from '../../lib/before'
import { BoardFixture, FeatureSurface } from '../../lib/store'
import { testBoard } from '../../sdk/testing'
import { HaltCap } from '../../ui/desk'
import { CompactLane } from './compact'
import { RUN_SLOT, RunControl } from './run-control'

const runMock = vi.hoisted(() => vi.fn(() => Promise.resolve(true)))
const phone = vi.hoisted(() => vi.fn(() => false))

vi.mock('../../lib/entry', async orig => ({
  ...(await orig<typeof import('../../lib/entry')>()),
  fullPhone: phone,
}))

vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  run: runMock,
}))

const sent = () => runMock.mock.calls.map(c => c.slice(0, 2))

const compare = {
  wrapper: ({ children }: { children: ReactNode }) => <Before.Provider value>{children}</Before.Provider>,
}

beforeEach(() => runMock.mockClear())

describe('RunControl in the Compare look', () => {
  it('is one group of a Stop segment and an Auto segment in a fixed slot', () => {
    render(<RunControl target="7" held={false} />, compare)
    const group = screen.getByRole('group', { name: 'Run' })
    expect(group.style.width).toBe(`${RUN_SLOT}px`)
    expect(group.querySelectorAll('button')).toHaveLength(2)
    expect(group.textContent).toBe('StopAuto')
  })

  it('shows Stop with its tip while the item runs, and sends item-stop', async () => {
    render(<RunControl target="7" held={false} />, compare)
    const stop = screen.getByRole('button', { name: /^Stop/ })
    expect(stop.textContent).toBe('Stop')
    expect(stop.getAttribute('title')).toMatch(/^Stop/)
    fireEvent.click(stop)
    await waitFor(() => expect(sent()).toContainEqual(['item-stop', { item: '7' }]))
  })

  it('shows Start while the item is held, and sends item-start', async () => {
    render(<RunControl target="7" run="stop" held />, compare)
    const start = screen.getByRole('button', { name: /^Start/ })
    expect(start.textContent).toBe('Start')
    fireEvent.click(start)
    await waitFor(() => expect(sent()).toContainEqual(['item-start', { item: '7' }]))
  })

  it('has Auto on in auto and off after the user started or stopped the item', () => {
    const { rerender } = render(<RunControl target="7" held={false} />, compare)
    expect(screen.getByRole('switch', { name: 'Auto' }).getAttribute('aria-checked')).toBe('true')
    rerender(<RunControl target="7" run="start" held={false} />)
    expect(screen.getByRole('switch', { name: 'Auto' }).getAttribute('aria-checked')).toBe('false')
  })

  it('sends item-auto when Auto turns on', async () => {
    render(<RunControl target="7" run="stop" held />, compare)
    fireEvent.click(screen.getByRole('switch'))
    await waitFor(() => expect(sent()).toContainEqual(['item-auto', { item: '7' }]))
  })

  it('pins the current state when Auto turns off: item-start while it runs, item-stop while held', async () => {
    const { rerender } = render(<RunControl target="7" held={false} />, compare)
    fireEvent.click(screen.getByRole('switch'))
    await waitFor(() => expect(sent()).toContainEqual(['item-start', { item: '7' }]))
    runMock.mockClear()
    rerender(<RunControl target="8" held />)
    fireEvent.click(screen.getByRole('switch'))
    await waitFor(() => expect(sent()).toContainEqual(['item-stop', { item: '8' }]))
  })
})

describe('the run control tip', () => {
  const controls = [
    { name: 'run', does: 'Start, Stop or Auto', line: '', page: ['item-start', 'item-stop'], who: ['user'] },
  ]
  const wrapper = ({ children }: { children: ReactNode }) => (
    <BoardFixture.Provider value={testBoard({ controls })}>
      <Before.Provider value>{children}</Before.Provider>
    </BoardFixture.Provider>
  )

  it('adds the run tip to the titles of an issue run control only', () => {
    render(<RunControl target="7" held={false} issue />, { wrapper })
    expect(screen.getByRole('button', { name: /^Stop/ }).getAttribute('title')).toMatch(/\nrun: Start, Stop or Auto$/)
    expect(screen.getByRole('switch').getAttribute('title')).toMatch(/\nrun: Start, Stop or Auto$/)
    cleanup()
    render(<RunControl target="7" held={false} />, { wrapper })
    expect(screen.getByRole('button', { name: /^Stop/ }).getAttribute('title')).not.toContain('run:')
  })
})

describe('RunToggle', () => {
  const toggle = (name: string) => screen.getByRole('button', { name })

  it('is one icon: ■ while it runs, ▶ while it is held, named by its mode', () => {
    const { rerender, container } = render(<RunControl target="7" run="start" held={false} />)
    expect(toggle('Run · started').querySelector('svg.lucide-square')).toBeTruthy()
    rerender(<RunControl target="7" run="stop" held />)
    expect(toggle('Run · stopped').querySelector('svg.lucide-play')).toBeTruthy()
    rerender(<RunControl target="7" held={false} />)
    expect(toggle('Run · auto')).toBeTruthy()
    expect(container.querySelectorAll('button')).toHaveLength(1)
    expect(screen.queryByRole('group')).toBeNull()
  })

  it('opens Stop and Auto on a click while it runs, and Start and Auto while it is held', () => {
    const { rerender } = render(<RunControl target="7" run="start" held={false} />)
    fireEvent.click(toggle('Run · started'))
    expect(screen.getByRole('button', { name: /^Stop/ })).toBeTruthy()
    expect(screen.getByRole('button', { name: /^Auto/ }).getAttribute('aria-pressed')).toBe('false')
    rerender(<RunControl target="7" run="stop" held />)
    expect(screen.getByRole('button', { name: /^Start/ })).toBeTruthy()
  })

  it('has Auto pressed in auto', () => {
    render(<RunControl target="7" held={false} />)
    fireEvent.click(toggle('Run · auto'))
    expect(screen.getByRole('button', { name: /^Auto/ }).getAttribute('aria-pressed')).toBe('true')
  })

  it.each([
    ['Stop', { run: 'start', held: false }, 'item-stop'],
    ['Start', { run: 'stop', held: true }, 'item-start'],
    ['Auto', { run: 'start', held: false }, 'item-auto'],
  ])('sends the pick %s as %s and closes', async (label, props, cmd) => {
    render(<RunControl target="7" {...props} />)
    fireEvent.click(screen.getAllByRole('button')[0])
    fireEvent.click(screen.getByRole('button', { name: new RegExp('^' + label) }))
    await waitFor(() => expect(sent()).toContainEqual([cmd, { item: '7' }]))
    await waitFor(() => expect(screen.getAllByRole('button')).toHaveLength(1))
  })

  it('closes on Esc and on a blur outside', async () => {
    render(<RunControl target="7" run="start" held={false} />)
    fireEvent.click(toggle('Run · started'))
    fireEvent.keyDown(screen.getByRole('button', { name: /^Stop/ }), { key: 'Escape' })
    await waitFor(() => expect(screen.getAllByRole('button')).toHaveLength(1))
    fireEvent.click(toggle('Run · started'))
    expect(screen.getAllByRole('button')).toHaveLength(3)
    fireEvent.blur(screen.getByRole('button', { name: /^Stop/ }))
    await waitFor(() => expect(screen.getAllByRole('button')).toHaveLength(1))
    expect(sent()).toEqual([])
  })

  it('keeps the focus on a press inside the control', () => {
    const { rerender } = render(<RunControl target="7" run="start" held={false} />)
    const opener = toggle('Run · started')
    expect(fireEvent.mouseDown(opener)).toBe(false)
    fireEvent.click(opener)
    const stop = screen.getByRole('button', { name: /^Stop/ })
    expect(fireEvent.mouseDown(stop)).toBe(false)
    expect(fireEvent.mouseDown(screen.getByRole('button', { name: /^Auto/ }))).toBe(false)
    const pair = stop.parentElement
    expect(pair && fireEvent.mouseDown(pair)).toBe(false)
    rerender(<RunControl target="7" run="stop" held />)
    expect(fireEvent.mouseDown(screen.getByRole('button', { name: /^Start/ }))).toBe(false)
  })

  it('focuses Auto when Start is blocked', async () => {
    render(<RunControl target="7" run="stop" held blocked="no worktree" />)
    fireEvent.click(screen.getByRole('button'))
    const auto = screen.getByRole('button', { name: /^Auto/ })
    expect(document.activeElement).toBe(auto)
    fireEvent.blur(auto)
    await waitFor(() => expect(screen.getAllByRole('button')).toHaveLength(1))
    expect(sent()).toEqual([])
  })

  it('hangs the pair from the right edge with align right', () => {
    const { container } = render(<RunControl target="7" run="start" held={false} align="right" />)
    fireEvent.click(toggle('Run · started'))
    const pair = screen.getByRole('button', { name: /^Stop/ }).parentElement
    expect(pair?.className).toContain('right-0')
    expect(pair?.className).not.toContain('left-0')
    expect(container.contains(pair)).toBe(true)
  })

  it("hangs the pair from the right edge in a paired phone's compact lane", () => {
    phone.mockReturnValue(true)
    render(
      <CompactLane
        refText="#7"
        to="#"
        title="Retry"
        track={{ steps: ['plan'], at: 0 }}
        run={<RunControl target="7" run="start" held={false} />}
      />,
    )
    fireEvent.click(toggle('Run · started'))
    const pair = screen.getByRole('button', { name: /^Stop/ }).parentElement
    expect(pair?.className).toContain('right-0')
    phone.mockReturnValue(false)
  })

  it('sends nothing from either look under a surface whose feature is not live', () => {
    const features = [{ name: 'tasks', live: false, ready: false, off_by: 'page' }]
    const down = (before: boolean) => ({
      wrapper: ({ children }: { children: ReactNode }) => (
        <BoardFixture.Provider value={testBoard({ features })}>
          <FeatureSurface.Provider value="tasks">
            <Before.Provider value={before}>{children}</Before.Provider>
          </FeatureSurface.Provider>
        </BoardFixture.Provider>
      ),
    })
    const press = (el: HTMLElement) => {
      expect(el.getAttribute('aria-disabled')).toBe('true')
      expect(el.getAttribute('title')).toContain('turned off by you')
      fireEvent.click(el)
    }
    for (const held of [false, true]) {
      render(<RunControl target="7" run="start" held={held} />, down(false))
      press(screen.getByRole('button'))
      expect(screen.getAllByRole('button')).toHaveLength(1)
      cleanup()
      render(<RunControl target="7" run="start" held={held} shown />, down(false))
      const [, run, auto] = screen.getAllByRole('button')
      press(run)
      press(auto)
      cleanup()
    }
    render(<RunControl target="7" held={false} />, down(true))
    press(screen.getByRole('button'))
    press(screen.getByRole('switch'))
    expect(sent()).toEqual([])
  })

  it('shows the pair at once under HaltCap, ■ marked for `x` only while it runs', async () => {
    const pair = (held: boolean) => (
      <HaltCap value="x">
        <RunControl target="7" run={held ? 'stop' : 'start'} held={held} />
      </HaltCap>
    )
    const { rerender, container } = render(pair(false))
    const stop = screen.getByRole('button', { name: /^Stop/ })
    expect(container.querySelector('[data-run-stop]')).toBe(stop)
    fireEvent.click(stop)
    fireEvent.click(screen.getByRole('button', { name: /^Auto/ }))
    await waitFor(() =>
      expect(sent()).toEqual([
        ['item-stop', { item: '7' }],
        ['item-auto', { item: '7' }],
      ]),
    )
    rerender(pair(true))
    expect(container.querySelector('[data-run-stop]')).toBeNull()
  })

  it('stops with confirm on the second press alone, in either look of ■', async () => {
    const stop = () => screen.getByRole('button', { name: /^(Stop|Confirm: Stop it\?)/ })
    const twice = async () => {
      fireEvent.click(stop())
      expect(stop().getAttribute('aria-label')).toBe('Confirm: Stop it?')
      expect([...stop().classList]).toEqual(expect.arrayContaining(['armed', 't-fail']))
      expect(sent()).toEqual([])
      fireEvent.click(stop())
      await waitFor(() => expect(sent()).toEqual([['item-stop', { item: '7' }]]))
      runMock.mockClear()
    }
    const own = <RunControl target="7" run="start" held={false} confirm="Stop it?" />
    const { rerender } = render(<HaltCap value="x">{own}</HaltCap>)
    await twice()
    fireEvent.click(stop())
    fireEvent.pointerDown(document.body)
    expect(stop().hasAttribute('data-armed')).toBe(false)
    fireEvent.click(stop())
    rerender(
      <HaltCap value="x">
        <RunControl target="8" run="start" held={false} confirm="Stop it?" />
      </HaltCap>,
    )
    expect(stop().hasAttribute('data-armed')).toBe(false)
    cleanup()
    render(own)
    fireEvent.click(toggle('Run · started'))
    fireEvent.click(stop())
    fireEvent.keyDown(stop(), { key: 'Escape' })
    await waitFor(() => expect(screen.getAllByRole('button')).toHaveLength(1))
    fireEvent.click(toggle('Run · started'))
    await twice()
    cleanup()
    // Another target: a command an earlier test sent from a button stays in flight for a moment.
    render(<RunControl target="9" run="start" held={false} confirm="Stop it?" />, compare)
    fireEvent.click(stop())
    expect(sent()).toEqual([])
    fireEvent.click(stop())
    await waitFor(() => expect(sent()).toContainEqual(['item-stop', { item: '9' }]))
  })

  it('opens at mount with shown, without taking the focus', () => {
    render(<RunControl target="7" run="start" held={false} shown />)
    expect(screen.getByRole('button', { name: /^Stop/ })).toBeTruthy()
    expect(document.activeElement).toBe(document.body)
  })
})
