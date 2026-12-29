import { useContext, useLayoutEffect, useState, type ComponentProps } from 'react'
import { createPortal } from 'react-dom'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { Hammer } from 'lucide-react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../fixtures/test-board'
import { stubLayout } from '../fixtures/test-layout'
import { Before } from '../lib/before'
import { LayoutContext } from '../lib/panel'
import { setTeam } from '../lib/roster'
import { BoardFixture } from '../lib/store'
import { updateTrail } from '../lib/update-trail'
import { freezeTrailClock } from '../test-clock'
import { CrewSlot, Hero, HeroBand, HeroBox, headIcon } from './hero'
import { Query, Scene } from './scene'
import { BigScene, GridSpots, MiniStrip, SayLine, Spot, Spots, type Face, type GridSpot, type Say } from './spots'

import type { MacView } from '../api/web'

const motion = vi.hoisted(() => ({ calm: false }))

vi.mock('motion/react', async importOriginal => ({
  ...(await importOriginal<typeof import('motion/react')>()),
  useReducedMotion: () => motion.calm,
}))

beforeEach(() => {
  motion.calm = false
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null)
  setTeam([
    {
      id: 'leaders',
      title: 'Leaders',
      what: '',
      members: [{ role: 'steward', kind: 'duty', nick: 'Nib', title: 'Steward', what: 'Triages issues' }],
    },
  ])
})
afterEach(cleanup)

const heroEl = (over: Partial<ComponentProps<typeof Hero>> = {}) => (
  <Hero
    act={{ kind: 'alone' }}
    mascot={() => <span data-testid="mascot" />}
    title="Hero"
    state="idle"
    tone="idle"
    actions={[]}
    {...over}
  />
)

const hero = (over: Partial<ComponentProps<typeof Hero>> = {}) => render(heroEl(over))

const wrapper = (c: HTMLElement) => c.querySelector('[data-home]')

const scene = (c: HTMLElement) => c.querySelector<HTMLElement>('[data-testid="scene"]')

const spots = (n: number) => ({
  kind: 'node' as const,
  id: 'stage',
  node: (
    <Spots
      spots={Array.from({ length: n }, (_, i) => (
        <Spot key={i} icon={Hammer} label={'Spot ' + i}>
          <span />
        </Spot>
      ))}
    />
  ),
})

const face = (n: number): Face => ({ key: 'f' + n, kind: 'robot', name: 'f' + n, tip: 'Face ' + n })

