import type { ReactNode } from 'react'

import clsx from 'clsx'
import {
  createContext,
  createElement,
  useContext,
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useRef,
  useState,
} from 'react'

import { overlayOpen, TOGGLE, typingIn, visible } from '../app/hooks'
import { noAction } from '../app/key-echo'

import type { MenuItem } from './menu'

// A desk key by its physical `code`, so every keyboard layout presses the same one; `run` returns false to pass it on.
// A held `once` key runs once, so it never confirms what its first press armed; an `away` key leaves the page's scroll.
export type DeskKey = { code: string; shift?: boolean; once?: boolean; away?: boolean; run: () => boolean | void }

const ENTERS = new Set(['Enter', 'NumpadEnter'])
const PRESSES = new Set(['Enter', 'Space'])

// The button of a record's main action while the desk picked it: Enter on it is the desk's.
export const DESK_MAIN = '[data-desk-main]'

// A desk row only picks itself on a press, so Enter and Space over it stay the desk's.
const ownPress = (el: Element | null) =>
  !!el?.closest('button, a[href], summary, [role="button"], [role="link"]') &&
  !el.closest(`[data-desk-row], ${DESK_MAIN}`)

// A plain item of `Menu` has no role, only the mark of Radix.
const TAKEN = `button, a[href], summary, ${TOGGLE}, [role="button"], [role="link"], [role="switch"], [role="tab"], [role="option"], [role^="menuitem"], [data-radix-collection-item]`

// A control Space never presses in Bridge; a crew agent's own Space opens the agent, its `+N`'s the crew's panel.
export const spaceTakes = (el: Element | null) =>
  !!el?.closest(TAKEN) && !el.closest('[data-crew-agent], [data-crew-more]')

// Enter on a focused checkbox or radio presses it in Bridge, where Space does not. False on any other key or element.
export function pressToggle(e: KeyboardEvent): boolean {
  if (!ENTERS.has(e.code) || e.metaKey || e.ctrlKey || e.altKey) return false
  if (!(e.target instanceof HTMLElement) || !e.target.matches(TOGGLE)) return false
  e.preventDefault()
  if (!e.repeat) e.target.click()
  return true
}

export const STEP: Partial<Record<string, 1 | -1>> = { ArrowUp: -1, ArrowLeft: -1, ArrowDown: 1, ArrowRight: 1 }

type Box = Pick<DOMRect, 'left' | 'right' | 'top' | 'bottom'>
type Measure = { rectOf?: (el: Element) => Box; beside?: boolean; beyond?: boolean }

// The nearest on the screen on the arrow's side: one in line with `from`, else, unless only `beside` counts, one no
// farther aside than ahead. With `beyond` ↑↓ then take one wholly above or below, however far aside.
export function nearest(
  from: Element,
  all: readonly HTMLElement[],
  code: string,
  { rectOf = el => el.getBoundingClientRect(), beside, beyond }: Measure = {},
): HTMLElement | undefined {
  const across = code === 'ArrowLeft' || code === 'ArrowRight'
  const d = STEP[code] ?? 1
  const spans = (el: Element) => {
    const { left, right, top, bottom } = rectOf(el)
    const x = { lo: left, hi: right }
    const y = { lo: top, hi: bottom }
    return across ? { along: x, side: y } : { along: y, side: x }
  }
  type Span = { lo: number; hi: number }
  const gap = (a: Span, b: Span) => Math.max(0, b.lo - a.hi, a.lo - b.hi)
  const apart = (a: Span, b: Span) => (b.lo + b.hi - a.lo - a.hi) / 2
  const at = spans(from)
  const ahead = all.flatMap(el => {
    if (el === from) return []
    const to = spans(el)
    if (apart(at.along, to.along) * d <= 0) return []
    const inLine = to.side.lo < at.side.hi && to.side.hi > at.side.lo
    const along = gap(at.along, to.along)
    const off = Math.abs(apart(at.side, to.side))
    const far = Math.abs(apart(at.along, to.along))
    const past = d > 0 ? to.along.lo >= at.along.hi - 1 : to.along.hi <= at.along.lo + 1
    return [{ el, inLine, along, aside: gap(at.side, to.side), off, far, past }]
  })
  const inLine = ahead.filter(c => c.inLine)
  let pool = inLine.length || beside ? inLine : ahead.filter(c => c.aside <= c.along)
  if (!pool.length && beyond && !across) pool = ahead.filter(c => c.past)
  return pool.sort((a, b) => a.along - b.along || a.off - b.off || a.far - b.far).at(0)?.el
}

