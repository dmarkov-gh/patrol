import { useEffect, useState, useSyncExternalStore } from 'react'
import { flushSync } from 'react-dom'

import { armedToneOf } from '../ui/cmd'
import { firstStop, FOCUSABLE, nearest, pressToggle, spaceTakes, STEP } from '../ui/desk-keys'
import { focusRow } from '../ui/peek'
import {
  blockAroundRow,
  columnBlocks,
  columnKind,
  columnName,
  framedColumnBlock,
  listFramed,
  offColumnRow,
  TABS_BLOCK,
  type ColumnKind,
} from './desk-levels'
import { HOLD_MS, leaveHeld, overlayOpen, TOGGLE, typingIn, USER_MOVES, visible } from './hooks'
import { edge, lit, litWhenDrawn, missed, noAction } from './key-echo'

import type { Tone } from '../lib/types'
import type { DeskHint } from '../ui/desk'

// The parts of a Bridge page the keyboard walks, each the root of its `data-page-block`. A framed block holds the
// focus itself. On a page without a desk a Section, a `data-sub-block` and the page head are blocks too.
export type PageBlock = 'hero' | 'crew' | 'list' | 'record' | 'activity'
// The groups of a folded hero that open in a panel over the desk (`data-hero-panel`).
export type PanelBlock = 'spots' | 'crew'
// `on`: the control inside with the focus that changes the footer; a `field` takes every key but Esc, a `link` is a block
// of a panel that Enter opens, a `button` one whose button Enter presses. `folded`: the crew of a folded hero.
export type At = {
  block: PageBlock | 'section'
  name: string
  framed: boolean
  on?: 'field' | 'check' | 'tab' | 'spot' | 'link' | 'button'
  label?: string
  armed?: Tone
  panel?: PanelBlock
  folded?: boolean
  // A frame Enter goes nowhere from.
  bare?: boolean
  // A block of a desk's list column, framed, or the tabs block with the focus on a tab.
  column?: ColumnKind
}

const BLOCK = '[data-page-block]'
const SUB_BLOCK = `${BLOCK}, [data-block-root], [data-sub-block], [data-page-head]`
const BLOCKS: readonly PageBlock[] = ['hero', 'crew', 'list', 'record', 'activity']
const ENTERS = new Set(['Enter', 'NumpadEnter'])

export const onSub = () => !document.querySelector('[data-desk]')

const nameOf = (el: HTMLElement) => BLOCKS.find(b => b === el.dataset.pageBlock)

// A spot of a Bridge hero, which is no control.
const STOP = '[data-hero-stop]'
const inHero = (name: string | undefined) => name === 'hero'

// `sub` is `onSub()`'s answer: a caller looping over elements asks once, as each ask walks the document.
function rootOf(el: Element | null, sub = onSub()): HTMLElement | null {
  if (!sub) return el?.closest<HTMLElement>(BLOCK) ?? null
  const root = el?.closest<HTMLElement>(SUB_BLOCK) ?? null
  // A head the hero draws is a part of the hero.
  return root?.matches('[data-hero] [data-page-head]') ? rootOf(root.parentElement, sub) : root
}

// The page's header belongs to no block, though the hero holds it.
export const blockOf = (el: Element | null, sub = onSub()) => (el?.closest('[data-page-bar]') ? null : rootOf(el, sub))

const holdsControl = (block: HTMLElement, sub: boolean) =>
  visible(':is(a[href], button, input, textarea, select, summary):not([tabindex="-1"])', block).some(
    c => blockOf(c, sub) === block,
  )

// On a page without a desk a block around others counts only for the controls none of them holds, the one around them
// all last.
function present(): HTMLElement[] {
  const sub = onSub()
  if (!sub) return visible(BLOCK)
  const all = visible(SUB_BLOCK).filter(b => rootOf(b, sub) === b)
  const walked = all.filter(b => !all.some(x => x !== b && b.contains(x)) || holdsControl(b, sub))
  const [first, ...rest] = walked
  return rest.length && rest.every(b => first.contains(b)) ? [...rest, first] : walked
}

const lower = (name: string) => name.replace(/^[A-Z](?![A-Z])/, c => c.toLowerCase())