describe('Hero Bridge layout', () => {
  const Probe = () => {
    const slot = useContext(CrewSlot)
    return slot ? createPortal(<b data-testid="crew" />, slot) : null
  }

  it('places the scene and the crew slot', () => {
    const { container } = render(
      <LayoutContext.Provider value={{ kind: 'bridge' }}>{heroEl({ extra: <Probe /> })}</LayoutContext.Provider>,
    )
    const column = screen.getByTestId('page-slot').closest('.min-w-0')
    const stage = scene(container)?.closest('.min-w-0')
    expect(column?.contains(screen.getByTestId('crew'))).toBe(true)
    expect(column?.nextElementSibling).toBe(stage)
    expect(stage?.classList.contains('order-first')).toBe(true)
    expect(glow(container)?.classList.contains('-left-8')).toBe(true)
  })

  it.each([
    ['busy', { act: spots(4), tone: 'work' }],
    ['idle', {}],
    ['away', { away: true }],
    ['off', { off: 'not-live' }],
  ] as const)('keeps one scene height while %s, lower under the header', (_, over) => {
    const band = { slot: vi.fn(), report: vi.fn() }
    const height = (value: typeof band | null) => {
      const { container, unmount } = render(
        <LayoutContext.Provider value={{ kind: 'bridge' }}>
          <HeroBand.Provider value={value}>{heroEl(over)}</HeroBand.Provider>
        </LayoutContext.Provider>,
      )
      const box = scene(container)
      const halo = glow(container)
      if (value && halo) expect(halo.parentElement?.contains(box)).toBe(true)
      const px = box?.style.height
      unmount()
      return px
    }
    expect(height(band)).toBe('200px')
    expect(band.slot).toHaveBeenCalled()
    expect(height(null)).toBe('232px')
  })

  it('folds to one row with its form and actions', async () => {
    const band = { slot: vi.fn(), report: vi.fn(), folded: true }
    const { container } = render(
      <LayoutContext.Provider value={{ kind: 'bridge' }}>
        <HeroBand.Provider value={band}>
          {heroEl({
            who: 'steward',
            act: { kind: 'alone', line: 'Reads the queue' },
            stepper: <i data-testid="stepper" />,
            extra: <i data-testid="extra" />,
            crew: <Probe />,
            form: <i data-testid="form" />,
            note: 'since noon',
            actions: [{ label: 'Pause intake', onSelect: () => {} }],
          })}
        </HeroBand.Provider>
      </LayoutContext.Provider>,
    )
    const row = screen.getByTestId('hero-row')
    for (const id of ['mascot', 'stepper', 'crew']) expect(row.contains(screen.getByTestId(id))).toBe(true)
    expect(row.contains(screen.getByTestId('form'))).toBe(false)
    expect(within(row).getByText('idle').title).toBe('idle · Reads the queue')
    expect(within(row).getByText('Hero')).toBeTruthy()
    expect(screen.queryByTestId('extra')).toBeNull()
    expect(screen.queryByText('since noon')).toBeNull()
    expect(scene(container)).toBeNull()
    expect(row.contains(band.slot.mock.lastCall?.[0])).toBe(true)
    fireEvent.pointerDown(within(row).getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
    expect((await screen.findByRole('menu')).textContent).toBe('Pause intake')
  })

  it('draws the deputy in the folded row only, before the crew, and no box without one', () => {
    const page = (folded: boolean, deputy?: ComponentProps<typeof Hero>['deputy']) =>
      render(
        <LayoutContext.Provider value={{ kind: 'bridge' }}>
          <HeroBand.Provider value={{ slot: () => {}, report: () => {}, folded }}>
            {heroEl({ deputy, crew: <Probe /> })}
          </HeroBand.Provider>
        </LayoutContext.Provider>,
      )
    const after = (a: Element, b: Element) => !!(a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING)
    page(false, <i data-testid="deputy" />)
    expect(screen.queryByTestId('deputy')).toBeNull()
    cleanup()
    page(true, <i data-testid="deputy" />)
    const slot = screen.getByTestId('deputy')
    expect(screen.getByTestId('hero-row').contains(slot)).toBe(true)
    expect(slot.closest('[data-row]')).toBeTruthy()
    expect(after(slot, screen.getByTestId('crew'))).toBe(true)
    cleanup()
    page(true)
    expect(screen.getByTestId('hero-row').querySelector('[data-row]')).toBeNull()
  })

  it('folds by the button on its bottom line, outside a scrolling hero box', () => {
    const toggle = vi.fn()
    const page = (folded: boolean, fold?: () => void) => (
      <LayoutContext.Provider value={{ kind: 'bridge' }}>
        <HeroBand.Provider value={{ slot: () => {}, report: () => {}, folded, toggle: fold }}>
          <HeroBox>{heroEl()}</HeroBox>
        </HeroBand.Provider>
      </LayoutContext.Provider>
    )
    const { container, rerender } = render(page(false, toggle))
    const button = screen.getByRole('button', { name: 'Fold the hero' })
    expect(container.querySelector('[data-hero-box]')?.contains(button)).toBe(false)
    fireEvent.click(button)
    expect(toggle).toHaveBeenCalledOnce()
    rerender(page(true, toggle))
    expect(screen.getByRole('button', { name: 'Unfold the hero' })).toBeTruthy()
    rerender(page(true))
    expect(screen.queryByRole('button', { name: /the hero$/ })).toBeNull()
  })

  // A crew that draws itself a render after it lands in the slot, as measured tiles do.
  const Grown = () => {
    const [drawn, setDrawn] = useState(false)
    useLayoutEffect(() => setDrawn(true), [])
    return drawn ? <b data-testid="crew" /> : null
  }
  const Late = () => {
    const slot = useContext(CrewSlot)
    return slot ? createPortal(<Grown />, slot) : null
  }

  it.each([
    ['at once', Probe],
    ['a render late', Late],
  ])('plays the fold between heights that hold a crew drawn %s', async (_, Drawn) => {
    const animate = vi.fn((_: PropertyIndexedKeyframes) => ({ cancel: () => {} }))
    const observer = globalThis.ResizeObserver
    Reflect.set(
      globalThis,
      'ResizeObserver',
      class {
        seen: () => void
        constructor(seen: () => void) {
          this.seen = seen
        }
        observe() {
          this.seen()
        }
        disconnect() {}
      },
    )
    Reflect.set(Element.prototype, 'animate', animate)
    const tall = vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockImplementation(function (
      this: HTMLElement,
    ) {
      if (this.querySelector('[data-testid="hero-row"]')) return 48
      return this.querySelector('[data-testid="crew"]') ? 500 : 400
    })
    const page = (folded: boolean) => (
      <LayoutContext.Provider value={{ kind: 'bridge' }}>
        <HeroBand.Provider value={{ slot: () => {}, report: () => {}, folded }}>
          {heroEl({ crew: <Drawn /> })}
        </HeroBand.Provider>
      </LayoutContext.Provider>
    )
    try {
      const { rerender } = render(page(true))
      await act(async () => rerender(page(false)))
      const heights = animate.mock.calls.flatMap(([frames]) => (frames.height ? [frames.height] : []))
      expect(heights).toEqual([['48px', '500px']])
    } finally {
      cleanup()
      tall.mockRestore()
      Reflect.deleteProperty(Element.prototype, 'animate')
      Reflect.set(globalThis, 'ResizeObserver', observer)
    }
  })
})

describe('Hero form', () => {
  it('draws the open form before the stepper', () => {
    hero({ form: <i data-testid="form" />, stepper: <b data-testid="stepper" /> })
    const form = screen.getByTestId('form')
    const stepper = screen.getByTestId('stepper')
    expect(screen.getByTestId('page-slot').contains(form)).toBe(true)
    expect(form.compareDocumentPosition(stepper) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })
})

describe('Hero stand-in', () => {
  const standIn = { who: 'deputy', tip: 'Busy', href: '#/x', mascot: () => <span data-testid="stand" /> }
  const page = (folded: boolean, over: Partial<ComponentProps<typeof Hero>>) => (
    <LayoutContext.Provider value={{ kind: 'bridge' }}>
      <HeroBand.Provider value={{ slot: () => {}, report: () => {}, folded }}>
        {heroEl({ who: 'steward', ...over })}
      </HeroBand.Provider>
    </LayoutContext.Provider>
  )

  it.each([
    ['under the scene', false],
    ['in the folded row', true],
  ])('replaces the mascot %s, also over away, until it leaves', (_, folded) => {
    const { rerender } = render(page(folded, { standIn, away: true }))
    expect(screen.queryByTestId('mascot')).toBeNull()
    expect(screen.getByTestId('stand').closest('a')?.getAttribute('href')).toBe('#/x')
    expect(screen.getByTestId('stand').closest('a')?.textContent).toBe('')
    rerender(page(folded, { standIn: null }))
    expect(screen.queryByTestId('stand')).toBeNull()
    expect(screen.getByTestId('mascot')).toBeTruthy()
  })

  const kept: GridSpot = {
    key: 'kept',
    fit: { min: [1, 2], max: [1, 2], weight: 1 },
    icon: Hammer,
    label: 'Kept',
    node: <span data-testid="kept" />,
  }

  it('keeps the spot in place of the away say', () => {
    render(page(false, { standIn, away: true, kept }))
    expect(screen.getByTestId('kept')).toBeTruthy()
    expect(screen.queryByText('Gone for coffee')).toBeNull()
  })

  it('keeps the lamp of a feature that is off', () => {
    render(page(false, { standIn, off: 'not-live', kept }))
    expect(screen.queryByTestId('stand')).toBeNull()
    expect(screen.queryByTestId('kept')).toBeNull()
  })
})

describe('Hero tip', () => {
  it('carries nick, title and what of `who` on the mascot wrapper', () => {
    const { container } = hero({ who: 'steward' })
    expect(wrapper(container)?.getAttribute('title')).toBe('Nib · Steward\n\nTriages issues')
  })

  it('has no title for an unknown or unset `who`', () => {
    const unknown = hero({ who: 'nobody' })
    expect(wrapper(unknown.container)?.hasAttribute('title')).toBe(false)
    unknown.unmount()
    const unset = hero()
    expect(wrapper(unset.container)?.hasAttribute('title')).toBe(false)
  })
})

describe('Hero title line', () => {
  it('draws three button acts of four and lists all four first in ⋯', () => {
    const { container } = hero({
      actions: [
        { label: 'Act one', button: <button>One</button> },
        { label: 'Act two', button: <button>Two</button> },
        { label: 'Act three', button: <button>Three</button> },
        { label: 'Act four', button: <button>Four</button> },
        { label: 'Act five' },
      ],
    })
    const bar = container.querySelector('[data-testid="title-buttons"]')
    const more = bar?.querySelector('button[aria-label="More"]')
    expect(screen.getByText('One')).toBeTruthy()
    expect(screen.getByText('Two')).toBeTruthy()
    expect(screen.getByText('Three')).toBeTruthy()
    expect(screen.queryByText('Four')).toBeNull()
    if (!more) throw new Error('no ⋯ menu in the title line')
    fireEvent.pointerDown(more, { button: 0, ctrlKey: false })
    expect([...screen.getByRole('menu').children].map(i => i.textContent)).toEqual([
      'Act one',
      'Act two',
      'Act three',
      'Act four',
      'Act five',
    ])
  })

  it('hands onMenuClose to the ⋯ menu: preventDefault keeps focus off the trigger', async () => {
    const { container } = hero({
      actions: [{ label: 'Act one' }],
      onMenuClose: e => e.preventDefault(),
    })
    const more = container.querySelector<HTMLElement>('button[aria-label="More"]')
    if (!more) throw new Error('no ⋯ menu in the title line')
    fireEvent.pointerDown(more, { button: 0, ctrlKey: false })
    fireEvent.click(await screen.findByText('Act one'))
    await waitFor(() => expect(screen.queryByText('Act one')).toBeNull())
    expect(document.activeElement).not.toBe(more)
  })

  it('draws an icon-only button with its text in the tip and no text node', () => {
    hero({
      actions: [
        {
          label: 'Do it',
          button: (
            <button type="button" title="Do it" aria-label="Do it" className={headIcon}>
              <Hammer />
            </button>
          ),
        },
      ],
    })
    const btn = screen.getByRole('button', { name: 'Do it' })
    expect(btn.getAttribute('title')).toBe('Do it')
    expect(btn.textContent).toBe('')
    expect(btn.className).toContain('size-7')
  })

  it('says the reason on an empty act line while away or off, keeps a given line, drops it when compact', () => {
    const text = (props: Partial<Parameters<typeof hero>[0]>) => {
      const r = hero({ act: { kind: 'alone', line: '' }, ...props })
      const line = r.container.querySelector('[data-act]')?.textContent
      r.unmount()
      return line
    }
    expect(text({ away: true })).toBe('back when work comes')
    expect(text({ off: 'not-live', offTip: 'feature is down' })).toBe('feature is down')
    expect(text({ off: 'not-live' })).toBe('off · turn on in its feature')
    expect(text({ away: true, act: { kind: 'alone', line: 'mine' } })).toBe('mine')
    const compact = hero({ act: { kind: 'alone', line: '' }, compact: true })
    expect(compact.container.querySelector('[data-act]')).toBeNull()
  })

  it('cuts a long act line, the whole text in its tip', () => {
    const long = 'checking '.repeat(30).trim()
    const { container } = hero({ act: { kind: 'alone', line: long } })
    const line = container.querySelector('.h-\\[18px\\]')
    expect(line?.className).toContain('truncate')
    expect(line?.getAttribute('title')).toBe(long)
  })

  it('cuts a long name to one line, the whole name in its tip', () => {
    const long = 'Longnick the Second of the Pictures Lesson'
    hero({ title: long })
    const name = screen.getByTitle(long)
    expect(name.className).toContain('truncate')
    expect(name.textContent).toBe(long)
  })

  it('truncates a long state and keeps the title', () => {
    const long = 'held · work-net, tasks, reviews, plugins: work-net'
    const { container } = hero({
      title: 'Patrol',
      state: long,
      actions: [{ label: 'One', button: <button>One</button> }],
    })
    const state = screen.getByTitle(long)
    expect(state.className).toContain('truncate')
    expect(state.className).toContain('min-w-0')
    expect(state.textContent).toBe(long)
    expect(screen.getByText('Patrol')).toBeTruthy()
    expect(container.querySelector('[data-testid="title-buttons"]')).not.toBeNull()
  })
})

describe('Hero untitled', () => {
  const props = {
    act: { kind: 'alone' as const, line: 'next up' },
    actions: [{ label: 'Act one', button: <button>One</button> }],
    note: 'a note',
  }

  it('drops the title line: no title, buttons or ⋯, the scene and act line stay', () => {
    const { container } = hero({ ...props, untitled: true })
    expect(screen.queryByText('Hero')).toBeNull()
    expect(screen.queryByText('One')).toBeNull()
    expect(screen.queryByText('a note')).toBeNull()
    expect(container.querySelector('[data-testid="title-buttons"]')).toBeNull()
    expect(screen.queryByRole('button', { name: 'More' })).toBeNull()
    expect(scene(container)).not.toBeNull()
    expect(container.querySelector('[title="next up"]')).not.toBeNull()
  })

  it('keeps the title line without it', () => {
    const { container } = hero(props)
    expect(screen.getByText('Hero')).toBeTruthy()
    expect(screen.getByText('One')).toBeTruthy()
    expect(container.querySelector('[data-testid="title-buttons"]')).not.toBeNull()
  })
})

describe('Hero work dot', () => {
  const dot = (c: HTMLElement) => c.querySelector<HTMLElement>('[data-now]')

  it('follows `now`: busy pulses, ok and fail flash', () => {
    const busy = hero({ now: 'busy' })
    expect(dot(busy.container)?.getAttribute('data-now')).toBe('busy')
    expect(busy.container.querySelector('[data-now] .animate-pulse')).not.toBeNull()
    cleanup()
    const ok = hero({ now: 'ok' })
    expect(dot(ok.container)?.getAttribute('data-now')).toBe('ok')
    expect(ok.container.querySelector('[data-now] .mark-pop')).not.toBeNull()
    cleanup()
    const fail = hero({ now: 'fail' })
    expect(dot(fail.container)?.getAttribute('data-now')).toBe('fail')
  })

  it('reads the tone without `now`: work is busy, the rest sleep still', () => {
    const work = hero({ tone: 'work' })
    expect(dot(work.container)?.getAttribute('data-now')).toBe('busy')
    cleanup()
    const idle = hero({ tone: 'idle' })
    expect(dot(idle.container)?.getAttribute('data-now')).toBe('sleep')
    expect(idle.container.querySelector('[data-now] .animate-pulse')).toBeNull()
  })

  it('sleeps while the agent is away or off, whatever `now` says', () => {
    const away = hero({ away: true, now: 'busy', tone: 'work' })
    expect(dot(away.container)?.getAttribute('data-now')).toBe('sleep')
    cleanup()
    const off = hero({ off: 'not-live', now: 'busy', tone: 'work' })
    expect(dot(off.container)?.getAttribute('data-now')).toBe('sleep')
  })

  it('sits between the title and the state word', () => {
    const { container } = hero({ now: 'busy', state: 'working' })
    const line = container.querySelector('[data-testid="title-buttons"]')?.parentElement
    const kids = Array.from(line?.children ?? [])
    const at = kids.findIndex(k => k.hasAttribute('data-now'))
    expect(kids[at - 1]?.textContent).toBe('Hero')
    expect(kids[at + 1]?.textContent).toBe('working')
  })
})

describe('Hero home zone', () => {
  it('draws no label, the state icons, two guests with +3 and the expert with the conference badge', () => {
    const { container } = hero({
      icons: [<span key="i" data-testid="icon" />],
      guests: [1, 2, 3, 4, 5].map(face),
      expert: face(9),
    })
    expect(container.querySelector('[data-testid="scene"] :is(.text-time, .text-label)')).toBeNull()
    expect(screen.getByTestId('icon')).toBeTruthy()
    const guests = container.querySelector('[data-testid="guests"]')
    expect(guests?.querySelectorAll('button')).toHaveLength(2)
    expect(guests?.textContent).toContain('+3')
    expect(container.querySelector('[data-testid="expert"] [aria-label="conference"]')).not.toBeNull()
  })
})

type Seen = { cb: (e: { isIntersecting: boolean }[]) => void }

// A recording 2D context, a counting rAF, a capturing IntersectionObserver and a switch for the tab's visibility.
const canvas = () => {
  const ctx = {
    setTransform: vi.fn(),
    clearRect: vi.fn(),
    fillRect: vi.fn(),
    createRadialGradient: vi.fn(() => ({ addColorStop: vi.fn() })),
    globalCompositeOperation: '',
    fillStyle: '',
  }
  const raf = vi.fn((_cb: FrameRequestCallback) => 1)
  const caf = vi.fn()
  const seen: Seen[] = []
  class Observer {
    constructor(cb: Seen['cb']) {
      seen.push({ cb })
    }
    observe() {}
    unobserve() {}
    disconnect() {}
  }
  const was = {
    raf: Reflect.get(globalThis, 'requestAnimationFrame'),
    caf: Reflect.get(globalThis, 'cancelAnimationFrame'),
    io: Reflect.get(globalThis, 'IntersectionObserver'),
  }
  Reflect.set(globalThis, 'requestAnimationFrame', raf)
  Reflect.set(globalThis, 'cancelAnimationFrame', caf)
  Reflect.set(globalThis, 'IntersectionObserver', Observer)
  const getContext = HTMLCanvasElement.prototype.getContext
  Object.defineProperty(HTMLCanvasElement.prototype, 'getContext', {
    configurable: true,
    writable: true,
    value: () => ctx,
  })
  let visible = 'visible'
  Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => visible })
  return {
    ctx,
    raf,
    caf,
    onScreen: (isIntersecting: boolean) => act(() => seen.forEach(s => s.cb([{ isIntersecting }]))),
    tab: (v: 'visible' | 'hidden') => {
      visible = v
      act(() => void document.dispatchEvent(new Event('visibilitychange')))
    },
    restore: () => {
      Reflect.set(globalThis, 'requestAnimationFrame', was.raf)
      Reflect.set(globalThis, 'cancelAnimationFrame', was.caf)
      Reflect.set(globalThis, 'IntersectionObserver', was.io)
      Object.defineProperty(HTMLCanvasElement.prototype, 'getContext', {
        configurable: true,
        writable: true,
        value: getContext,
      })
      Reflect.deleteProperty(document, 'visibilityState')
    },
  }
}

