import type { ReactNode, RefObject } from 'react'

import clsx from 'clsx'
import { ChevronLeft, ChevronRight, CornerDownLeft, Hand } from 'lucide-react'
import { createContext, useCallback, useEffect, useEffectEvent, useLayoutEffect, useRef, useState } from 'react'

import { splitHash } from '../lib/hash'
import { goHash, href } from '../lib/route'
import { disarmDrawn } from '../ui/cmd'
import { onOpenStep, pickDesk } from '../ui/desk-keys'
import { composing, HOLD_MS, leaveHeld, overlayOpen, typingIn, USER_MOVES } from './hooks'
import { edge, unavailable } from './key-echo'

import type { DeskMark } from '../ui/desk'
import type { RecordTab } from './use-desk'
import type { MoveEntry } from './your-move'

// How long after an answer its item may leave Your move and count as answered.
export const ANSWER_MS = 60_000

export type DeskPage = 'tasks' | 'issues' | 'reviews' | 'patrol'

export type DeskPlace = { view: string; mode: string; key?: string; tab: RecordTab; q: string }

// Where a step or the return puts a desk; `auto`: an answer, not a key, opened it.
export type WalkLanding = { seq: number } & (
  { of: string; ask?: string; auto: boolean } | { back: DeskPlace } | { root: true }
)

export type Walk = {
  on: boolean
  n: number // how many items wait
  at?: number // the open one's place, from 1; none once it has left
  bar: boolean // Lookout draws its control
  landing?: WalkLanding
  next: () => void
  prev: () => void
  leave: () => void
  toRoot: () => void // the framed list column of the route's desk, unless unsent text holds the page
  // A drawn desk says where it stands; `cancel` drops a key's waiting second press and says whether there was one,
  // `home` picks the first view's first row.
  seat: (read: () => DeskPlace, cancel: () => boolean, home?: () => void) => () => void
  home?: () => boolean // false when no desk is drawn
  press: () => void // a desk's key ran an action without a click
}

export const WalkContext = createContext<Walk | null>(null)

const keyOf = (e: MoveEntry) => String(e.key)

// Opens Your move on the stop whose key is the detail; without one, closes the menu the walk opened.
export const WALK_MOVE = 'walk-move'

const showMove = (key?: string) => dispatchEvent(new CustomEvent(WALK_MOVE, { detail: key }))

// The stop `d` from `at`, past the ends round to the other one. One that has left counts from its place in `seen`, the
// order it was last in.
function stepFrom(stops: MoveEntry[], seen: string[], at: string | undefined, d: 1 | -1): MoveEntry | undefined {
  const order = stops.some(e => keyOf(e) === at) ? stops.map(keyOf) : seen
  const from = at === undefined ? -1 : order.indexOf(at)
  if (from < 0) return stops.at(d > 0 ? 0 : -1)
  for (let n = 1; n <= order.length; n++) {
    const key = order[(from + d * n + order.length) % order.length]
    const stop = stops.find(e => keyOf(e) === key)
    if (stop) return stop
  }
  return stops.at(d > 0 ? 0 : -1)
}

type Origin = { route: string; top: number; desk?: DeskPage; place?: DeskPlace }

type State = {
  seq: number
  origin?: Origin // set while the walk is on
  key?: string // the last stop opened
  to?: string // the address the walk opened last
  landing?: { page: DeskPage; to: WalkLanding }
  focus?: string // the anchor of a stop without a desk row
  reveal?: boolean // a Lookout stop without an anchor: its question is scrolled into view
  top?: number // the scroll the return restores
}

const PRESSABLE = 'button, [role="menuitem"], [role="button"]'
const INSIDE = 'main, [role="menu"], [role="dialog"]'
const ARROWS: Partial<Record<string, 1 | -1>> = { ArrowDown: 1, ArrowUp: -1 }

// Any menu or dialog but a question's and the walk's own Your move, which the walk steps through.
const foreignOverlay = () =>
  !!document.querySelector('[role="dialog"], [role="menu"]:not([data-ask-menu], [data-walk-menu])')

// As overlayOpen, but the walk's own Your move does not hold the next stop back.
const inTheWay = () => !!document.querySelector('[role="dialog"], [role="menu"]:not([data-walk-menu])')

// Whether the user has unsent words in the focused field.
function writing() {
  const el = document.activeElement
  if (el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement)
    return !el.disabled && !el.readOnly && !!el.value.trim()
  return el instanceof HTMLElement && el.isContentEditable && !!el.textContent.trim()
}