function titleOf(el: HTMLElement): string {
  const own = el.dataset.pageBlock ?? el.dataset.subBlock
  if (own) return lower(own)
  if (el.hasAttribute('data-page-head')) return 'head'
  const head = el.querySelector(':scope > header')
  const title = head?.querySelector('[data-block-head] > span:not([aria-hidden])') ?? head?.querySelector('h2')
  return lower(title?.textContent.trim() ?? '') || 'block'
}

// The blocks of a page without a desk in walking order; a repeated name gets a number.
export function pageBlocks(): { el: HTMLElement; name: string }[] {
  const seen = new Map<string, number>()
  return present().map(el => {
    const name = titleOf(el)
    const n = (seen.get(name) ?? 0) + 1
    seen.set(name, n)
    return { el, name: n > 1 ? `${name} ${n}` : name }
  })
}

export const OVERLAY = '[role="menu"], [role="dialog"]'
const PANEL = '[data-hero-panel]'
// What Enter on a spot of a panel presses, the first one inside it.
export const PANEL_OPENS = 'a[href], button:not(:disabled)'

// The root takes focus only while framed, so a mouse press never frames it. It stays framed while the window or an
// overlay, which hands the focus back, holds the focus. `still` leaves the page's scroll and does not flash.
export function frame(el: HTMLElement, still = false) {
  // A Health row stop has the focus and no frame yet.
  const held = document.activeElement === el
  if (held && el.hasAttribute('data-framed')) {
    if (!still) noAction()
  } else {
    const fresh = !el.hasAttribute('data-framed')
    // Before the focus, whose readers take the frame by it.
    el.dataset.framed = ''
    if (!held) {
      el.tabIndex = -1
      el.focus({ preventScroll: true })
    }
    if (fresh) {
      if (!still) lit(el)
      const settle = (to: EventTarget | null) => {
        if (document.activeElement === el || (to instanceof Element && to.closest(OVERLAY))) return
        el.removeAttribute('tabindex')
        delete el.dataset.framed
        el.removeEventListener('blur', onBlur)
        document.removeEventListener('focusin', onFocus)
      }
      const onBlur = (e: FocusEvent) => settle(e.relatedTarget)
      const onFocus = (e: FocusEvent) => settle(e.target)
      el.addEventListener('blur', onBlur)
      document.addEventListener('focusin', onFocus)
    }
  }
  if (!still) (el.closest('[data-desk]') ?? el).scrollIntoView?.({ block: 'nearest' })
}

export function frameBlock(name: PageBlock, still = false): boolean {
  const el = present().find(b => nameOf(b) === name)
  if (el) frame(el, still)
  return !!el
}

// A block the hero draws anew loses the focus: its new frame takes it, the hero's when the block is gone.
export function keepFrame(redraw: () => void) {
  const held = focusedBlock()?.block
  flushSync(redraw)
  if (!held || held === 'section' || document.activeElement !== document.body) return
  if (!frameBlock(held, true)) frameBlock('hero', true)
}

function frameColumnBlock(el: HTMLElement) {
  frame(el)
  el.scrollIntoView?.({ block: 'nearest' })
}

function stepColumnBlock(from: HTMLElement, d: 1 | -1) {
  const all = columnBlocks()
  const to = all[all.findIndex(b => b.el === from) + d]
  if (to) frameColumnBlock(to.el)
  else edge(from)
}

const HEALTH_FROM = 'data-health-from'

// What a desk's keys do above the rows of its list column.
export const column = {
  // j, k and their shifts: a column block steps, the column's frame has no row to pick. False from a row down.
  step(d: 1 | -1): boolean {
    const block = framedColumnBlock()
    if (block) stepColumnBlock(block, d)
    else if (listFramed()) noAction()
    else return false
    return true
  },
  // Space has no actions where no row is selected.
  off: offColumnRow,
  // Esc from a column block or from a tab of the tabs block; false elsewhere.
  leave(): boolean {
    const tabs = document.activeElement?.closest<HTMLElement>(TABS_BLOCK)
    if (framedColumnBlock()) frameBlock('list')
    else if (tabs) frameColumnBlock(tabs)
    else return false
    return true
  },
  // Esc from a row, the focused one or `picked`, to its block; only the column's frame runs `onLeave`.
  up(picked: HTMLElement | undefined, onLeave?: () => void) {
    const at = document.activeElement
    const other = at?.closest('[data-page-block]:not([data-page-block="list"])')
    const row = at instanceof HTMLElement && at.matches('[data-desk-row]') ? at : picked
    const block = !other && !listFramed() && row && blockAroundRow(row)
    if (block) return frameColumnBlock(block)
    if (onLeave && (other || listFramed())) {
      if (!leaveHeld()) onLeave()
    } else frameBlock('list')
  },
  // Keeps the frame Health opens over, for `reframe` to give back.
  mark() {
    for (const el of document.querySelectorAll(`[${HEALTH_FROM}]`)) el.removeAttribute(HEALTH_FROM)
    framedColumnBlock()?.setAttribute(HEALTH_FROM, '')
  },
  reframe(): boolean {
    const el = document.querySelector<HTMLElement>(`[${HEALTH_FROM}]`)
    el?.removeAttribute(HEALTH_FROM)
    if (el) frameColumnBlock(el)
    return !!el
  },
}