const glow = (c: HTMLElement) => c.querySelector<HTMLElement>('[data-testid="hero-glow"]')

describe('Hero light', () => {
  let env: ReturnType<typeof canvas>
  beforeEach(() => {
    env = canvas()
  })
  afterEach(() => env.restore())

  it.each(['work', 'you', 'fail', 'done', 'idle'] as const)('takes the %s tone on the canvas', tone => {
    const { container } = hero({ tone })
    expect(glow(container)?.tagName).toBe('CANVAS')
    expect(glow(container)?.dataset.tone).toBe(tone)
    expect(glow(container)?.className).not.toMatch(/hero-glow-/)
  })

  it.each(['work', 'you', 'fail'] as const)('animates %s', tone => {
    hero({ tone })
    expect(env.raf).toHaveBeenCalled()
    expect(env.ctx.fillRect).not.toHaveBeenCalled()
  })

  it.each(['done', 'idle'] as const)('holds %s on one frame', tone => {
    hero({ tone })
    expect(env.raf).not.toHaveBeenCalled()
    expect(env.ctx.clearRect).toHaveBeenCalledTimes(1)
  })

  it('stops off screen and starts again on return', () => {
    hero({ tone: 'work' })
    env.onScreen(false)
    expect(env.caf).toHaveBeenCalled()
    env.raf.mockClear()
    env.ctx.clearRect.mockClear()
    env.onScreen(true)
    expect(env.raf).toHaveBeenCalled()
  })

  it('stops in a hidden tab and starts again when it shows', () => {
    hero({ tone: 'you' })
    env.tab('hidden')
    expect(env.caf).toHaveBeenCalled()
    env.raf.mockClear()
    env.tab('visible')
    expect(env.raf).toHaveBeenCalled()
  })

  it('draws one frame and schedules none under reduced motion', () => {
    motion.calm = true
    hero({ tone: 'work' })
    expect(env.raf).not.toHaveBeenCalled()
    expect(env.ctx.clearRect).toHaveBeenCalledTimes(1)
  })

  it('keeps the old glow in Before', () => {
    const { container } = render(
      <Before.Provider value>
        <Hero act={{ kind: 'alone' }} mascot={() => <span />} title="Hero" state="work" tone="work" actions={[]} />
      </Before.Provider>,
    )
    expect(glow(container)?.tagName).toBe('DIV')
    expect(glow(container)?.className).toContain('hero-glow-breathe')
    expect(env.raf).not.toHaveBeenCalled()
  })

  it('is out while the agent is off or away', () => {
    for (const over of [{ off: 'not-ready' as const }, { away: true, who: 'steward' }]) {
      const { container, unmount } = hero({ tone: 'work', ...over })
      expect(glow(container)).toBeNull()
      unmount()
    }
  })
})

describe('Hero layers', () => {
  let env: ReturnType<typeof canvas>
  beforeEach(() => {
    env = canvas()
  })
  afterEach(() => env.restore())

  it('keeps the layers still under the pointer', () => {
    const { container } = hero({ tone: 'idle' })
    const root = container.firstElementChild
    if (!root) throw new Error('no hero')
    act(() => void root.dispatchEvent(new MouseEvent('pointermove', { clientX: 100, clientY: 100 })))
    expect(container.querySelector('[style*="translate3d"]')).toBeNull()
    expect(scene(container)?.children[2]?.className).toContain('overflow-hidden')
  })
})