function focusStop(el: HTMLElement) {
  if (el.matches('button, input, textarea, select')) return
  if (!el.hasAttribute('tabindex')) {
    el.tabIndex = -1
    el.addEventListener('blur', () => el.removeAttribute('tabindex'), { once: true })
  }
  el.focus({ preventScroll: true })
  el.scrollIntoView?.({ block: 'nearest' })
}

// The blocks that hold a page's open question; the last one drawn is the lowest.
const CARDS = '#task-move, #part-move, #steward-move, #issue-files, #review-move, #review-findings, #st-area-asks'
const cardOf = (page: HTMLElement) => [...page.querySelectorAll(CARDS)].at(-1)

// The scroll that shows the open question, a tall one from its top; none before it is drawn.
function cardTop(page: HTMLElement): number | undefined {
  const card = cardOf(page)?.getBoundingClientRect()
  if (!card) return undefined
  const view = page.getBoundingClientRect()
  const above = card.top - view.top
  const below = card.bottom - view.bottom
  if (above < 0 || below > 0) return page.scrollTop + (above < 0 ? above : Math.min(above, below))
  return page.scrollTop
}

// Keeps the page at `top` while it is still being drawn, until the user moves it.
function holdScroll(page: HTMLElement, top: () => number | undefined) {
  const until = performance.now() + HOLD_MS
  let frame = 0
  const hold = () => {
    const to = top()
    if (to !== undefined && Math.abs(page.scrollTop - to) > 1) page.scrollTop = to
    frame = performance.now() < until ? requestAnimationFrame(hold) : 0
  }
  const drop = () => {
    cancelAnimationFrame(frame)
    for (const type of USER_MOVES) removeEventListener(type, drop, true)
  }
  for (const type of USER_MOVES) addEventListener(type, drop, true)
  hold()
  return drop
}

// Whether the page `here` is the one `to` opens; a chat replaces itself with the record of a message it no longer lists.
function shows(to: string, here: string, pageOf: (hash: string) => string) {
  if (pageOf(to) === here) return true
  const id = /^said-(\d+)$/.exec(splitHash(to)[1] ?? '')?.[1]
  return !!id && here === pageOf(href('patrol', 'record', 'delivery', id))
}

// The stop whose page `route` shows, first the one with that very address.
function stopAt(stops: MoveEntry[], route: string[], pageOf: (hash: string) => string) {
  const own = splitHash(href(...route))[0]
  const paged = stops.filter(e => !e.stay)
  return paged.find(e => splitHash(e.to)[0] === own) ?? paged.find(e => shows(e.to, pageOf(href(...route)), pageOf))
}

const scrollOf = (page: RefObject<HTMLElement | null>) => page.current?.scrollTop ?? 0

type UseWalkProps = {
  stops: MoveEntry[] // the same array until the board changes
  route: string[]
  panel: boolean
  keys: boolean
  top: boolean // a main page
  desk?: DeskPage // the one drawn
  under: DeskPage // the one the route belongs to
  main: RefObject<HTMLElement | null>
  pageOf: (hash: string) => string
}