// From inside a block to its frame, which is the top of a page with a desk; from anywhere else there, a framed block
// included, to the list. False when a page without a desk has nothing above.
export function upLevel(): boolean {
  const at = document.activeElement
  const el = blockOf(at)
  if (onSub() && (!el || el === at)) return false
  if (el && el !== at) frame(el)
  else if (!frameBlock('list')) frameBlock('record')
  return true
}

// From a text field to the frame of its block; a field its own Escape removed is left alone.
export function leaveField(el: HTMLElement) {
  if (!el.isConnected) return
  const block = blockOf(el)
  if (block) frame(block)
  else el.blur()
}

// The widgets of a pins editor are options.
const controls = (block: HTMLElement) => {
  const sub = onSub()
  return visible(`${FOCUSABLE}, ${sub ? '[role="option"][tabindex="0"]' : STOP}`, block).filter(
    c => blockOf(c, sub) === block && !(sub && c.tabIndex < 0),
  )
}

// The open row, the first row, else the first control that is no text field.
function firstInside(block: HTMLElement): HTMLElement | undefined {
  const sub = onSub()
  const own = (sel: string) => visible(sel, block).filter(c => blockOf(c, sub) === block)
  const all = controls(block)
  return (
    own('[data-list-row][aria-current]').at(0) ??
    own('[data-list-row]').at(0) ??
    all.find(c => c.matches(TOGGLE) || !typingIn(c)) ??
    all.at(0)
  )
}

// What Enter on the frame focuses.
function firstOf(name: PageBlock | undefined, block: HTMLElement): HTMLElement | null | undefined {
  if (onSub() && name !== 'hero' && name !== 'crew' && name !== 'record') return firstInside(block)
  switch (name) {
    case 'hero':
      return visible(`[data-key-acts] :is(${FOCUSABLE})`, block).at(0) ?? controls(block).at(0)
    case 'crew':
      return visible('[data-crew-agent], [data-crew-more]', block).at(0)
    case 'list':
      return (
        visible('[data-list-row][aria-current]', block).at(0) ??
        visible('[data-list-row], [data-block-head]', block).at(0) ??
        controls(block).at(0)
      )
    case 'record': {
      const detail = block.closest<HTMLElement>('[data-desk-detail]')
      return detail && (firstStop(detail) ?? detail)
    }
    default:
      return controls(block).at(0)
  }
}

export function focusOn(el: HTMLElement | null | undefined): boolean {
  if (!el) return false
  // A spot's card opens on its focus and closes on a scroll, so the scroll goes first.
  if (el.matches(STOP)) {
    el.scrollIntoView?.({ block: 'nearest' })
    el.focus({ preventScroll: true })
    return true
  }
  focusRow(el, { preventScroll: true })
  el.scrollIntoView?.({ block: 'nearest' })
  return true
}

const TAB_ARROWS = 'ArrowUp ArrowDown ArrowLeft ArrowRight'

// Only this entry keeps the arrows in the tabs block: a tab a press focused leaves them to the rows.
function enterTabs(box: HTMLElement) {
  box.dataset.ownKeys = TAB_ARROWS
  if (!focusOn(box.querySelector<HTMLElement>('[data-tab][aria-pressed="true"]'))) return noAction()
  const left = (e: FocusEvent) => {
    if (!(e.target instanceof Element) || box.contains(e.target) || e.target.closest(OVERLAY)) return
    delete box.dataset.ownKeys
    document.removeEventListener('focusin', left)
  }
  document.addEventListener('focusin', left)
}