describe('Hero away', () => {
  it.each([
    ['mechanic', 'empty garage', 'Tinkering in the garage'],
    ['inspector', 'empty board', 'Pinning notes'],
    ['steward', 'empty mug', 'Gone for coffee'],
  ])('draws the empty scene of %s in place of the critter, with the word away and its say', (who, name, say) => {
    hero({ who, away: true, state: 'idle', act: { kind: 'alone', text: 'All clear' } })
    expect(screen.getByRole('img', { name })).toBeTruthy()
    expect(screen.queryByTestId('mascot')).toBeNull()
    expect(screen.getByText('away')).toBeTruthy()
    expect(screen.queryByText('idle')).toBeNull()
    expect(screen.getByText(say)).toBeTruthy()
    expect(screen.queryByText('All clear')).toBeNull()
  })

  it('pins a sticker on the board for each click', () => {
    const { container } = hero({ who: 'inspector', away: true })
    const board = screen.getByRole('button', { name: 'empty board' })
    fireEvent.click(board)
    fireEvent.click(board)
    expect(container.querySelectorAll('[data-testid="sticker"]')).toHaveLength(2)
  })

  it('rolls the garage door up on a click and down on the next', () => {
    const { container } = hero({ who: 'mechanic', away: true })
    const door = () => container.querySelector('rect.away-move')?.getAttribute('height')
    expect(door()).toBe('21')
    fireEvent.click(screen.getByRole('button', { name: 'empty garage' }))
    expect(door()).toBe('7')
    fireEvent.click(screen.getByRole('button', { name: 'empty garage' }))
    expect(door()).toBe('21')
  })

  it('warms the mug on a click', () => {
    const { container } = hero({ who: 'steward', away: true })
    expect(container.querySelector('.away-puff')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'empty mug' }))
    expect(container.querySelectorAll('.away-puff')).toHaveLength(3)
  })
})

describe('Hero off', () => {
  it('draws the lamp and its switch in place of the critter, Lights out. until the switch lights it', async () => {
    const { container } = hero({ off: 'not-ready', act: { kind: 'alone', text: 'All clear' } })
    expect(container.querySelector('svg.bulb-sway')).not.toBeNull()
    expect(screen.queryByTestId('mascot')).toBeNull()
    expect(screen.getByText('Lights out.')).toBeTruthy()
    expect(screen.queryByText('All clear')).toBeNull()
    const light = screen.getByRole('button', { name: 'Light switch' })
    expect(light.getAttribute('aria-pressed')).toBe('false')
    fireEvent.click(light)
    expect(light.getAttribute('aria-pressed')).toBe('true')
    expect(await screen.findByText('Still nobody.')).toBeTruthy()
  })

  it('starts lit when asked', () => {
    hero({ off: 'not-live', lit: true })
    expect(screen.getByRole('button', { name: 'Light switch' }).getAttribute('aria-pressed')).toBe('true')
    expect(screen.getByText('Still nobody.')).toBeTruthy()
  })
})

describe('Hero deck', () => {
  const deck: Say[] = [
    { text: '3 runs today', tone: 'idle' },
    { text: 'Oldest ask waits 2 days', sub: 'from renovator', tone: 'idle' },
  ]
  const tick = (ms: number) => act(() => void vi.advanceTimersByTime(ms))

  beforeEach(() => vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] }))
  afterEach(() => vi.useRealTimers())

  it('says a deck line in place of the lamp constant, the constant without a deck', () => {
    hero({ off: 'not-ready', deck })
    expect(screen.getByText('3 runs today')).toBeTruthy()
    expect(screen.queryByText('Lights out.')).toBeNull()
    cleanup()
    hero({ off: 'not-ready', deck: [] })
    expect(screen.getByText('Lights out.')).toBeTruthy()
  })

  it('says the role line with the fact beneath it when away, its own sub without a deck', () => {
    hero({ who: 'mechanic', away: true, deck })
    expect(screen.getByText('Tinkering in the garage')).toBeTruthy()
    expect(screen.getByText('3 runs today')).toBeTruthy()
    expect(screen.queryByText('back when something breaks')).toBeNull()
    cleanup()
    hero({ who: 'mechanic', away: true })
    expect(screen.getByText('back when something breaks')).toBeTruthy()
  })

  it('puts the tip label in front of a tip under the away say, and lets the fact wrap', () => {
    const tip = 'scripts/patrol task show — Show one task, its stages and what waits on whom'
    hero({ who: 'mechanic', away: true, deck: [{ text: tip, sub: 'tip', tone: 'idle' }] })
    const sub = screen.getByText('tip · ' + tip)
    expect(sub.className).toContain('line-clamp-2')
    expect(sub.className).not.toContain('truncate')
  })

  it('moves to the next line on the slow timer and wraps round', () => {
    hero({ off: 'not-live', deck })
    tick(19_999)
    expect(screen.getByText('3 runs today')).toBeTruthy()
    tick(1)
    expect(screen.getByText('Oldest ask waits 2 days')).toBeTruthy()
    expect(screen.getByText('from renovator')).toBeTruthy()
    tick(20_000)
    expect(screen.getByText('3 runs today')).toBeTruthy()
  })

  it('moves to the next line on a click of the line', () => {
    hero({ off: 'not-live', deck })
    fireEvent.click(screen.getByRole('button', { name: /3 runs today/ }))
    expect(screen.getByText('Oldest ask waits 2 days')).toBeTruthy()
  })

  it('moves to the next line on a poke of the away scene', () => {
    hero({ who: 'steward', away: true, deck })
    fireEvent.click(screen.getByRole('button', { name: 'empty mug' }))
    expect(screen.getByText('Oldest ask waits 2 days')).toBeTruthy()
  })

  it('draws a lone line as plain text and never ticks', () => {
    hero({ off: 'not-live', deck: deck.slice(0, 1) })
    expect(screen.queryByRole('button', { name: /3 runs today/ })).toBeNull()
    tick(60_000)
    expect(screen.getByText('3 runs today')).toBeTruthy()
  })
})