const FRAME_KEYS = new Set(['ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight', 'Enter', 'NumpadEnter', 'Escape'])
const ROW_BLOCKS = new Set(['list', 'record'])

// The keys the focus keeps from the desk: those of a framed page block, or the codes its `data-own-keys` box lists.
// Space on a framed list or record stays the row's actions.
function owned(el: Element | null, code: string) {
  if (el instanceof HTMLElement && el === document.activeElement) {
    // A desk's own Esc goes up from a block of its list column, and from the column's frame.
    const column = el.matches('[data-list-block][data-framed]')
    const list = '[data-desk] [data-page-block="list"]:has([data-list-block])'
    if (code === 'Escape' && (column || el.matches(list))) return false
    if (column) return FRAME_KEYS.has(code)
    if (el.dataset.pageBlock) return FRAME_KEYS.has(code) || (code === 'Space' && !ROW_BLOCKS.has(el.dataset.pageBlock))
  }
  return !!el?.closest<HTMLElement>('[data-own-keys]')?.dataset.ownKeys?.split(' ').includes(code)
}

export const FOCUSABLE =
  'a[href], button:not(:disabled), input:not(:disabled), textarea:not(:disabled), select:not(:disabled), summary'

// What a record walks: a track's steps too, spans with no tag of `FOCUSABLE`.
const STOPS = `${FOCUSABLE}, [data-track] [role="button"]`

// What the desk does on a focused record row. `ask`: the question of the record's ask book Enter opens; `acts`: Enter
// runs the desk's main one, Space lists them first; `enter` runs instead of both, `label` names it in the footer,
// `inPlace`: it opens nothing beside, acting where it is or leaving the page.
export type RecordRow = { ask?: string; acts?: MenuItem[]; enter?: () => void; label?: string; inPlace?: boolean }

export type RecordRowsApi = { set: (el: HTMLElement, row: RecordRow) => void; turn: () => void }

// Only a desk's record provides it: anywhere else a row draws no mark and takes no focus.
export const DeskRecordRows = createContext<RecordRowsApi | null>(null)

// An open form or column in a desk's record: `close` is its Close or Cancel, `to` where Esc leads with nothing changed.
// `row`: the record row `x` acts on while the focus is elsewhere in the level.
export type DeskLevel = {
  close: () => void
  changed: boolean
  to: 'row' | 'back' | 'close capture' | 'close record'
  row?: () => HTMLElement | undefined
}

// Sent to a level's focused control on Esc; a list it holds open cancels it and closes.
export const DESK_POPUP = 'desk-popup-close'

const LEVEL = '[data-desk-level]'
const levels = new WeakMap<Element, DeskLevel & { from?: Element }>()

// The props of the element that holds an open form; none outside a desk's record.
export function useDeskLevel(level?: DeskLevel) {
  const rows = useContext(DeskRecordRows)
  const ref = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    const el = ref.current
    if (!el || !level) return
    const was = levels.get(el)
    levels.set(el, { ...level, from: was?.from })
    if (was?.changed !== level.changed) rows?.turn()
  })
  return rows && level ? { ref, 'data-desk-level': '' } : {}
}

// The level holding `el`, with what Esc and ↑ do from it; a changed one closes only from its `data-desk-close`.
export function deskLevelOf(el: Element | null) {
  const box = el?.closest(LEVEL)
  const at = box && levels.get(box)
  if (!box || !at) return
  const button = box.querySelector<HTMLElement>('[data-desk-close]')
  const on = el === button
  const focus = (to?: Element | null) => to instanceof HTMLElement && to.focus({ preventScroll: true })
  const word = on ? 'delete changes' : 'close'
  return {
    row: at.row,
    escape() {
      if (el && !el.dispatchEvent(new CustomEvent(DESK_POPUP, { cancelable: true }))) return
      focus(el)
      if (!at.changed || on || !button) return at.close()
      at.from = el ?? undefined
      focus(button)
    },
    up() {
      if (!on || !at.changed) return false
      focus(at.from && box.contains(at.from) ? at.from : box.querySelector('textarea, input:not([type="checkbox"])'))
      return true
    },
    hint: () => ({
      esc: at.changed ? word : at.to,
      up: at.changed && on,
      field: !!el?.matches('textarea, input:not([type="checkbox"])'),
    }),
  }
}