function enterColumnBlock(el: HTMLElement) {
  const kind = columnKind(el)
  if (kind === 'health') return el.click()
  if (kind === 'tabs') return enterTabs(el)
  const row =
    el.querySelector<HTMLElement>('[data-desk-row][aria-current]') ?? el.querySelector<HTMLElement>('[data-desk-row]')
  // A press picks the row; one that is a link would leave the page.
  if (row && !row.matches('[aria-current], a[href]')) row.click()
  if (!focusOn(row)) noAction()
}

// The keys of a framed block of a desk's list column.
function columnKey(code: string, el: HTMLElement): boolean {
  if (code === 'ArrowUp' || code === 'ArrowDown') stepColumnBlock(el, code === 'ArrowUp' ? -1 : 1)
  else if (STEP[code]) edge(el)
  else if (ENTERS.has(code)) enterColumnBlock(el)
  else return false
  return true
}

// A block around others stands where the controls none of them holds do.
function stepFrame(from: HTMLElement, code: string) {
  const all = present()
  const rectOf = (el: Element) => {
    const own = el instanceof HTMLElement && all.some(b => b !== el && el.contains(b)) ? controls(el) : []
    const boxes = (own.length ? own : [el]).map(c => c.getBoundingClientRect())
    return {
      left: Math.min(...boxes.map(b => b.left)),
      right: Math.max(...boxes.map(b => b.right)),
      top: Math.min(...boxes.map(b => b.top)),
      bottom: Math.max(...boxes.map(b => b.bottom)),
    }
  }
  const next = nearest(from, all, code, { rectOf })
  if (next) frame(next)
  else edge(from)
}

// False with no control that way, in `within` when the arrows stay there.
function stepControl(block: HTMLElement, code: string, within = block): boolean {
  const at = document.activeElement
  if (!at) return false
  const all = controls(block).filter(c => within.contains(c) && !c.closest('[inert]'))
  // A spot's own links come first: the spot around them is at no distance and would win.
  const spot = at.closest(STOP)
  const own = all.filter(c => c !== spot && spot?.contains(c))
  const rest = all.filter(c => !own.includes(c))
  return focusOn(nearest(at, own, code) ?? nearest(at, rest, code) ?? nearest(at, all, code, { beyond: true }))
}

// Whether a framed block goes on past the page's edge that way.
function runsPast(el: HTMLElement, d: 1 | -1): boolean {
  const view = el.closest('main')?.getBoundingClientRect()
  if (!view) return false
  const box = el.getBoundingClientRect()
  return d > 0 ? box.bottom > view.bottom + 1 : box.top < view.top - 1
}

const foldedHead = (el: HTMLElement) =>
  el.querySelector<HTMLElement>(':scope > header [data-block-head][aria-expanded="false"]')

function enter(el: HTMLElement) {
  const head = foldedHead(el)
  head?.click()
  if (!focusOn(head ?? firstOf(nameOf(el), el))) noAction()
}

const PRESSED = 'button, summary, input, textarea, select, [role="button"], [role="switch"]'

// As blockKey, on a page without a desk, where the page itself has the keys too.
function subKey(e: KeyboardEvent, onActs: (all: boolean) => void): boolean {
  if (e.code === 'Semicolon') {
    if (!e.repeat) onActs(true)
    return true
  }
  if (e.shiftKey) return false
  const at = document.activeElement
  const el = blockOf(at)
  const d = STEP[e.code]
  const across = e.code === 'ArrowLeft' || e.code === 'ArrowRight'
  const framed = !!el && el === at
  const crew = !!el && nameOf(el) === 'crew'
  if (e.code === 'Space') {
    if ((framed && crew) || (!framed && at?.matches(PRESSED))) return false
    if (!e.repeat) onActs(false)
    return true
  }
  if (!el) {
    const first = d && present().at(d > 0 ? 0 : -1)
    if (first) frame(first)
    return !!first
  }
  if (e.repeat && ENTERS.has(e.code)) return true
  if (!framed) {
    if (!d || crew) return false
    if (stepControl(el, e.code)) return true
    // The browser would pick the group's next radio.
    if (!at?.matches('[type="radio"]')) return false
    edge(at)
    return true
  }
  if (ENTERS.has(e.code)) enter(el)
  else if (!d || (!across && runsPast(el, d))) return false
  else stepFrame(el, e.code)
  return true
}