describe('Hero spots', () => {
  const grid = (spots: GridSpot[]) => render(<GridSpots spots={spots} />)
  const gridSpot = (key: string, fit: GridSpot['fit']): GridSpot => ({
    key,
    fit,
    icon: Hammer,
    label: 'Label ' + key,
    node: (
      <Spot key={key} icon={Hammer} label={'Label ' + key}>
        <span />
      </Spot>
    ),
  })
  const cellOf = (label: string) => screen.getByText(label).closest<HTMLElement>('[style*="grid-column"]')

  it('keeps one scene height with and without a mini chip', () => {
    const one = (key: string, weight: number) => gridSpot(key, { min: [4, 4], max: [4, 4], weight })
    const act = (spots: GridSpot[]) => ({ kind: 'node' as const, id: 'stage', node: <GridSpots spots={spots} /> })
    const { container, rerender } = hero({ act: act([one('a', 2), one('b', 1)]) })
    expect(scene(container)?.style.height).toBe('188px')
    rerender(heroEl({ act: act([one('a', 2)]) }))
    expect(scene(container)?.style.height).toBe('188px')
  })

  it('keeps a lone spot at its max size', () => {
    grid([gridSpot('a', { min: [2, 1], max: [2, 2], weight: 1, alone: [4, 4] })])
    expect(cellOf('Label a')?.style.gridColumn).toBe('1 / span 2')
    expect(cellOf('Label a')?.style.gridRow).toBe('1 / span 2')
  })

  it('shrinks a lighter spot where it stands to seat a heavier new one on a full grid', () => {
    const at = (key: string, weight: number, min: [number, number], max: [number, number]) =>
      gridSpot(key, { min, max, weight })
    const [run, next] = [at('run', 9, [2, 2], [2, 2]), at('next', 10, [2, 2], [2, 2])]
    const [outside, late] = [at('outside', 5, [2, 2], [4, 2]), at('late', 8, [2, 1], [2, 2])]
    const { rerender } = render(<GridSpots spots={[run, next, outside]} />)
    rerender(<GridSpots spots={[run, next, outside, late]} />)
    expect(cellOf('Label outside')?.style.gridColumn).toBe('1 / span 2')
    expect(cellOf('Label outside')?.style.gridRow).toBe('3 / span 2')
    expect(cellOf('Label late')?.style.gridColumn).toBe('3 / span 2')
    expect(screen.queryByTestId('mini-chip')).toBeNull()
  })

  it('keeps every staying spot’s cells and never overlaps as the set changes', async () => {
    const at = (key: string, weight: number) => gridSpot(key, { min: [2, 2], max: [2, 2], weight })
    const [a, b, c, d, e] = [at('a', 1), at('b', 2), at('c', 3), at('d', 5), at('e', 4)]
    const page = (...spots: GridSpot[]) => <GridSpots spots={spots} say={{ text: 'Watching', tone: 'done' }} />
    const { container, rerender } = render(page(a, b))
    // Each spot's [column, row], after checking that no two cells on screen share a unit.
    const cells = () => {
      const used = new Set<string>()
      const out: Record<string, number[]> = {}
      for (const el of container.querySelectorAll<HTMLElement>('[style*="grid-column"]')) {
        const [col, cols] = el.style.gridColumn.split(' / span ').map(Number)
        const [row, rows] = el.style.gridRow.split(' / span ').map(Number)
        for (let x = col; x < col + cols; x++)
          for (let y = row; y < row + rows; y++) {
            expect(used.has(x + ':' + y)).toBe(false)
            used.add(x + ':' + y)
          }
        out[el.textContent?.replace('Label ', '') ?? ''] = [col, row]
      }
      return out
    }
    const chips = () => screen.queryAllByTestId('mini-chip').map(m => m.getAttribute('aria-label'))

    expect(cells()).toEqual({ b: [1, 1], a: [3, 1] })
    rerender(page(a, b, c))
    expect(cells()).toEqual({ b: [1, 1], a: [3, 1], c: [1, 3] })
    rerender(page(a, c))
    expect(cells()).toEqual({ b: [1, 1], a: [3, 1], c: [1, 3] })
    rerender(page(a, c, d, e))
    expect(cells()).toEqual({ b: [1, 1], a: [3, 1], c: [1, 3], d: [3, 3] })
    expect(chips()).toEqual(['Label e'])
    await waitFor(() => expect(cells()).toEqual({ a: [3, 1], c: [1, 3], d: [3, 3], e: [1, 1] }))
    expect(chips()).toEqual([])
    rerender(page())
    expect(screen.queryByText('Watching')).toBeNull()
    expect(await screen.findByText('Watching')).toBeTruthy()
  })

  it('keeps every staying mini chip’s slot as the set changes', async () => {
    const row = (key: string, weight: number) => gridSpot(key, { min: [4, 1], max: [4, 1], weight })
    const [g1, g2, g3, g4] = [row('g1', 100), row('g2', 99), row('g3', 98), row('g4', 97)]
    const [x, y, z, w, v] = [row('x', 3), row('y', 2), row('z', 1), row('w', 50), row('v', 60)]
    const page = (...spots: GridSpot[]) => <GridSpots spots={spots} />
    const { rerender } = render(page(g1, g2, g3, g4, x, y, z))
    // Each chip's index among the strip's cells.
    const slots = () =>
      Object.fromEntries(
        screen.getAllByTestId('mini-chip').map(m => {
          const cells = Array.from(m.closest('.justify-start')?.children ?? [])
          return [m.getAttribute('aria-label')?.replace('Label ', ''), cells.findIndex(c => c.contains(m))]
        }),
      )

    expect(slots()).toEqual({ x: 0, y: 1, z: 2 })
    rerender(page(g1, g2, g3, g4, x, z))
    expect(slots()).toEqual({ x: 0, z: 2 })
    rerender(page(g1, g2, g3, g4, x, z, w))
    expect(slots()).toEqual({ x: 0, w: 1, z: 2 })
    rerender(page(g1, g2, g3, g4, x, z, w, v))
    expect(slots()).toEqual({ x: 0, w: 1, z: 2, v: 3 })
    // g4's row goes to the heaviest chip, v, then g3's to w in the middle of the strip.
    rerender(page(g1, g2, g3, x, z, w, v))
    await waitFor(() => expect(slots()).toEqual({ x: 0, w: 1, z: 2 }))
    rerender(page(g1, g2, x, z, w, v))
    await waitFor(() => expect(slots()).toEqual({ x: 0, z: 2 }))
  })

  it('closes the mini strip’s holes after a quiet delay, not under focus', () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    const row = (key: string, weight: number) => gridSpot(key, { min: [4, 1], max: [4, 1], weight })
    const big = [row('g1', 100), row('g2', 99), row('g3', 98), row('g4', 97)]
    const [x, y, z, w] = [row('x', 4), row('y', 3), row('z', 2), row('w', 1)]
    const page = (...spots: GridSpot[]) => <GridSpots spots={[...big, ...spots]} />
    const { rerender } = render(page(x, y, z, w))
    const slots = () =>
      Object.fromEntries(
        screen.getAllByTestId('mini-chip').map(m => {
          const cells = Array.from(m.closest('.justify-start')?.children ?? [])
          return [m.getAttribute('aria-label')?.replace('Label ', ''), cells.findIndex(c => c.contains(m))]
        }),
      )
    const wait = (ms: number) =>
      act(() => {
        vi.advanceTimersByTime(ms)
      })

    rerender(page(x, z, w))
    wait(4000)
    rerender(page(x, w))
    wait(4999)
    expect(slots()).toEqual({ x: 0, w: 3 })
    wait(1)
    expect(slots()).toEqual({ x: 0, w: 1 })

    rerender(page(x, w, y))
    const held = screen.getByRole('button', { name: 'Label y' })
    act(() => held.focus())
    rerender(page(w, y))
    wait(15000)
    expect(slots()).toEqual({ w: 1, y: 2 })
    act(() => held.blur())
    wait(5000)
    expect(slots()).toEqual({ w: 0, y: 1 })
    vi.useRealTimers()
  })

  it.each([
    [false, 'scale(0.9)'],
    [true, ''],
  ])('enters a spot with reduced motion %s from transform "%s"', (calm, transform) => {
    motion.calm = calm
    grid([gridSpot('a', { min: [2, 2], max: [2, 2], weight: 1 })])
    expect(screen.getByTestId('spot').style.transform).toBe(transform)
  })

  it('draws a spot without a frame', () => {
    const { container } = grid([gridSpot('a', { min: [2, 2], max: [2, 2], weight: 1 })])
    expect(container.querySelector('[data-testid="spot"]')?.className).not.toMatch(/\bborder\b/)
  })

  it('draws a mini chip as its icon alone, the label for assistive tech, the strip from the left', () => {
    const { container } = render(
      <MiniStrip
        chips={[
          gridSpot('a', { min: [1, 1], max: [1, 1], weight: 1 }),
          { ...gridSpot('b', { min: [1, 1], max: [1, 1], weight: 1 }), busy: true },
        ]}
      />,
    )
    const chips = screen.getAllByTestId('mini-chip')
    expect(chips.map(c => c.textContent)).toEqual(['', ''])
    expect(chips.map(c => c.getAttribute('aria-label'))).toEqual(['Label a', 'Label b'])
    expect(chips.map(c => c.getAttribute('title'))).toEqual([null, null])
    expect(chips[1].querySelector('svg')?.getAttribute('class')).toContain('animate-pulse')
    expect(container.firstElementChild?.className).toContain('justify-start')
  })

  describe('hover card', () => {
    const tall = (key: string, fit: GridSpot['fit']): GridSpot => ({
      ...gridSpot(key, fit),
      node: (
        <Spot key={key} icon={Hammer} label={'Label ' + key} text="head">
          <span>{'Full facts ' + key}</span>
        </Spot>
      ),
    })
    const hover = (el: Element) => {
      fireEvent.focus(el)
      return screen.findByRole('tooltip')
    }

    it('opens on a spot placed below its full size, drawing it at the full size', async () => {
      grid([
        tall('a', { min: [2, 1], max: [2, 1], weight: 2, alone: [4, 2] }),
        tall('b', { min: [2, 1], max: [2, 1], weight: 1, alone: [4, 2] }),
      ])
      expect(screen.queryByText('Full facts a')).toBeNull()
      const card = await hover(cellOf('Label a')?.firstElementChild?.firstElementChild ?? document.body)
      const full = within(card).getByTestId('spot-card')
      expect(full.style.width).toBe('314px')
      // the card's width less its 12px padding and 1px border on each side holds the 4-unit spot whole
      expect(parseFloat(card.style.width) - 2 * (12 + 1)).toBeGreaterThanOrEqual(parseFloat(full.style.width))
      expect(full.style.height).toBe('66px')
      expect(within(card).getByText('Full facts a')).toBeTruthy()
      const cut = [within(card).getByText('Label a'), screen.getByText('Label b')]
      expect(cut.map(l => l.classList.contains('truncate'))).toEqual([false, true])
    })

    it('opens no card on a spot at its full size', async () => {
      grid([tall('a', { min: [2, 2], max: [2, 2], weight: 2 }), tall('b', { min: [2, 2], max: [2, 2], weight: 1 })])
      fireEvent.focus(cellOf('Label a')?.firstElementChild?.firstElementChild ?? document.body)
      await act(() => new Promise(r => setTimeout(r, 20)))
      expect(screen.queryByRole('tooltip')).toBeNull()
    })

    it('opens a focused spot’s card and lets Esc through', async () => {
      const spots = [
        tall('a', { min: [2, 1], max: [2, 1], weight: 2, alone: [4, 2] }),
        tall('b', { min: [2, 1], max: [2, 1], weight: 1, alone: [4, 2] }),
      ]
      grid(spots)
      expect(screen.queryByRole('group', { name: 'Label a' })).toBeNull()
      cleanup()
      render(
        <BigScene.Provider value="low">
          <GridSpots spots={spots} />
        </BigScene.Provider>,
      )
      const stop = screen.getByRole('group', { name: 'Label a' })
      expect(stop.tabIndex).toBe(0)
      act(() => stop.focus())
      await screen.findByRole('tooltip')
      expect(fireEvent.keyDown(stop, { key: 'Escape' })).toBe(true)
      await waitFor(() => expect(screen.queryByRole('tooltip')).toBeNull())
    })

    it('opens on a mini chip with the spot at its full size', async () => {
      render(<MiniStrip chips={[tall('a', { min: [2, 1], max: [2, 2], weight: 1 })]} />)
      const card = await hover(screen.getByTestId('mini-chip'))
      expect(within(card).getByText('Full facts a')).toBeTruthy()
      expect(within(card).getByTestId('spot-card').style.height).toBe('66px')
    })

    it('opens on the +N chip with every hidden spot', async () => {
      const chips = Array.from({ length: 9 }, (_, i) => tall('s' + i, { min: [2, 1], max: [2, 2], weight: 1 }))
      render(<MiniStrip chips={chips} />)
      const all = screen.getAllByTestId('mini-chip')
      expect(all).toHaveLength(8)
      expect(all[7].textContent).toBe('+2')
      const card = await hover(all[7])
      expect(within(card).getAllByTestId('spot-card')).toHaveLength(2)
      expect(within(card).getByText('Full facts s7')).toBeTruthy()
      expect(within(card).getByText('Full facts s8')).toBeTruthy()
    })
  })

  it('cuts a say to two lines, the whole say in its tip', () => {
    const long = 'Ships the pictures lesson migration after the reviewers settle the last should on rounding'
    render(<SayLine say={{ text: long, tone: 'work' }} />)
    const say = screen.getByTitle(long)
    expect(say.className).toContain('line-clamp-2')
  })
})

