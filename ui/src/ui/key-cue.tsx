import { useEffect, useRef } from 'react'
import { createPortal } from 'react-dom'

import {
  areaOf,
  barStyle,
  BLOCK,
  box,
  cardOf,
  edgeStyle,
  fly,
  grow,
  kindOf,
  ripple,
  show,
  still,
  widened,
} from './key-cue-draw'

import type { DeskHint } from './desk'

// `enter`: the footer's hint of Enter.
export type KeyCueProps = { enter?: DeskHint; space: boolean; wide?: 'widen' | 'fold back' }

const SPRING = { duration: 280, easing: 'cubic-bezier(0.34, 1.56, 0.64, 1)' }
// How long the signs follow their element after a change, past the page's own slides.
const SETTLE_MS = 400
const EVENTS = ['focusin', 'focusout', 'keydown', 'scroll', 'load', 'transitionend', 'animationend']
const ATTRIBUTES = ['class', 'hidden', 'open', 'aria-expanded', 'data-nudge', 'data-armed', 'data-on', 'data-framed']

type Parts = { edge: HTMLElement | null; bar: HTMLElement | null; grip: HTMLElement | null }

// What one frame leaves for the next.
type Seen = {
  last?: Element
  drawn?: DOMRect // where the bar stood last
  opened?: DOMRect // the open menu's box
  carded?: Element
  spaced: number // when Space was last pressed
  morphs: boolean // the open menu grew from the bar
  trip?: { on: Element; from: DOMRect; at: number } // an Enter on its way to another element
  entered: Element[] // what each Enter went on from
  stood?: { on: Element; rect: DOMRect } // the element of the last frame
}

function followMenu(s: Seen) {
  const menu = document.querySelector<HTMLElement>('[role="menu"]')
  const now = box(menu)
  if (menu && now && !s.opened) {
    s.morphs = performance.now() - s.spaced < 500
    if (s.morphs && s.drawn && !still()) grow(menu, s.drawn, now)
  }
  if (!now && s.opened && s.morphs && s.drawn && !still()) fly(s.opened, s.drawn, true, true)
  s.opened = now
}

function followCard(s: Seen, on: Element | null) {
  const card = on ? cardOf(on) : undefined
  if (card !== s.carded) {
    s.carded?.removeAttribute('data-cued')
    card?.setAttribute('data-cued', '')
    s.carded = card
  }
  return card ?? on
}

// Flies the sign into what Enter opened, and folds it back on the return to what it left, by whatever key.
function followTrip(s: Seen, on: Element, seen: DOMRect, edge: HTMLElement | null) {
  const t = s.trip
  if (t && on !== t.on) {
    s.trip = undefined
    if (performance.now() - t.at < 900) {
      s.entered.push(t.on)
      fly(t.from, seen)
    }
  }
  const was = s.stood
  if (was && was.on !== on) {
    const at = s.entered.lastIndexOf(on)
    if (at >= 0) {
      s.entered.length = at
      fly(was.rect, box(edge) ?? seen, true)
    }
  }
  s.stood = { on, rect: seen }
}

function drawSigns(s: Seen, { edge, bar }: Parts, { enter, space }: KeyCueProps, on: Element | null, floor: number) {
  const target = followCard(s, on)
  const covered = !!document.querySelector('[role="menu"], [role="dialog"]')
  // A refusal draws its own borders: the cue stands aside for it.
  const r = covered || on?.hasAttribute('data-nudge') ? undefined : box(target)
  // A pane stretched to the footer is no selected element.
  const pane = r && r.height > 300 && r.bottom > floor - 12
  if (!on || !target || !r || pane || r.bottom > floor + 1 || r.bottom <= 0) {
    show(edge)
    show(bar)
    return
  }
  const kind = on.matches(BLOCK) ? undefined : kindOf(enter, on)
  show(edge, kind && edgeStyle(r, on, target, kind))
  show(bar, space ? barStyle(r, on, target, kind) : undefined)
  if (space) s.drawn = box(bar) ?? s.drawn
  if (on !== s.last) {
    const moved = !s.last || areaOf(s.last) !== areaOf(on)
    s.last = on
    // Drawn in from right to left where it stands, on coming into a block, not on each step inside it.
    if (moved && !still()) {
      const draw = [{ clipPath: 'inset(0 0 0 100%)' }, { clipPath: 'inset(0 0 0 0)' }]
      for (const el of [bar, edge]) el?.animate?.(draw, { duration: 260, easing: 'ease-out' })
    }
  }
  followTrip(s, on, r, edge)
}

function drawGrip(grip: HTMLElement | null, wide: KeyCueProps['wide'], on: Element | null, floor: number) {
  const covered = !!document.querySelector('[role="menu"], [role="dialog"]')
  // A desk with no room for `o` in the footer offers it in its list's head alone.
  const head = wide ? null : document.querySelector('[data-desk] button[title="widen"]')
  const list = box(head?.closest('section'))
  const moved = wide ? widened(on) : list && { r: list, left: false }
  const w = covered ? undefined : moved
  const top = w ? Math.max(w.r.top, 0) : 0
  const height = w ? Math.min(w.r.bottom, floor) - top : 0
  if (!w || height <= 48) return show(grip)
  show(grip, { left: `${(w.left ? w.r.left : w.r.right) - 6}px`, top: `${top + height / 2 - 24}px` })
  // The arrow points where the edge goes next.
  if (grip) grip.dataset.left = String(w.left === (wide !== 'fold back'))
}

