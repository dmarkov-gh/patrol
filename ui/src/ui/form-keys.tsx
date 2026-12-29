import type { KeyboardEvent, ReactNode, RefObject } from 'react'

import { useEffect, useEffectEvent, useRef, useState } from 'react'

import { holdStops, OVERLAY } from '../app/blocks'
import { atEdge, composing, TOGGLE, typingIn, visible } from '../app/hooks'
import { whyOff } from '../app/key-echo'
import { usePanel } from '../lib/route'
import { FOCUSABLE, land, pressToggle } from './desk-keys'
import { Kbd } from './marks'

// The controls the arrows walk as one row with ←→ inside: a choice, and a `data-form-row` box.
const CHOICE = '[role="radiogroup"]'
const ROW = '[data-form-row]'
const RADIO = '[role="radio"]'
const OFF = ':disabled, [aria-disabled="true"]'
const CLOSE = '[data-desk-close]'
const HOLDS = `:is(${FOCUSABLE}):not(${CLOSE}, ${RADIO}[aria-checked="false"])`

const groupOf = (el: Element) => el.closest<HTMLElement>(ROW) ?? el.closest<HTMLElement>(CHOICE)

const isField = (el: Element) => typingIn(el) && !el.matches(`${TOGGLE}, select`)

const isPicked = (el: Element) =>
  el instanceof HTMLSelectElement ? el.value !== '' : el.matches('[aria-checked="true"], [data-form-send]')

// One control per row: what is picked in it or its send button, else its first.
function stopsOf(root: HTMLElement): HTMLElement[] {
  const all = visible(FOCUSABLE, root).filter(el => el.tabIndex >= 0 && !el.closest(CLOSE))
  return all.filter(el => {
    const group = groupOf(el)
    if (!group) return true
    const own = all.filter(x => groupOf(x) === group)
    return el === (own.find(isPicked) ?? own[0])
  })
}

const sendOf = (root: HTMLElement) =>
  root.querySelector<HTMLElement>('button[data-form-send], [data-form-send] button') ?? undefined

// Where the focus enters a form: its `data-autofocus`, its text, an enabled send button, else its first row.
export function formStart(root: HTMLElement): HTMLElement | undefined {
  const send = sendOf(root)
  return (
    root.querySelector<HTMLElement>('[data-autofocus]') ??
    root.querySelector<HTMLElement>('textarea') ??
    (send?.matches(OFF) ? undefined : send) ??
    stopsOf(root).at(0)
  )
}

function walk(root: HTMLElement, from: Element, d: 1 | -1, wrap: boolean) {
  const stops = stopsOf(root)
  const group = groupOf(from)
  const at = stops.findIndex(el => el === from || (!!group && groupOf(el) === group))
  const first = d > 0 ? 0 : -1
  const next = at < 0 ? stops.at(first) : (stops[at + d] ?? (wrap ? stops.at(first) : undefined))
  if (!next) return
  if (!wrap) return land(next, d)
  next.focus({ preventScroll: true })
  next.scrollIntoView?.({ block: 'nearest' })
}

// False with no enabled option that way.
function pickOption(el: HTMLSelectElement, d: 1 | -1): boolean {
  const options = [...el.options]
  const next = d > 0 ? options.slice(el.selectedIndex + 1) : options.slice(0, Math.max(0, el.selectedIndex)).reverse()
  const to = next.find(o => !o.disabled)
  if (!to) return false
  el.selectedIndex = to.index
  el.dispatchEvent(new Event('change', { bubbles: true }))
  return true
}

// A select beside radios in one row goes on where they end.
function choose(el: HTMLElement, d: 1 | -1) {
  if (el instanceof HTMLSelectElement && pickOption(el, d)) return
  const group = groupOf(el)
  if (!group) return
  const all = visible(FOCUSABLE, group)
  // With nothing picked the focused radio is the first to pick.
  const none = el.matches(RADIO) && !all.some(isPicked)
  const to = none ? el : all[all.indexOf(el) + d]
  if (!to) return
  if (to instanceof HTMLSelectElement) pickOption(to, d)
  else if (to.matches(RADIO)) to.click()
  land(to, d)
}

function enterWord(el: Element, send: string): string {
  if (el.matches('[type="checkbox"]')) return 'toggle'
  const button = el.closest<HTMLElement>('button, a[href], summary')
  if (!button || button.matches(RADIO) || button.closest('[data-form-send]')) return send
  return button.dataset.formPress ?? 'press'
}

type FormKeysProps = {
  send: string // what the send button does, a word
  esc?: string // what Esc does, a word
  off?: boolean // a form inside has the keys
  onEscape?: () => void // instead of the dialog's own Esc
  opener?: RefObject<HTMLElement | null> // set to what had the focus before a popover's form took it
  children: ReactNode
}