describe('Hero live critter', () => {
  const live = (c: HTMLElement) => c.querySelector<HTMLElement>('.critter-live')
  const look = (el: HTMLElement | null, name: string) => parseFloat(el?.style.getPropertyValue(name) ?? '')
  const tick = (ms: number) => act(() => void vi.advanceTimersByTime(ms))
  const must = <T,>(el: T | null | undefined, what: string): T => {
    if (!el) throw new Error('no ' + what)
    return el
  }
  const bandOf = (c: HTMLElement) => must(c.querySelector('[data-hero]'), '[data-hero] band')
  const botOf = (c: HTMLElement) => must(live(c), '.critter-live wrapper')

  beforeEach(() => {
    motion.calm = false
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    vi.spyOn(Math, 'random').mockReturnValue(0.5)
    vi.spyOn(window, 'requestAnimationFrame').mockImplementation(cb => {
      cb(0)
      return 1
    })
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 0, 0))
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  it('sets look vars on pointer move over the hero and resets them on leave', () => {
    const { container } = hero({ who: 'patrol', tone: 'work' })
    const band = bandOf(container)
    fireEvent.pointerMove(band, { clientX: 120, clientY: 0 })
    const el = live(container)
    expect(look(el, '--look-x')).toBeGreaterThan(0)
    expect(look(el, '--look-x')).toBeLessThanOrEqual(1.5)
    expect(look(el, '--head-tilt')).toBeGreaterThan(0)
    expect(look(el, '--head-tilt')).toBeLessThanOrEqual(4)
    fireEvent.pointerLeave(band)
    expect(look(el, '--look-x')).toBe(0)
    expect(look(el, '--head-tilt')).toBe(0)
  })

  it('blinks on a 3 to 6 s timer', () => {
    const { container } = hero({ who: 'patrol', tone: 'work' })
    tick(4499)
    expect(live(container)?.classList.contains('blink')).toBe(false)
    tick(1)
    expect(live(container)?.classList.contains('blink')).toBe(true)
    tick(150)
    expect(live(container)?.classList.contains('blink')).toBe(false)
  })

  it('pokes on a click and clears the poke after the reaction', () => {
    const { container } = hero({ who: 'patrol', tone: 'work' })
    fireEvent.click(botOf(container))
    expect(live(container)?.classList.contains('poked')).toBe(true)
    tick(500)
    expect(live(container)?.classList.contains('poked')).toBe(false)
  })

  it('poses by the hero tone', () => {
    const { container, rerender } = hero({ who: 'patrol', tone: 'work' })
    expect(live(container)?.dataset.pose).toBe('work')
    for (const tone of ['fail', 'done', 'you'] as const) {
      rerender(heroEl({ who: 'patrol', tone }))
      expect(live(container)?.dataset.pose).toBe(tone)
    }
  })

  it('sleeps on tone idle: no look, no blink, a click still pokes', () => {
    const { container } = hero({ who: 'patrol', tone: 'idle' })
    fireEvent.pointerMove(bandOf(container), { clientX: 120, clientY: 0 })
    expect(look(live(container), '--look-x')).toBe(0)
    tick(10000)
    expect(live(container)?.classList.contains('blink')).toBe(false)
    fireEvent.click(botOf(container))
    expect(live(container)?.classList.contains('poked')).toBe(true)
  })

  it('stills under reduced motion: no look, no blink, no poke', () => {
    motion.calm = true
    const { container } = hero({ who: 'patrol', tone: 'work' })
    fireEvent.pointerMove(bandOf(container), { clientX: 120, clientY: 0 })
    expect(look(live(container), '--look-x')).toBe(0)
    tick(10000)
    expect(live(container)?.classList.contains('blink')).toBe(false)
    fireEvent.click(botOf(container))
    expect(live(container)?.classList.contains('poked')).toBe(false)
  })

  it('wraps only the live heroes of patrol and the leaders', () => {
    const others = [{ who: 'patrol', away: true }, { who: 'patrol', off: 'not-live' as const }, { who: 'nobody' }, {}]
    for (const over of others) {
      const { container, unmount } = hero({ tone: 'work', ...over })
      expect(live(container)).toBeNull()
      unmount()
    }
    const lives = [
      'patrol',
      'steward',
      'foreman',
      'inspector',
      'planner',
      'chat',
      'review',
      'rollout',
      'scout',
      'kitten',
      'coder',
      'user',
    ]
    for (const who of lives) {
      const { container, unmount } = hero({ tone: 'work', who })
      expect(live(container)).not.toBeNull()
      unmount()
    }
  })

  it('poses the new live heroes by tone', () => {
    for (const who of ['planner', 'user']) {
      for (const tone of ['work', 'fail', 'done', 'you', 'idle'] as const) {
        const { container, unmount } = hero({ who, tone })
        expect(live(container)?.getAttribute('data-pose')).toBe(tone)
        unmount()
      }
    }
  })
})

describe('Hero events', () => {
  const tick = (ms: number) => act(() => void vi.advanceTimersByTime(ms))
  const pose = (c: HTMLElement) => c.querySelector('[data-testid="mascot"]')?.getAttribute('data-tone')
  const runSpot = {
    kind: 'node' as const,
    id: 'stage',
    node: (
      <Spots
        spots={[
          <Spot key="run" icon={Hammer} label="Run" anchor="run">
            <span />
          </Spot>,
        ]}
      />
    ),
  }
  const events = (over: Partial<ComponentProps<typeof Hero>> = {}) =>
    heroEl({
      who: 'steward',
      tone: 'work',
      act: runSpot,
      mascot: (_, tone) => <span data-testid="mascot" data-tone={tone} />,
      ...over,
    })

  beforeEach(() => vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] }))
  afterEach(() => vi.useRealTimers())

  it('marks the critter’s box as home', () => {
    const { container } = render(events())
    const mascot = container.querySelector('[data-testid="mascot"]')
    expect(container.querySelector('[data-home]')?.contains(mascot)).toBe(true)
  })

  it('poses a run beat’s kind when its dot lands, then goes back to the tone', () => {
    const { container } = render(events({ beats: [{ key: 1, run: true, kind: 'fail' }] }))
    expect(pose(container)).toBe('work')
    tick(800)
    expect(pose(container)).toBe('fail')
    tick(1399)
    expect(pose(container)).toBe('fail')
    tick(1)
    expect(pose(container)).toBe('work')
  })

  it('turns to you for a new your-move row, then back to the tone', async () => {
    const { container, rerender } = render(events())
    await act(async () => rerender(events({ extra: <i data-ask="#1" /> })))
    expect(pose(container)).toBe('you')
    tick(1600)
    expect(pose(container)).toBe('work')
  })

  it('plays nothing for what returns on unfold', async () => {
    const page = (folded: boolean) => (
      <LayoutContext.Provider value={{ kind: 'bridge' }}>
        <HeroBand.Provider value={{ slot: () => {}, report: () => {}, folded }}>
          {events({ extra: <i data-ask="#1" /> })}
        </HeroBand.Provider>
      </LayoutContext.Provider>
    )
    const { container, rerender } = render(page(false))
    for (const folded of [true, false]) {
      await act(async () => rerender(page(folded)))
      expect(pose(container)).toBe('work')
      expect(container.querySelectorAll('[data-testid="signals"] > *')).toHaveLength(0)
    }
  })

  it('shows the end state only under reduced motion or still', async () => {
    motion.calm = true
    const beats = [{ key: 1, run: true, kind: 'fail' as const }]
    const a = render(events({ beats }))
    await act(async () => a.rerender(events({ beats, extra: <i data-ask="#1" /> })))
    tick(800)
    expect(pose(a.container)).toBe('work')
    expect(a.container.querySelector('[data-testid="signals"]')).toBeNull()
    cleanup()
    motion.calm = false
    const b = render(events({ beats, still: true }))
    await act(async () => b.rerender(events({ beats, still: true, extra: <i data-ask="#1" /> })))
    tick(800)
    expect(pose(b.container)).toBe('work')
  })
})