function draw(s: Seen, parts: Parts, props: KeyCueProps) {
  const active = document.activeElement
  const on = active && active !== document.body && !active.matches('input, textarea') ? active : null
  followMenu(s)
  const floor = box(document.querySelector('footer'))?.top ?? window.innerHeight
  drawSigns(s, parts, props, on, floor)
  drawGrip(parts.grip, props.wide, on, floor)
}

// The element gives under Enter and springs back; leading on the sign leaps right, on an act a ring spreads.
function springs(s: Seen, edge: HTMLElement | null, enter: DeskHint | undefined, on: Element) {
  const kind = kindOf(enter, on)
  if (!kind) return
  const from = kind === 'go' ? box(edge) : undefined
  if (from) s.trip = { on, from, at: performance.now() }
  // By a few pixels whatever its size.
  const give = 1 - Math.min(0.04, 6 / Math.max(1, on.getBoundingClientRect().width))
  on.animate?.([{ scale: '1' }, { scale: String(give), offset: 0.35 }, { scale: '1' }], SPRING)
  if (kind === 'act') return ripple(on)
  edge?.animate?.(
    [
      { translate: '0 0', scale: '1 1' },
      { translate: '7px 0', scale: '1 1.6', offset: 0.4 },
      { translate: '0 0', scale: '1 1' },
    ],
    SPRING,
  )
}

// Counted, as the UI kit draws several footers.
function mark(d: 1 | -1) {
  const root = document.documentElement
  const n = Number(root.dataset.keyCue ?? 0) + d
  if (n) root.dataset.keyCue = String(n)
  else delete root.dataset.keyCue
}

// Of the selected element: a right border says Enter opens beside, a whole one that it acts, the bar under it Space;
// the grip on a pane's edge says `o`.
export function KeyCue({ enter, space, wide }: KeyCueProps) {
  const edge = useRef<HTMLDivElement>(null)
  const bar = useRef<HTMLDivElement>(null)
  const grip = useRef<HTMLDivElement>(null)
  const seen = useRef<Seen>({ spaced: -Infinity, morphs: false, entered: [] })
  const props = useRef<KeyCueProps>({ enter, space, wide })
  const redraw = useRef(() => {})

  useEffect(() => {
    props.current = { enter, space, wide }
  })

  // Draws only after a change: no layout is read while the page stands still.
  useEffect(() => {
    const s = seen.current
    const parts = { edge: edge.current, bar: bar.current, grip: grip.current }
    let frame = 0
    let until = 0
    const tick = () => {
      draw(s, parts, props.current)
      frame = performance.now() < until ? requestAnimationFrame(tick) : 0
    }
    const dirty = () => {
      until = performance.now() + SETTLE_MS
      frame ||= requestAnimationFrame(tick)
    }
    redraw.current = dirty
    // Never `style`: the signs' own writes would redraw them without end.
    const changes = new MutationObserver(dirty)
    changes.observe(document.body, {
      childList: true,
      subtree: true,
      characterData: true,
      attributeFilter: ATTRIBUTES,
    })
    const sizes = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(dirty)
    sizes?.observe(document.body)
    for (const type of EVENTS) document.addEventListener(type, dirty, true)
    window.addEventListener('resize', dirty)
    mark(1)
    return () => {
      cancelAnimationFrame(frame)
      changes.disconnect()
      sizes?.disconnect()
      for (const type of EVENTS) document.removeEventListener(type, dirty, true)
      window.removeEventListener('resize', dirty)
      s.carded?.removeAttribute('data-cued')
      s.carded = undefined
      mark(-1)
    }
  }, [])

  const has = !!enter
  const beside = enter?.beside
  useEffect(() => redraw.current(), [has, beside, space, wide])

  // Listens from the mount alone: added again later, it would come after the page's listeners, which stop the key.
  useEffect(() => {
    const press = (e: KeyboardEvent) => {
      if (e.repeat || still()) return
      const { enter, wide } = props.current
      if (e.code === 'Space') seen.current.spaced = performance.now()
      // Not `activeElement`: the page's own listener may have moved the focus already.
      const on = e.target instanceof Element && e.target !== document.body ? e.target : null
      if (e.key === 'Enter' && on) springs(seen.current, edge.current, enter, on)
      if (e.code === 'KeyO' && wide) {
        const to = grip.current?.dataset.left === 'true' ? '-8px' : '8px'
        grip.current?.animate?.([{ translate: '0 0' }, { translate: `${to} 0` }, { translate: '0 0' }], {
          duration: 160,
          easing: 'ease-out',
        })
      }
    }
    window.addEventListener('keydown', press, true)
    return () => window.removeEventListener('keydown', press, true)
  }, [])

  return createPortal(
    <div aria-hidden className="pointer-events-none [&>*]:fixed [&>*]:z-[9]">
      <div ref={edge} data-cue="edge" style={{ display: 'none' }} className="border-solid border-accent" />
      <div ref={bar} data-cue="bar" style={{ display: 'none' }} className="h-[3px] rounded-full bg-accent" />
      <div
        ref={grip}
        data-cue="grip"
        style={{ display: 'none' }}
        className="group flex h-12 w-3 items-center justify-center rounded-full bg-accent text-[var(--on-accent)]"
      >
        <svg viewBox="0 0 8 12" className="h-3 w-2 group-data-[left=false]:rotate-180">
          <path d="M6 1 2 6l4 5" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" />
        </svg>
      </div>
    </div>,
    document.body,
  )
}