// The keys of a form in Bridge and the line that names them; only a plain box in Lookout. A form marks its send button
// `data-form-send`, controls that make one row `data-form-row`, and where it starts `data-autofocus`.
export function FormKeys({ send, esc = 'close', off, onEscape, opener, children }: FormKeysProps) {
  const root = useRef<HTMLDivElement>(null)
  const on = !usePanel() && !off
  const [enters, setEnters] = useState(send)
  const [said, setSaid] = useState('')

  const enter = useEffectEvent((box: HTMLElement) => {
    const over = box.closest(OVERLAY)
    if (!over) return
    const was = document.activeElement
    if (over.matches('[role="menu"]')) {
      // oxlint-disable-next-line react/immutability -- opener is a ref the popover reads as it closes
      if (opener && was instanceof HTMLElement && was !== document.body && !over.contains(was)) opener.current = was
      // Radix focuses the content after mount.
      const timer = setTimeout(() => formStart(box)?.focus({ preventScroll: true }))
      return () => clearTimeout(timer)
    }
    // A dialog that is only opening notes its opener first and focuses the form itself.
    if (!was || was.contains(box)) formStart(box)?.focus({ preventScroll: true })
    return
  })
  useEffect(() => {
    const box = root.current
    if (!on || !box) return
    const stop = enter(box)
    const inForm = (el: Element) => (box.contains(el) ? box : null)
    // The row's own hold runs first, so a removed one passes the focus to its neighbour.
    const holds = [
      holdStops(
        `${ROW} button`,
        el => inForm(el) && el.closest(ROW),
        () => {},
      ),
      holdStops(HOLDS, inForm, () => {}),
    ]
    return () => {
      stop?.()
      for (const drop of holds) drop()
    }
  }, [on])

  const fire = (box: HTMLElement) => {
    const button = sendOf(box)
    if (button?.matches(OFF)) setSaid(whyOff(button))
    else button?.click()
  }
  const onEnter = (e: KeyboardEvent, box: HTMLElement, el: HTMLElement) => {
    // A click beside the controls leaves the focus on the form itself, which sends as its text does.
    const text = el === box ? box.querySelector('textarea') : el
    if (!e.metaKey) {
      if (e.shiftKey && el instanceof HTMLTextAreaElement) return
      if (e.shiftKey || e.repeat) return e.preventDefault()
      if (pressToggle(e.nativeEvent)) return
      // An off send button swallows its click, so it goes through fire, which says why.
      const sends = isField(el) || el.matches(`${RADIO}, select`) || (el === sendOf(box) && el.matches(OFF))
      if (el !== box && !sends) return
    }
    e.preventDefault()
    if (e.repeat) return
    if (text instanceof HTMLTextAreaElement && !text.value.trim()) setSaid('No text')
    else fire(box)
  }
  const onKeyDown = (e: KeyboardEvent) => {
    const box = root.current
    const el = e.target
    setSaid('')
    if (!box || !(el instanceof HTMLElement) || e.defaultPrevented || e.ctrlKey || e.altKey) return
    if (composing(e.nativeEvent)) return
    if (e.code === 'Enter' || e.code === 'NumpadEnter') return onEnter(e, box, el)
    if (e.metaKey) return
    if (e.code === 'Escape') {
      if (!onEscape) return
      e.preventDefault()
      if (!e.repeat) onEscape()
    } else if (e.code === 'Tab') {
      e.preventDefault()
      walk(box, el, e.shiftKey ? -1 : 1, true)
    } else if (e.shiftKey) return
    else if (e.code === 'ArrowUp' || e.code === 'ArrowDown') {
      if (isField(el) && !atEdge(el, e.code)) return
      e.preventDefault()
      walk(box, el, e.code === 'ArrowUp' ? -1 : 1, false)
    } else if ((e.code === 'ArrowLeft' || e.code === 'ArrowRight') && !isField(el)) {
      e.preventDefault()
      choose(el, e.code === 'ArrowLeft' ? -1 : 1)
    }
  }
  return (
    <div
      ref={root}
      role="presentation"
      tabIndex={on ? -1 : undefined}
      data-form-keys={on ? '' : undefined}
      onKeyDown={on ? onKeyDown : undefined}
      onFocus={on ? e => setEnters(enterWord(e.target, send)) : undefined}
      className="group/form outline-none"
    >
      {children}
      {on && (
        <div className="sticky bottom-0 z-10 flex flex-wrap items-center gap-x-3 gap-y-1 border-t border-line bg-panel px-3 py-1.5 text-12 text-mute">
          <Hint keys="↑↓">row</Hint>
          <span className="hidden group-has-[:is([role=radiogroup],select,[data-form-row])]/form:inline-flex">
            <Hint keys="←→">choose</Hint>
          </span>
          <Hint keys="⏎">{enters}</Hint>
          <span className="hidden group-has-[textarea]/form:inline-flex">
            <Hint keys="⇧⏎">new line</Hint>
          </span>
          <Hint keys="⌘⏎">{send} anywhere</Hint>
          <Hint keys="esc">{esc}</Hint>
          <span role="status" className="text-fg empty:hidden">
            {said}
          </span>
        </div>
      )}
    </div>
  )
}

const Hint = ({ keys, children }: { keys: string; children: ReactNode }) => (
  <span className="inline-flex items-center gap-1.5 whitespace-nowrap">
    <Kbd>{keys}</Kbd>
    <span>{children}</span>
  </span>
)