describe('the Mac spot', () => {
  const { innerWidth } = globalThis
  beforeEach(() => stubLayout())
  afterEach(() => Reflect.set(globalThis, 'innerWidth', innerWidth))

  const HELD: MacView = { holders: [{ process: 'cmux', cause: 'cmux' }] }
  const LOW: MacView = { battery: { percent: 18, left: 25 } }
  const LINE = 'cmux button holds it'
  const SAY: Say = { text: 'All clear', tone: 'idle' }

  const work = (key: string, weight = 1, size: [number, number] = [2, 2]): GridSpot => ({
    key,
    fit: { min: size, max: size, weight },
    icon: Hammer,
    label: key,
    node: (
      <Spot key={key} icon={Hammer} label={key}>
        <span />
      </Spot>
    ),
    rank: weight,
    chip: { text: key },
  })
  const four = ['a', 'b', 'c', 'd'].map((key, i) => work(key, i + 1))
  const grid = (spots: GridSpot[]) => ({
    kind: 'node' as const,
    id: 'stage',
    node: <GridSpots spots={spots} say={SAY} />,
  })
  const cells = (keys: string[]) => ({
    kind: 'node' as const,
    id: 'stage',
    node: <Spots spots={keys.map(key => work(key).node)} say={SAY} />,
  })
  const page = (mac: MacView | undefined, over: Partial<ComponentProps<typeof Hero>>, folded?: boolean) => {
    const el = <BoardFixture.Provider value={testBoard({ mac })}>{heroEl(over)}</BoardFixture.Provider>
    if (folded === undefined) return el
    return (
      <LayoutContext.Provider value={{ kind: 'bridge' }}>
        <HeroBand.Provider value={{ slot: () => {}, report: () => {}, folded }}>{el}</HeroBand.Provider>
      </LayoutContext.Provider>
    )
  }
  const onGrid = () => screen.queryAllByTestId('spot').map(s => s.textContent)
  const strip = () => screen.queryAllByTestId('mini-chip').map(c => c.getAttribute('aria-label'))
  const row = () => screen.queryAllByTestId('row-chip').map(c => c.getAttribute('aria-label'))

  it.each([
    ['a grid', { act: grid([]) }, 'All clear'],
    ['a scene of cells', { act: cells([]) }, 'All clear'],
    ['an away scene', { away: true }, 'Gone for coffee'],
  ])('stands under the say of %s with no work', (_, over, say) => {
    for (const folded of [undefined, false]) {
      render(page(HELD, over, folded))
      expect(screen.getByText(say)).toBeTruthy()
      expect(onGrid()).toEqual([LINE])
      cleanup()
    }
  })

  it('takes the arrows to its link in Bridge', () => {
    render(page(HELD, { act: grid([]) }, false))
    const stop = screen.getByRole('group', { name: 'Mac' })
    expect(stop.hasAttribute('data-hero-stop')).toBe(true)
    expect(stop.querySelector('a')?.getAttribute('href')).toBe('#/patrol/feature/os#os-mac')
  })

  it.each([
    ['a grid', { act: grid([]) }],
    ['a scene of cells', { act: cells([]) }],
    ['another scene', {}],
    ['an away agent', { away: true }],
  ])('is a chip of the folded row over %s', (_, over) => {
    render(page(HELD, over, true))
    expect(row()).toEqual(['Mac · cmux'])
  })

  it('is absent from a hero that is off and from one with nothing to say', () => {
    for (const folded of [undefined, false, true]) {
      render(page(HELD, { off: 'not-live' }, folded))
      expect([...onGrid(), ...row()]).toEqual([])
      cleanup()
      render(page(undefined, { act: grid([]) }, folded))
      expect([...onGrid(), ...row()]).toEqual([])
      cleanup()
    }
  })

  it('takes only the cells work leaves free and gives them up to new work', async () => {
    const { rerender } = render(page(HELD, { act: grid(four.slice(0, 2)) }))
    expect(onGrid()).toEqual(['b', 'a', LINE])
    rerender(page(HELD, { act: grid(four) }))
    await waitFor(() => expect(onGrid().sort()).toEqual(['a', 'b', 'c', 'd']))
    expect(strip()).toEqual(['Mac'])
    rerender(page(HELD, { act: grid(four.slice(0, 3)) }))
    await waitFor(() => expect(onGrid()).toContain(LINE))
    expect(strip()).toEqual([])
    rerender(page(HELD, { act: grid([]) }))
    expect(await screen.findByText('All clear')).toBeTruthy()
    expect(onGrid()).toEqual([LINE])
  })

  it.each<[string, [number, number], string, string[]]>([
    ['goes to the strip', [4, 2], '3 / span 2', ['Mac']],
    ['keeps its cells', [4, 1], '4 / span 1', []],
  ])('leaves new work its full size and %s', async (_, max, rows, chips) => {
    const wide = work('wide', 3)
    wide.fit = { ...wide.fit, min: [2, 1], max }
    const { rerender } = render(page(HELD, { act: grid(four.slice(0, 2)) }))
    rerender(page(HELD, { act: grid([...four.slice(0, 2), wide]) }))
    const cell = await waitFor(() => {
      const el = screen.getByText('wide').closest<HTMLElement>('[style*="grid-row"]')
      expect(el?.style.gridRow).toBe(rows)
      return el
    })
    expect(cell?.style.gridColumn).toBe('1 / span 4')
    expect(strip()).toEqual(chips)
    await waitFor(() => expect(onGrid().includes(LINE)).toBe(!chips.length))
  })

  it('gets in with a low battery, new on the scene or not, and sends the lightest work to the strip', async () => {
    const eight = [...'abcdefgh'].map((key, i) => work(key, i + 1))
    const shown = ['Battery 18% · 25m left', ...'bcdefgh'].sort()
    for (const before of [LOW, HELD]) {
      const { rerender } = render(page(before, { act: grid(eight) }, false))
      rerender(page(LOW, { act: grid(eight) }, false))
      await waitFor(() => expect(onGrid().sort()).toEqual(shown))
      await waitFor(() => expect(strip()).toEqual(['a']))
      cleanup()
    }
  })

  // The four work spots of a narrow stage, their least above one row but for the heaviest.
  const wide: [number, number] = [4, 2]
  const tall = [
    work('a', 1),
    { ...work('b'), fit: { min: [2, 2], max: wide, weight: 2 } },
    { ...work('c'), fit: { min: wide, max: wide, weight: 3 } },
    { ...work('d'), fit: { min: [2, 1], max: [2, 2], weight: 4 } },
  ] satisfies GridSpot[]
  const ALL: MacView = { ...LOW, low_power: true, ...HELD }
  const rowsOf = (key: string) =>
    Number(
      screen.getByText(key).closest<HTMLElement>('[style*="grid-row"]')?.style.gridRow.split(' / span ')[1] ??
        Number.NaN,
    )

  it.each<[string, MacView | undefined, GridSpot[]]>([
    ['drawn with it', ALL, tall],
    ['a full scene without a Mac spot', undefined, tall],
    ['a full scene with a light one', HELD, tall],
    ['a full scene with a one-line battery', LOW, tall],
    ['a lighter spot that comes later', ALL, tall.slice(1)],
  ])('keeps work at one row under every line of a low battery on a narrow stage: %s', async (_, before, spots) => {
    Reflect.set(globalThis, 'innerWidth', 390)
    const { rerender } = render(page(before, { act: grid(spots) }))
    rerender(page(ALL, { act: grid(tall) }))
    await waitFor(() => expect(onGrid()).toHaveLength(5))
    await waitFor(() => expect(strip()).toEqual([]))
    expect(tall.map(s => rowsOf(s.key))).toEqual([1, 1, 1, 1])
    expect(rowsOf('Battery 18% · 25m left')).toBe(2)
  })

  it.each<[string, MacView | undefined]>([
    ['a light Mac spot', HELD],
    ['no Mac spot', undefined],
  ])('gives work its least back once the battery line is gone, with %s left', async (_, after) => {
    Reflect.set(globalThis, 'innerWidth', 390)
    const { rerender } = render(page(ALL, { act: grid(tall) }))
    expect(rowsOf('b')).toBe(1)
    rerender(page(after, { act: grid(tall) }))
    await waitFor(() => expect([rowsOf('b'), rowsOf('c')]).toContain(2))
    rerender(page(after, { act: grid(tall.slice(0, 2)) }))
    await waitFor(() => expect([rowsOf('a'), rowsOf('b')]).toEqual([2, 2]))
  })

  it('says every line with a low battery, work shrinking for it but staying on the grid', async () => {
    const all: MacView = { ...LOW, low_power: true, ...HELD }
    const min: [number, number] = [2, 1]
    const soft = four.map(s => ({ ...s, fit: { ...s.fit, min } }))
    const shown = ['Battery 18% · 25m leftLow Power: slower' + LINE, 'a', 'b', 'c', 'd'].sort()
    for (const before of [undefined, HELD, LOW])
      for (const folded of [undefined, false]) {
        const { rerender } = render(page(before ?? all, { act: grid(soft) }, folded))
        rerender(page(all, { act: grid(soft) }, folded))
        await waitFor(() => expect(onGrid().sort()).toEqual(shown))
        expect(strip()).toEqual([])
        cleanup()
      }
  })

  it('leads the folded row with a low battery, and stands last without', () => {
    Reflect.set(globalThis, 'innerWidth', 1488)
    render(page(LOW, { act: grid(four.slice(0, 2)) }, true))
    expect(row()).toEqual(['Mac · 18% 25m', 'a · a', 'b · b'])
    cleanup()
    render(page(HELD, { act: grid(four.slice(0, 2)) }, true))
    expect(row()).toEqual(['a · a', 'b · b', 'Mac · cmux'])
  })

  it('takes a place left over among the cells, the last one with a low battery', () => {
    const shown = (mac: MacView, keys: string[]) => {
      const { unmount } = render(page(mac, { act: cells(keys) }))
      const out = onGrid()
      unmount()
      return out
    }
    expect(shown(HELD, ['a', 'b', 'c'])).toEqual(['a', 'b', 'c', LINE])
    expect(shown(HELD, ['a', 'b', 'c', 'd'])).toEqual(['a', 'b', 'c', 'd'])
    expect(shown(LOW, ['a', 'b', 'c', 'd'])).toEqual(['a', 'b', 'c', 'Battery 18% · 25m left'])
  })
})