// Closes the box's levels with nothing changed, the inner first.
export function closeLevels(box: ParentNode) {
  for (const el of [...box.querySelectorAll(LEVEL)].reverse()) {
    const level = levels.get(el)
    if (level && !level.changed) level.close()
  }
}

const NO_ROW: RecordRow = {}

// The props of an element the desk's arrows walk as one row of the record.
export function useRecordRow(row = NO_ROW) {
  const rows = useContext(DeskRecordRows)
  const [el, ref] = useState<HTMLElement | null>(null)
  useLayoutEffect(() => {
    if (el) rows?.set(el, row)
  })
  return rows ? { ref, 'data-record-row': '', tabIndex: -1 } : {}
}

// A record row with room for its bar; a `loose` one has no box outside a desk's record.
export function RecordBox({
  row,
  as = 'div',
  loose,
  className,
  children,
}: {
  row?: RecordRow
  as?: 'div' | 'li'
  loose?: boolean
  className?: string
  children: ReactNode
}) {
  const mark = useRecordRow(row)
  const on = !!useContext(DeskRecordRows)
  const cls = clsx(on ? '-mx-2 rounded-md px-2' : loose && 'contents', className)
  return createElement(as, { ...mark, 'data-ask': row?.ask, className: cls || undefined }, children)
}

const ROW = '[data-record-row]'
const SKIP = '[data-desk-skip]'

// The record row an element is or sits in, the outermost one.
export function recordRowOf(el: Element | null): HTMLElement | undefined {
  let row: HTMLElement | undefined
  for (let up = el?.closest<HTMLElement>(ROW); up; up = up.parentElement?.closest<HTMLElement>(ROW)) row = up
  return row
}

// Below the edge of a clipped `Fold`, where a focus would scroll its box.
const cut = (el: Element) => {
  const box = el.closest('[data-fold="clipped"]')?.getBoundingClientRect()
  return !!box && el.getBoundingClientRect().bottom > box.bottom
}

const controlsOf = (row: HTMLElement) => visible(STOPS, row).filter(el => !el.closest(SKIP) && !cut(el))

// A control in a `data-desk-skip` box of a record's head; never one in a pane's top bar.
const isHead = (el: Element) => !!el.parentElement?.closest(SKIP) && !recordRowOf(el) && !el.closest('[data-desk-tabs]')

// The rows of a record and its controls outside them; of a `data-desk-skip` box only the picked main action, and with
// `heads` every head control not `aria-hidden`.
const stopsOf = (detail: HTMLElement, heads?: boolean) =>
  visible(`${ROW}, ${STOPS}`, detail).filter(el => {
    const head = heads && isHead(el) && !el.matches('[aria-hidden="true"]')
    return (!el.closest(SKIP) || el.matches(DESK_MAIN) || head) && (recordRowOf(el) ?? el) === el && !cut(el)
  })

// Where the focus enters a record; never at `data-desk-aside`, a text field or a control below its body's sight.
export function firstStop(detail: HTMLElement): HTMLElement | undefined {
  const first = stopsOf(detail).find(el => !el.matches('[data-desk-aside]'))
  if (!first || isText(first)) return
  const body = !first.matches(ROW) && first.closest('[data-desk-body]')
  if (body && first.getBoundingClientRect().bottom > body.getBoundingClientRect().bottom) return
  return first
}

const canScroll = (box: Element, d: 1 | -1) =>
  d > 0 ? box.scrollTop + box.clientHeight < box.scrollHeight - 1 : box.scrollTop > 0

// The next stop from `active`; inside a row its controls come first, and the row itself above them.
function nextStop(detail: HTMLElement, active: Element | null, d: 1 | -1): HTMLElement | undefined {
  const stops = stopsOf(detail)
  if (!active || active === detail || !detail.contains(active)) return d > 0 ? stops.at(0) : undefined
  const row = recordRowOf(active)
  if (row && row !== active) {
    const own = controlsOf(row)
    const next = own[own.findIndex(el => el === active) + d]
    if (next || d < 0) return next ?? row
  }
  const from = row ?? active
  const at = stops.findIndex(el => el === from)
  if (at >= 0) return stops[at + d]
  const ahead = (el: HTMLElement) => from.compareDocumentPosition(el)
  return d > 0
    ? stops.find(el => ahead(el) & Node.DOCUMENT_POSITION_FOLLOWING)
    : stops.findLast(el => ahead(el) & Node.DOCUMENT_POSITION_PRECEDING)
}