// The one walk over what waits for the user, in Your move's order: `y`, Shift+Y and Esc in Bridge, WalkBar in Lookout.
// `toDesk` opens a page's desk where it was left. ⇧Esc in Bridge goes to the top, from a text field too.
export function useWalk({
  stops,
  route,
  panel,
  keys,
  top,
  desk,
  under,
  main,
  pageOf,
}: UseWalkProps): Walk & { toDesk: (page: DeskPage) => void } {
  const [st, setSt] = useState<State>({ seq: 0 })
  const [spot, setSpot] = useState<{ page: string; key?: string }>()
  const seen = useRef<string[]>([])
  const pressed = useRef<number>(undefined)
  const settled = useRef<string>(undefined)
  const taken = useRef('')
  const landed = useRef<HTMLElement>(null)
  const seated = useRef<{ read: () => DeskPlace; cancel: () => boolean; home?: () => void }>(undefined)
  const left = useRef(new Map<string, { place: DeskPlace; top: number }>())

  const here = pageOf(href(...route))
  // A page the user opens himself ends the walk, which keeps its last stop.
  if (st.to !== undefined && !shows(st.to, here, pageOf)) setSt({ seq: st.seq, key: st.key })
  // The item of a Lookout page stays its own after an answer.
  const own = panel && spot?.page === here ? spot.key : undefined
  const found = panel && !top && own === undefined ? stopAt(stops, route, pageOf) : undefined
  if (panel && (spot?.page !== here || found)) setSpot({ page: here, key: found && keyOf(found) })

  const on = !!st.origin
  const cursor = on ? st.key : (own ?? st.key)

  const open = (e: MoveEntry, auto: boolean) => {
    const seq = st.seq + 1
    const row = panel ? undefined : e.desk
    // A stop with no page leaves the one drawn.
    const paged = e.stay ? href(...route) : e.to
    const to = row ? href(row.page) : paged
    const origin = st.origin ?? {
      route: splitHash(location.hash)[0],
      top: scrollOf(main),
      desk,
      place: seated.current?.read(),
    }
    pressed.current = undefined
    landed.current = null
    setSt({
      seq,
      origin,
      key: keyOf(e),
      to,
      landing: row && { page: row.page, to: { seq, of: row.of, ask: row.ask, auto } },
      focus: panel || row ? undefined : splitHash(e.to)[1] || undefined,
      reveal: panel && !e.stay && !splitHash(e.to)[1],
    })
    showMove(e.stay ? keyOf(e) : undefined)
    if (!e.stay && (!row || row.page !== desk)) goHash(to)
  }
  const step = (d: 1 | -1) => {
    const e = stepFrom(stops, seen.current, cursor, d)
    if (e) open(e, false)
  }
  const leave = () => {
    const from = st.origin
    if (!from) return
    const seq = st.seq + 1
    const to = from.route && '#' + from.route
    landed.current = null
    showMove()
    setSt({
      seq,
      to,
      landing: from.desk && from.place && { page: from.desk, to: { seq, back: from.place } },
      top: from.top,
    })
    if (splitHash(location.hash)[0] !== from.route) goHash(to)
  }
  const openRoot = () => {
    disarmDrawn()
    const seq = st.seq + 1
    const to = href(under)
    landed.current = null
    setSt({ seq, key: st.key, to, landing: { page: under, to: { seq, root: true } } })
    if (under !== desk || !top) goHash(to)
  }
  const toRoot = () => {
    if (!leaveHeld()) openRoot()
  }

  // A stop that leaves on the user's answer opens the next one; unsent words or an open menu keep the page for good.
  const settle = useEffectEvent(() => {
    const now = stops.map(keyOf)
    if (cursor === undefined || now.includes(cursor)) {
      seen.current = now
      settled.current = undefined
      return
    }
    if (!on || settled.current === cursor) return
    settled.current = cursor
    const answered = pressed.current !== undefined && performance.now() - pressed.current < ANSWER_MS
    if (!answered || writing() || inTheWay()) return
    const next = stepFrom(stops, seen.current, cursor, 1)
    if (next) open(next, true)
  })
  useLayoutEffect(() => settle(), [stops, cursor])

  const onKey = useEffectEvent((e: KeyboardEvent) => {
    const el = e.target instanceof Element ? e.target : null
    if (e.key === 'Enter' && typingIn(el) && el?.closest(INSIDE)) pressed.current = performance.now()
    if (!keys || e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey) return
    const take = () => {
      taken.current = e.code
      e.preventDefault()
      e.stopImmediatePropagation()
    }
    if (e.code === 'Escape' && e.shiftKey && !composing(e)) {
      if (e.repeat) return take()
      const held = leaveHeld()
      // A menu or a dialog takes it as Esc, unless that would drop unsent text.
      if (!held && document.querySelector('[role="menu"], [role="dialog"]:not([data-hero-panel])')) return
      take()
      if (!held) openRoot()
      return
    }
    if (typingIn(el)) return
    if (!e.repeat) taken.current = ''
    // Held on, a key the walk took never reaches the page it led to.
    else if (taken.current === e.code && !ARROWS[e.code]) return take()
    const d = ARROWS[e.code]
    if (e.code === 'KeyY') {
      if (foreignOverlay()) return
      take()
      if (e.repeat) return
      if (!stops.length) unavailable('Nothing waits for you', 'idle')
      else if (!leaveHeld()) step(e.shiftKey ? -1 : 1)
    } else if (!on || (e.code === 'Escape' ? foreignOverlay() || onOpenStep(el) : overlayOpen())) return
    else if (e.code === 'Escape') {
      take()
      if (e.repeat) return
      const drawn = disarmDrawn()
      if (!seated.current?.cancel() && !drawn && !leaveHeld()) leave()
    } else if (d && !desk && landed.current?.contains(document.activeElement)) {
      take()
      if (!pickDesk(landed.current, e.code)) edge(document.activeElement)
    }
  })
  const onClick = useEffectEvent((e: MouseEvent) => {
    if (e.target instanceof Element && e.target.closest(PRESSABLE)?.closest(INSIDE)) pressed.current = performance.now()
  })
  // A layout effect, so it hears a key before every desk does.
  useLayoutEffect(() => {
    const key = (e: KeyboardEvent) => onKey(e)
    const click = (e: MouseEvent) => onClick(e)
    addEventListener('keydown', key, true)
    addEventListener('click', click, true)
    return () => {
      removeEventListener('keydown', key, true)
      removeEventListener('click', click, true)
    }
  }, [])

  // Focuses the element a stop's anchor names once the page has drawn it, unless a key or a press comes first.
  const { seq, focus, reveal, top: back } = st
  useEffect(() => {
    if (!focus) return
    const look = () => {
      const el = document.getElementById(focus)
      if (!el) return
      stop()
      landed.current = el
      focusStop(el)
    }
    const drawn = new MutationObserver(look)
    const stop = () => {
      drawn.disconnect()
      removeEventListener('keydown', stop, true)
      removeEventListener('pointerdown', stop, true)
    }
    drawn.observe(document.body, { childList: true, subtree: true })
    addEventListener('keydown', stop, true)
    addEventListener('pointerdown', stop, true)
    look()
    return stop
  }, [seq, focus])

  // A passive effect: useScrollTop, called before, puts the new page at its top first.
  useEffect(() => {
    const page = main.current
    if (!page || (back === undefined && !reveal)) return
    return holdScroll(page, () => back ?? cardTop(page))
  }, [seq, back, reveal, main])

  const seat = useCallback(
    (read: () => DeskPlace, cancel: () => boolean, home?: () => void) => {
      const now = { read, cancel, home }
      const at = pageOf(location.hash)
      seated.current = now
      return () => {
        left.current.set(at, { place: read(), top: scrollOf(main) })
        if (seated.current === now) seated.current = undefined
      }
    },
    [main, pageOf],
  )

  const toDesk = (page: DeskPage) => {
    const to = href(page)
    const was = left.current.get(page)
    const seq = st.seq + 1
    if (was) setSt({ seq, key: st.key, to, landing: { page, to: { seq, back: was.place } }, top: was.top })
    goHash(to)
  }

  const press = useCallback(() => {
    pressed.current = performance.now()
  }, [])

  const home = () => {
    const go = seated.current?.home
    go?.()
    return !!go
  }

  const at = on ? stops.findIndex(e => keyOf(e) === cursor) + 1 : 0
  return {
    home,
    on,
    n: stops.length,
    at: at || undefined,
    bar: panel && (on || (own !== undefined && stops.length > 0)),
    landing: st.landing?.page === desk ? st.landing?.to : undefined,
    next: () => step(1),
    prev: () => step(-1),
    leave,
    toRoot,
    toDesk,
    seat,
    press,
  }
}