// A key on a framed block or inside one; false leaves it to the page. `onActs` opens the actions, `all` of the page's
// for `:`, which a desk has as its own key.
export function blockKey(e: KeyboardEvent, onActs: (all: boolean) => void): boolean {
  if (onSub()) return subKey(e, onActs)
  const el = blockOf(document.activeElement)
  if (!el) return false
  const name = nameOf(el)
  const inside = document.activeElement !== el
  const hero = inside && inHero(name)
  if (hero && e.code === 'Space') {
    if (!e.repeat) onActs(false)
    return true
  }
  if (e.shiftKey) return false
  // A held Enter or Space never presses what its first press focused.
  if (e.repeat && ENTERS.has(e.code)) return true
  const framedBlock = framedColumnBlock()
  if (framedBlock) return columnKey(e.code, framedBlock)
  const arrow = !!STEP[e.code]
  if (inside) {
    if (!arrow || name === 'crew' || name === 'record') return false
    const tabs = document.activeElement?.closest<HTMLElement>(TABS_BLOCK)
    if (!stepControl(el, e.code, tabs ?? el)) edge(document.activeElement)
    return true
  }
  if (arrow) stepFrame(el, e.code)
  else if (ENTERS.has(e.code)) {
    const first = name === 'list' ? columnBlocks().at(0) : undefined
    if (first) frameColumnBlock(first.el)
    else if (!focusOn(firstOf(name, el))) noAction()
  } else if (e.code === 'Space' && name === 'hero') {
    if (!e.repeat) onActs(false)
  } else return false
  return true
}

// A plain item of `Menu` has no role, only the mark of Radix.
const MENU_ITEM = '[role^="menuitem"], [data-radix-collection-item]'
const HELD = `button, a[href], summary, ${TOGGLE}, [role="button"], [role="switch"], ${MENU_ITEM}`

const heldControl = (to: EventTarget | null) => to instanceof Element && to.matches(HELD)

// A held Enter or Space, or a Space pressed elsewhere, presses no control, and a held Enter sends no one-line field.
// In the capture phase, as some forms stop the event before it reaches the window. Returns the removal.
export function guardHeldKeys(): () => void {
  let spaced: EventTarget | null = null
  const down = (e: KeyboardEvent) => {
    const space = e.code === 'Space'
    if (space && !e.repeat) spaced = e.target
    if (!e.repeat || !(space || ENTERS.has(e.code))) return
    if (heldControl(e.target)) e.preventDefault()
    else if (!space && e.target instanceof HTMLInputElement) {
      e.preventDefault()
      e.stopPropagation()
    }
  }
  const up = (e: KeyboardEvent) => {
    if (e.code !== 'Space') return
    if (e.target !== spaced && heldControl(e.target)) e.preventDefault()
    spaced = null
  }
  addEventListener('keydown', down, true)
  addEventListener('keyup', up, true)
  return () => {
    removeEventListener('keydown', down, true)
    removeEventListener('keyup', up, true)
  }
}

// Space presses no control in Bridge: in a menu or dialog it does nothing, else `onActs` opens the actions, and without
// it the desk's keys do. In the capture phase, before a menu's trigger opens on it. Enter presses a checkbox or a radio
// instead, once nothing else took it; in a menu or dialog at once, as a panel there may stop the key. Returns the removal.
export function guardSpace(onActs?: () => void): () => void {
  const taken = (e: KeyboardEvent) => e.code === 'Space' && e.target instanceof Element && spaceTakes(e.target)
  const down = (e: KeyboardEvent) => {
    if (overlayOpen() && pressToggle(e)) return
    if (!taken(e)) return
    if (overlayOpen()) return e.preventDefault()
    if (!onActs) return
    e.preventDefault()
    e.stopPropagation()
    if (!e.repeat && !e.metaKey && !e.ctrlKey && !e.altKey) onActs()
  }
  // Firefox clicks a button on the release.
  const up = (e: KeyboardEvent) => {
    if (taken(e)) e.preventDefault()
  }
  const enter = (e: KeyboardEvent) => void (e.defaultPrevented || pressToggle(e))
  addEventListener('keydown', down, true)
  addEventListener('keyup', up, true)
  addEventListener('keydown', enter)
  return () => {
    removeEventListener('keydown', down, true)
    removeEventListener('keyup', up, true)
    removeEventListener('keydown', enter)
  }
}