const BODY = '[data-desk-body]'

// Whether a stop is scrolled out of its body's sight on a side the arrow does not go to.
function scrolledOut(el: HTMLElement, code: string): boolean {
  const view = el.closest(BODY)?.getBoundingClientRect()
  if (!view) return false
  const at = el.getBoundingClientRect()
  return (code !== 'ArrowUp' && at.bottom < view.top) || (code !== 'ArrowDown' && at.top > view.bottom)
}

// The stop on the arrow's side of the focused one. A control tries those of its row first, ← then goes back to the row;
// from a row → reaches its own controls once its scrolling body has no stop beside it. That body's stops come first.
function stopAt(detail: HTMLElement, active: HTMLElement, code: string): HTMLElement | undefined {
  const row = recordRowOf(active)
  if (row && row !== active) {
    const own = nearest(active, controlsOf(row), code)
    if (own || code === 'ArrowLeft') return own ?? row
  }
  const from = row ?? active
  const heads = code === 'ArrowUp' || code === 'ArrowDown' || isHead(active)
  const stops = stopsOf(detail, heads).filter(el => el !== from)
  const body = active.closest(BODY)
  const pools = body
    ? [stops.filter(el => body.contains(el)), stops.filter(el => !body.contains(el) && !scrolledOut(el, code))]
    : [stops.filter(el => !scrolledOut(el, code))]
  const pick = (beside: boolean) => {
    for (const pool of pools) {
      const el = nearest(active, pool, code, { beside })
      if (el) return el
    }
    return undefined
  }
  if (code === 'ArrowUp' || code === 'ArrowDown')
    return pick(false) ?? nearest(active, pools.flat(), code, { beyond: true })
  if (row !== active) return pick(false)
  const bar = (el: Element) => {
    const { left, right, top, bottom } = el.getBoundingClientRect()
    return { left, right: el === row ? left : right, top, bottom }
  }
  const own = code === 'ArrowRight' ? nearest(row, controlsOf(row), code, { rectOf: bar }) : undefined
  return nearest(row, pools[0], code, { beside: true }) ?? own ?? pick(true) ?? pick(false)
}

// Moves the focus to the nearest stop of a record on the arrow's side; a loose focus enters at its first stop with ↓.
// False with nothing that way.
export function pickDesk(detail: HTMLElement, code: string): boolean {
  const active = document.activeElement
  const across = code === 'ArrowLeft' || code === 'ArrowRight'
  const d = STEP[code] ?? 1
  if (!(active instanceof HTMLElement) || active === detail || !detail.contains(active))
    return !across && stepDesk(detail, d)
  const next = stopAt(detail, active, code)
  if (!across) return moveTo(detail, next, d)
  land(next, d)
  return !!next
}

// Moves the focus through a record in its order. False with nothing that way.
export const stepDesk = (detail: HTMLElement, d: 1 | -1): boolean =>
  moveTo(detail, nextStop(detail, document.activeElement, d), d)

// The caret lands on the far edge of a text field, so the same arrow goes on.
export function land(el: HTMLElement | undefined, d: 1 | -1) {
  el?.focus({ preventScroll: true })
  el?.scrollIntoView?.({ block: 'nearest' })
  if (!isText(el)) return
  const at = d > 0 ? el.value.length : 0
  el.setSelectionRange(at, at)
}

// Focuses the next stop above or below; a `data-desk-body` box scrolls first while the stop is out of its sight. One
// taller than the box is in sight with its near edge.
function moveTo(detail: HTMLElement, next: HTMLElement | undefined, d: 1 | -1): boolean {
  const active = document.activeElement
  const ahead = d > 0 ? Node.DOCUMENT_POSITION_FOLLOWING : Node.DOCUMENT_POSITION_PRECEDING
  const loose = !active || active === detail || !detail.contains(active)
  const boxes = [...detail.querySelectorAll('[data-desk-body]')].filter(
    box => canScroll(box, d) && (loose || box.contains(active) || !!(active.compareDocumentPosition(box) & ahead)),
  )
  const box = d > 0 ? boxes.at(0) : boxes.at(-1)
  const unseen = () => {
    if (!box || !next) return true
    if (next.contains(active)) return false
    if (!box.contains(next)) return !!(box.compareDocumentPosition(next) & ahead)
    const [at, view] = [next.getBoundingClientRect(), box.getBoundingClientRect()]
    const tall = at.height > view.height
    return d > 0 ? (tall ? at.top : at.bottom) > view.bottom : (tall ? at.bottom : at.top) < view.top
  }
  if (box && unseen()) {
    box.scrollTop += d * Math.max(40, Math.round(box.clientHeight / 3))
    return true
  }
  land(next, d)
  return !!next
}