const placeOf = ({ n, at }: Walk) => (at ? `${at} of ${n}` : String(n))

const NEXT = 'Next item that waits for you'
const PREV = 'Previous item that waits for you'
const START = 'Back to where the walk began'

// The count and the place for a footer.
export const walkHint = (walk: Walk): DeskMark => ({
  label: placeOf(walk),
  title: NEXT,
  onPress: walk.n ? walk.next : undefined,
  before: walk.on && walk.n ? { title: PREV, onPress: walk.prev } : undefined,
})

export const walkEsc = (walk: Walk) => ({ keys: 'esc', label: 'return', keep: true, onPress: walk.leave })

export const topHint = (walk: Walk) => ({ keys: '⇧esc', label: 'top', onPress: walk.toRoot })

function BarButton({ title, onPress, children }: { title: string; onPress: () => void; children: ReactNode }) {
  return (
    <button
      type="button"
      title={title}
      aria-label={title}
      onClick={onPress}
      className="inline-flex h-11 min-w-11 cursor-pointer items-center justify-center gap-1 rounded-lg border border-line bg-raised px-3 text-body hover:bg-hover"
    >
      {children}
    </button>
  )
}

// The walk of Lookout and the phone: a row under the scrolling page, so it keeps one height on every stop.
export function WalkBar({ walk }: { walk: Walk }) {
  return (
    <div data-walk-bar className="flex flex-none items-center gap-2 border-y border-line bg-bg px-3 py-1.5">
      <span
        role="status"
        className={clsx(
          'mr-auto inline-flex items-center gap-1.5 text-body tabular-nums',
          walk.n ? 't-you tone' : 'text-mute',
        )}
      >
        <Hand aria-hidden className="size-4" />
        {walk.at ? placeOf(walk) : `${walk.n} waiting`}
      </span>
      {walk.on && (
        <BarButton title={START} onPress={walk.leave}>
          <CornerDownLeft className="size-4" />
        </BarButton>
      )}
      {walk.on && walk.n > 0 && (
        <BarButton title={PREV} onPress={walk.prev}>
          <ChevronLeft className="size-4" />
        </BarButton>
      )}
      {walk.n > 0 && (
        <BarButton title={NEXT} onPress={walk.next}>
          Next <ChevronRight className="size-4" />
        </BarButton>
      )}
    </div>
  )
}