// Radix opens a closed menu on ↓ over its trigger; inside a block ↑↓ step on from it instead, on a desk in the hero
// only. Returns the removal.
export function stepOverMenus(): () => void {
  const down = (e: KeyboardEvent) => {
    if (e.code !== 'ArrowUp' && e.code !== 'ArrowDown') return
    if (e.shiftKey || e.metaKey || e.ctrlKey || e.altKey || !(e.target instanceof Element)) return
    if (!e.target.matches('[aria-haspopup="menu"]:not([aria-expanded="true"])')) return
    const el = blockOf(e.target)
    if (!el || nameOf(el) === 'crew' || (!onSub() && !inHero(nameOf(el)))) return
    e.stopPropagation()
    if (stepControl(el, e.code)) e.preventDefault()
    else missed(e)
  }
  addEventListener('keydown', down, true)
  return () => removeEventListener('keydown', down, true)
}

// A focused `stop` that leaves the page passes the focus to the one now at its place in its root, else the last; with
// none left it is `none`'s. Returns the removal.
export function holdStops(stop: string, rootOf: (el: Element) => Element | null, none: () => void): () => void {
  let held: { el: HTMLElement; root: Element; i: number } | undefined
  const hold = (e: Event) => {
    const el = e.target instanceof Element ? e.target.closest<HTMLElement>(stop) : null
    const root = el && rootOf(el)
    held = root ? { el, root, i: visible(stop, root).indexOf(el) } : undefined
  }
  const drawn = new MutationObserver(() => {
    if (!held) return
    const { el, root, i } = held
    if (el.isConnected) {
      held.i = visible(stop, root).indexOf(el)
      return
    }
    held = undefined
    // A root gone with its stop belongs to the page left behind.
    if (!root.isConnected || document.activeElement !== document.body) return
    const all = visible(stop, root)
    const next = all[Math.min(i, all.length - 1)]
    if (next) focusOn(next)
    else none()
  })
  drawn.observe(document.body, { childList: true, subtree: true })
  document.addEventListener('focusin', hold)
  document.addEventListener('pointerdown', hold, true)
  return () => {
    drawn.disconnect()
    document.removeEventListener('focusin', hold)
    document.removeEventListener('pointerdown', hold, true)
  }
}

// Frames the first block of a page without a desk as it opens and flashes it once drawn, while nothing else has the
// focus and the user has not moved. The block around the whole page waits for one inside it. Returns the removal.
export function frameFirst(): () => void {
  let unflash: (() => void) | undefined
  let late = false
  const look = () => {
    if (document.activeElement !== document.body || !onSub() || overlayOpen()) return
    const first = present().at(0)
    if (!first || (!late && first === document.querySelector('main [data-sub-block]'))) return
    frame(first, true)
    unflash ??= litWhenDrawn(() => document.querySelector('main [data-framed]'))
  }
  const drawn = new MutationObserver(look)
  const stop = () => {
    drawn.disconnect()
    clearTimeout(timer)
    for (const type of USER_MOVES) removeEventListener(type, stop, true)
  }
  const timer = setTimeout(() => {
    late = true
    look()
    stop()
  }, HOLD_MS)
  drawn.observe(document.body, { childList: true, subtree: true })
  for (const type of USER_MOVES) addEventListener(type, stop, true)
  look()
  return () => {
    stop()
    unflash?.()
  }
}

// The spots of the hero, the frame of which takes the focus when none is left.
export const holdHeroStop = () =>
  holdStops(
    STOP,
    el => el.closest('[data-page-block="hero"]'),
    () => void frameBlock('hero', true),
  )

function controlAt(at: Element | null): At['on'] {
  if (at?.matches(TOGGLE)) return 'check'
  if (at?.closest('[role="tablist"]')) return 'tab'
  return typingIn(at) ? 'field' : undefined
}

function buttonLabel(el: HTMLElement): string {
  const seen = document.importNode(el, true)
  for (const hidden of seen.querySelectorAll('.sr-only, svg')) hidden.remove()
  return seen.textContent.trim() || el.getAttribute('aria-label') || el.title
}

// What Enter does on a block of a panel.
function pressAt(at: Element | null): Pick<At, 'on' | 'label' | 'armed'> | undefined {
  if (at?.matches('[data-crew-agent]')) return { on: 'link' }
  const first = at?.matches(STOP) ? at.querySelector<HTMLElement>(PANEL_OPENS) : null
  if (!first || first.matches('[aria-disabled="true"]')) return undefined
  if (first.matches('a[href], [data-face]')) return { on: 'link' }
  return { on: 'button', label: buttonLabel(first), armed: armedToneOf(first) }
}