describe('spots of a folded hero', () => {
  const { innerWidth } = globalThis
  beforeEach(() => stubLayout())
  afterEach(() => Reflect.set(globalThis, 'innerWidth', innerWidth))

  const FIT: GridSpot['fit'] = { min: [2, 1], max: [2, 2], weight: 1 }
  // A spot of place `rank`; one named `bad…` has failed.
  const spot = (key: string, rank: number): GridSpot => ({
    key,
    fit: { ...FIT, weight: rank },
    icon: Hammer,
    label: key,
    node: <span>{key}</span>,
    rank,
    chip: { text: String(rank), tone: key.startsWith('bad') ? 'fail' : undefined },
  })
  const some = (n: number) => Array.from({ length: n }, (_, i) => spot('s' + i, i))
  const page = (all: GridSpot[], deputy?: ComponentProps<typeof Hero>['deputy']) => (
    <LayoutContext.Provider value={{ kind: 'bridge' }}>
      <HeroBand.Provider value={{ slot: () => {}, report: () => {}, folded: true }}>
        {heroEl({ act: { kind: 'node', id: 'stage', node: <GridSpots spots={all} /> }, deputy })}
      </HeroBand.Provider>
    </LayoutContext.Provider>
  )
  const draw = (width: number, all: GridSpot[]) => {
    Reflect.set(globalThis, 'innerWidth', width)
    const { rerender } = render(page(all))
    return (next: GridSpot[]) => rerender(page(next))
  }
  const chips = () => screen.queryAllByTestId('row-chip').map(c => c.getAttribute('aria-label')?.split(' ')[0])
  // The slots from the left, an empty one as undefined.
  const slots = () =>
    [...screen.getByTestId('spot-row').children]
      .filter(c => !c.matches('button'))
      .map(c => c.querySelector('[data-testid="row-chip"]')?.getAttribute('aria-label')?.split(' ')[0])
  const more = () => screen.queryByTestId('spots-more')
  const failing = () => !!more()?.className.includes('text-fail')

  it.each([
    [1280, 2],
    [1488, 4],
    [1728, 6],
  ])('stand first by kind at %i px, the rest in +N', (width, n) => {
    const redraw = draw(width, some(9).reverse())
    expect(chips()).toEqual(some(n).map(s => s.key))
    expect(more()?.textContent).toBe('+' + (9 - n))
    redraw([])
    expect(chips()).toEqual([])
    expect(more()).toBeNull()
  })

  it('give up a chip for the deputy, which comes later and is drawn whole', () => {
    const room = vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(240)
    const own = vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockReturnValue(90)
    Reflect.set(globalThis, 'innerWidth', 1280)
    const { rerender } = render(page(some(3)))
    expect(chips()).toEqual(['s0', 's1'])
    rerender(page(some(3), <i data-testid="deputy" />))
    expect(chips()).toEqual(['s0'])
    expect(screen.getByTestId('deputy')).toBeTruthy()
    room.mockRestore()
    own.mockRestore()
  })

  it('leave a noChip spot out', () => {
    draw(1280, [...some(1), { ...spot('home', -1), noChip: true }])
    expect(chips()).toEqual(['s0'])
  })

  it('turn +N red for a hidden failure only and name the group where no chip fits', () => {
    const redraw = draw(1280, [...some(3), spot('bad', 7)])
    expect(failing()).toBe(true)
    expect(more()?.querySelector('svg')).toBeNull()
    redraw([spot('bad', -1), ...some(3)])
    expect(failing()).toBe(false)
    cleanup()
    const width = vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(60)
    draw(1280, some(3))
    expect(chips()).toEqual([])
    expect(more()?.textContent).toBe('+3')
    expect(more()?.querySelector('svg')).toBeTruthy()
    width.mockRestore()
  })

  it('keep their place while drawn', () => {
    const [a, b, c, d] = ['a', 'b', 'c', 'd'].map((key, i) => spot(key, i + 1))
    const redraw = draw(1280, [b, c, d])
    expect(slots()).toEqual(['b', 'c'])
    redraw([a, b, c, d])
    expect(slots()).toEqual(['b', 'a'])
    redraw([a, c, d])
    expect(slots()).toEqual(['c', 'a'])
    redraw([a])
    expect(slots()).toEqual([undefined, 'a'])
  })

  it('open in full over the desk from +N and hand the focus back', () => {
    draw(1280, some(5))
    const button = more()
    for (const key of ['z', 'Escape']) {
      button?.focus()
      if (button) fireEvent.click(button)
      const panel = screen.getByRole('dialog')
      expect(
        within(panel)
          .getAllByTestId('spot-card')
          .map(s => s.textContent),
      ).toEqual(some(5).map(s => s.key))
      expect(document.activeElement?.getAttribute('aria-label')).toBe('s0')
      fireEvent.keyDown(document.activeElement ?? panel, { key: 'ArrowDown', code: 'ArrowDown' })
      expect(document.activeElement?.getAttribute('aria-label')).toBe('s1')
      fireEvent.keyDown(document.activeElement ?? panel, { key, code: key === 'z' ? 'KeyZ' : key })
      expect(screen.queryByRole('dialog')).toBeNull()
      expect(document.activeElement).toBe(button)
    }
  })

  it('pass the focus of a gone one to its neighbour in the panel, which closes with the last', async () => {
    const [a, b, c] = some(3)
    const redraw = draw(1280, [a, b, c])
    const button = more()
    if (button) fireEvent.click(button)
    const on = () => document.activeElement?.getAttribute('aria-label')
    expect(on()).toBe('s0')
    await act(async () => redraw([b, c]))
    expect(on()).toBe('s1')
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'ArrowDown', code: 'ArrowDown' })
    expect(on()).toBe('s2')
    await act(async () => redraw([b]))
    expect(on()).toBe('s1')
    await act(async () => redraw([]))
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(document.activeElement?.hasAttribute('data-hero')).toBe(true)
  })
})

describe('scene measures in the update trail', () => {
  afterEach(() => vi.unstubAllGlobals())

  const noted = (name: string) => Number(updateTrail().split(`${name}×`)[1]?.split(',')[0] ?? 0)

  // Stubs ResizeObserver; the result runs every observer made.
  const firingResize = () => {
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
    return () => runs.forEach(run => run())
  }

  it('notes each Query measure', () => {
    freezeTrailClock()
    const before = noted('Query')
    render(<Query jobs={[]} />)
    expect(noted('Query')).toBeGreaterThan(before)
  })

  it('notes a useBox width change only', () => {
    freezeTrailClock()
    const fire = firingResize()
    const width = vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(0)
    render(<Scene home={null} act={{ kind: 'design' }} />)
    const before = noted('useBox')
    act(fire)
    expect(noted('useBox')).toBe(before)
    width.mockReturnValue(300)
    act(fire)
    expect(noted('useBox')).toBeGreaterThan(before)
    width.mockRestore()
  })
})