// Tops the next or previous file of the record's diff and focuses its head, going from the focused file, else from
// the one at the top edge; a short last file may stay below that edge. False when nothing moved.
export function stepFile(detail: HTMLElement, d: 1 | -1): boolean {
  const files = visible('[data-diff-file]', detail)
  const body = files.at(0)?.closest('[data-desk-body]')
  if (!body) return false
  const [was, scrolled] = [document.activeElement, body.scrollTop]
  const top = body.getBoundingClientRect().top
  let at = files.findIndex(f => f.contains(document.activeElement))
  if (at < 0) at = files.findLastIndex(f => f.getBoundingClientRect().top <= top + 1)
  const to = files[Math.min(files.length - 1, Math.max(0, at + d))]
  body.scrollTop += to.getBoundingClientRect().top - top
  to.querySelector<HTMLElement>('[data-diff-head]')?.focus({ preventScroll: true })
  return document.activeElement !== was || body.scrollTop !== scrolled
}

const isText = (el: unknown): el is HTMLTextAreaElement | HTMLInputElement =>
  el instanceof HTMLTextAreaElement || (el instanceof HTMLInputElement && el.type === 'text')

// A checkbox and a radio have no use for any key, a record's text field none for ↑ and ↓ with the caret on that edge.
function passes(el: Element | null, code: string) {
  if (el?.matches(TOGGLE)) return true
  if (!el?.closest(BODY)) return false
  if ((code !== 'ArrowUp' && code !== 'ArrowDown') || !isText(el)) return false
  const edge = code === 'ArrowDown' ? el.value.length : 0
  return el.selectionStart === edge && el.selectionEnd === edge
}

// A track's step with its card open: Esc there is the card's.
export const onOpenStep = (el: Element | null) => !!el?.closest('[data-track] [aria-describedby]')

// The desk's keys while `on`: caught before the page's own, silent over an open dialog or menu, with ⌘, ⌃ or ⌥ and in a
// field, save the keys a record's field has no use for. `late` keys run after every desk's.
export function useDeskKeys(keys: DeskKey[], on: boolean, late = false) {
  const onKey = useEffectEvent((e: KeyboardEvent) => {
    if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey) return
    const el = e.target instanceof Element ? e.target : null
    if ((typingIn(el) && !passes(el, e.code)) || overlayOpen()) return
    if (owned(el, e.code) || (late && !keys.some(k => k.code === e.code))) return
    if (e.code === 'Escape' && onOpenStep(el)) return
    // A held Enter never confirms what its first press armed, on a focused button too.
    if (e.repeat && ENTERS.has(e.code)) return e.preventDefault()
    if (keys.some(k => k.code === 'Enter') && pressToggle(e)) return
    const taken = e.code === 'Space' && spaceTakes(el)
    if (!taken && PRESSES.has(e.code) && ownPress(el)) return
    // Taken from the browser even with no key to run, else it clicks the control.
    if (taken || (e.repeat && e.code === 'Space')) e.preventDefault()
    if (e.repeat && e.code === 'Space') return
    const key = keys.find(k => k.code === e.code && (taken || !!k.shift === e.shiftKey))
    if (key?.once && e.repeat) return e.preventDefault()
    // Before `run`, which reads where the row is.
    if (key && !key.away) document.querySelector('[data-desk]')?.scrollIntoView?.({ block: 'nearest' })
    if (!key || key.run() === false) return taken ? noAction() : undefined
    e.preventDefault()
  })
  useEffect(() => {
    if (!on) return
    const listen = (e: KeyboardEvent) => onKey(e)
    addEventListener('keydown', listen, !late)
    return () => removeEventListener('keydown', listen, !late)
  }, [on, late])
}