function panelAt(at: Element | null): At | undefined {
  const el = at?.closest<HTMLElement>(PANEL)
  if (!el) return undefined
  const panel = el.dataset.heroPanel === 'crew' ? 'crew' : 'spots'
  return { block: panel === 'crew' ? 'crew' : 'hero', name: panel, framed: false, panel, ...pressAt(at) }
}

// A framed block of a desk's list column, or a tab of the tabs block entered by key.
function columnAt(at: Element | null): At | undefined {
  const framedBlock = framedColumnBlock()
  const el = framedBlock ?? at?.closest<HTMLElement>(`${TABS_BLOCK}[data-own-keys]`)
  if (!el) return undefined
  const kind = columnKind(el)
  return {
    block: 'list',
    name: columnName(el),
    framed: !!framedBlock,
    column: kind,
    ...(!framedBlock && { on: 'tab' as const }),
    ...(kind === 'group' && !el.querySelector('[data-desk-row]') && { bare: true }),
  }
}

export function focusedBlock(): At | undefined {
  const at = document.activeElement
  const over = panelAt(at)
  if (over) return over
  const el = blockOf(at)
  if (!el) return undefined
  const block = nameOf(el)
  const framed = el === at
  const folded = el.hasAttribute('data-crew-folded') && { folded: true }
  if (!onSub()) {
    const inColumn = columnAt(at)
    if (inColumn) return inColumn
    const on = at?.matches(`${STOP}:not(button, a[href])`) && { on: 'spot' as const }
    return block && { block, name: block, framed, ...on, ...folded }
  }
  const name = pageBlocks().find(b => b.el === el)?.name ?? titleOf(el)
  const bare = framed && block !== 'crew' && !foldedHead(el) && !firstOf(block, el) && { bare: true }
  return { block: block ?? 'section', name, framed, on: framed ? undefined : controlAt(at), ...folded, ...bare }
}

const sameAt = (a?: At, b?: At) =>
  a?.block === b?.block &&
  a?.name === b?.name &&
  a?.framed === b?.framed &&
  a?.on === b?.on &&
  a?.label === b?.label &&
  a?.armed === b?.armed &&
  a?.panel === b?.panel &&
  a?.folded === b?.folded &&
  a?.bare === b?.bare &&
  a?.column === b?.column

// The block that holds the focus; a menu or dialog over the page, save a hero's panel, leaves it as it was.
export function useFocusedBlock(): At | undefined {
  const [at, setAt] = useState(focusedBlock)
  useEffect(() => {
    const read = () => {
      const now = focusedBlock()
      setAt(was => (sameAt(was, now) ? was : now))
    }
    const look = (e: FocusEvent) => {
      if (e.type === 'focusout' && e.relatedTarget) return
      const over = document.activeElement?.closest(OVERLAY)
      if (over && !over.matches(PANEL)) return
      read()
    }
    // A focused element that leaves the page sends no event, nor does a panel's button that arms.
    const drawn = new MutationObserver(() => {
      const on = document.activeElement
      // Content may come into a frame after it took the focus.
      if (on === document.body || on?.hasAttribute('data-framed') || on?.closest(PANEL)) read()
    })
    // `data-framed`: a focused Health row takes its frame with no focus event.
    const attributeFilter = ['data-armed', 'data-framed']
    drawn.observe(document.body, { childList: true, subtree: true, attributeFilter })
    document.addEventListener('focusin', look)
    document.addEventListener('focusout', look)
    read() // the focus may have moved since the first render
    return () => {
      drawn.disconnect()
      document.removeEventListener('focusin', look)
      document.removeEventListener('focusout', look)
    }
  }, [])
  return at
}

// The attribute too: React reuses the div when the crew empties or fills.
function watchCrew(changed: () => void) {
  const observer = new MutationObserver(changed)
  observer.observe(document.body, { childList: true, subtree: true, attributeFilter: ['data-page-block'] })
  return () => observer.disconnect()
}

const crewDrawn = () => !!document.querySelector('[data-page-block="crew"]')

export const useHasCrew = () => useSyncExternalStore(watchCrew, crewDrawn)

const ESC = (label: string): DeskHint => ({ keys: 'esc', label, keep: true })
const AGENTS: DeskHint = { keys: '←↑↓→', label: 'agents', keep: true }
const MOVE: DeskHint = { keys: '←↑↓→', label: 'move', keep: true }
const BLOCKS_HINT: DeskHint = { keys: '←↑↓→', label: 'blocks', keep: true }
const INSIDE: DeskHint = { keys: '⏎', label: 'inside', keep: true, beside: true }
const TABS: DeskHint = { keys: '←→', label: 'tabs', keep: true }
const SEARCH: DeskHint = { keys: '/', label: 'search', keep: true }
const CREW_HINT: DeskHint = { keys: 'c', label: 'crew', onPress: () => void frameBlock('crew') }
const UP_DOWN: DeskHint = { keys: '↑↓', label: 'blocks', keep: true }
const ENTER = (label: string): DeskHint => ({ keys: '⏎', label, keep: true })

function columnKeys({ framed, column: kind, bare }: At, crew: boolean): DeskHint[] {
  if (!framed) return [TABS, ENTER('open'), ESC('blocks')]
  const inside = kind === 'health' ? ENTER('open') : INSIDE
  return [...(bare ? [] : [inside]), UP_DOWN, ...(crew ? [CREW_HINT] : []), ESC('list')]
}

// The footer's keys of a framed block, of what is inside one, and of a hero's panel.
export function blockKeys(at: At, crew: boolean): DeskHint[] {
  const { block, framed, on, label = '', armed, panel, folded } = at
  if (at.column) return columnKeys(at, crew)
  if (panel)
    return [
      MOVE,
      ...(on === 'link' ? [{ keys: '⏎', label: 'open', keep: true }] : []),
      ...(on === 'button' ? [{ keys: '⏎', label, keep: true, tone: armed }] : []),
      ...(on === 'link' && panel === 'crew' ? [{ keys: 'space', label: 'actions', keep: true }] : []),
      { keys: 'z', label: 'fold', keep: true },
      { keys: '?', label: 'keys', keep: true },
      ESC('close'),
    ]
  if (!framed && inHero(block))
    return [
      ...(on === 'spot' ? [] : [{ keys: '⏎', label: 'press', keep: true }]),
      { keys: 'space', label: 'actions', keep: true },
      MOVE,
      ESC(block),
    ]
  if (!framed) {
    const inside: DeskHint[] = block === 'crew' ? [AGENTS, { keys: 'space', label: 'actions', keep: true }] : [MOVE]
    return [...inside, ESC(block)]
  }
  return [
    ...(block === 'hero' || (block === 'crew' && folded) ? [{ keys: 'space', label: 'actions', keep: true }] : []),
    BLOCKS_HINT,
    INSIDE,
    ...(crew && block !== 'crew' ? [CREW_HINT] : []),
  ]
}

export type PageKeyActs = {
  // All actions hold more than the menu does.
  more: boolean
  // Where Esc from the top goes.
  to: string
  // The page has a search for `/`.
  search?: boolean
  onActs: (all: boolean) => void
  onUp: () => void
}

function spaceKey(at: At | undefined, onActs: PageKeyActs['onActs']): DeskHint[] {
  const space = (label: string, onPress?: () => void): DeskHint => ({ keys: 'space', label, keep: true, onPress })
  if (at?.block === 'crew') return at.framed && !at.folded ? [] : [space('actions')]
  return [space('actions', () => onActs(false))]
}

// The footer's keys of a page without a desk.
export function pageKeys(at: At | undefined, { more, to, search, onActs, onUp }: PageKeyActs): DeskHint[] {
  const space = spaceKey(at, onActs)
  const find = search ? [SEARCH] : []
  if (at?.on === 'field') return [{ ...ESC(at.name), onPress: onUp }]
  if (at?.on === 'check') return [...space, MOVE, ENTER('toggle'), ...find, { ...ESC(at.name), onPress: onUp }]
  const inside = at && !at.framed
  const outside: DeskHint[] = [BLOCKS_HINT, ...(at?.bare ? [] : [INSIDE])]
  let within: DeskHint[] = [MOVE]
  if (at?.block === 'crew') within = [AGENTS]
  else if (at?.on === 'tab') within = [TABS, ENTER('open')]
  return [
    ...space,
    ...(inside ? within : outside),
    ...find,
    ...(more ? [{ keys: ':', label: 'command', keep: true, onPress: () => onActs(true) }] : []),
    { ...ESC(inside ? at.name : to), onPress: onUp },
  ]
}
