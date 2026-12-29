import { useEffect, useSyncExternalStore } from 'react'

import { composing, overlayOpen, TOGGLE, typingIn, USER_MOVES } from './hooks'
import { still } from '../ui/key-cue-draw'

import type { Tone } from '../lib/types'

// What the footer says to a key; without `key` a click asked.
export type KeyAnswer = { id: number; key?: string; text: string; tone: Tone }

type Way = 'up' | 'down' | 'left' | 'right'
type Press = { code: string; name: string; repeat: boolean }

const LIT_MS = 300
const DRAWN_MS = 3_000
const NUDGE_MS = 150
const STILL_MS = 300 // of a refusal mark
const ANSWER_MS = 1_500

// Why a disabled control is off. `Tips` parks the title of a hovered or focused one in `data-tip`.
export const whyOff = (el: HTMLElement) => el.dataset.tip || el.title || 'Not available now'

const NAMES: Partial<Record<string, string>> = {
  ArrowUp: '↑',
  ArrowDown: '↓',
  ArrowLeft: '←',
  ArrowRight: '→',
  Enter: '⏎',
  NumpadEnter: '⏎',
  Escape: 'esc',
  Space: 'space',
  Tab: 'tab',
  Backspace: '⌫',
  Period: '.',
  Comma: ',',
  Slash: '/',
  Semicolon: ';',
  Quote: "'",
  BracketLeft: '[',
  BracketRight: ']',
  Backslash: '\\',
  Minus: '-',
  Equal: '=',
  Backquote: '`',
}
const SHIFTED: Partial<Record<string, string>> = { Slash: '?', Semicolon: ':' }

const WAYS: Partial<Record<string, Way>> = {
  ArrowUp: 'up',
  KeyK: 'up',
  Comma: 'up',
  PageUp: 'up',
  Home: 'up',
  ArrowDown: 'down',
  KeyJ: 'down',
  Period: 'down',
  PageDown: 'down',
  End: 'down',
  ArrowLeft: 'left',
  ArrowRight: 'right',
}

const MODIFIERS = new Set(['Shift', 'Control', 'Alt', 'AltGraph', 'Meta', 'CapsLock', 'NumLock', 'ScrollLock', 'Fn'])
const ENTERS = new Set(['Enter', 'NumpadEnter'])
const PAGERS = new Set(['PageUp', 'PageDown', 'Home', 'End'])

let live: Press | undefined // the key being handled
let newest: Press | undefined
let answered = false // the held key has had its answer
let answer: KeyAnswer | undefined
let answers = 0
let expiry: ReturnType<typeof setTimeout> | undefined
const readers = new Set<() => void>()

function show(next: KeyAnswer | undefined) {
  clearTimeout(expiry)
  if (answer === next) return
  answer = next
  for (const read of readers) read()
}

export const clearAnswer = () => show(undefined)

export const echoDrawn = () => readers.size > 0

// By the physical key, as the page's keys are.
function nameOf({ code, key, shiftKey }: KeyboardEvent): string {
  const name = NAMES[code] ?? /^(?:Key|Digit)(.)$/.exec(code)?.[1].toLowerCase()
  if (!name) return key
  if (!shiftKey) return name
  return SHIFTED[code] ?? '⇧' + name.toUpperCase()
}

const silent = (e: KeyboardEvent) => {
  const el = e.target instanceof Element ? e.target : null
  if (e.metaKey || e.ctrlKey || e.altKey || composing(e)) return true
  return (typingIn(el) && !el?.matches(TOGGLE)) || (overlayOpen() && !el?.closest('[data-hero-panel]'))
}

// Hears each key before the page's own listeners, which answer it while they run. Returns the removal.
export function watchKeys(on: () => boolean): () => void {
  let end: ReturnType<typeof setTimeout> | undefined
  const down = (e: KeyboardEvent) => {
    clearTimeout(end)
    live = newest = undefined
    if (MODIFIERS.has(e.key)) return
    if (!e.repeat) {
      answered = false
      clearAnswer()
    }
    if (!on() || silent(e)) return
    live = newest = { code: e.code, name: nameOf(e), repeat: e.repeat }
    end = setTimeout(() => (live = undefined))
  }
  addEventListener('keydown', down, true)
  addEventListener('pointerdown', clearAnswer, true)
  return () => {
    removeEventListener('keydown', down, true)
    removeEventListener('pointerdown', clearAnswer, true)
    clearTimeout(end)
    live = newest = undefined
    clearAnswer()
  }
}

const refusalOf = (code: string) => {
  if (ENTERS.has(code)) return 'enter'
  return code === 'Space' ? 'space' : 'key'
}

// A refused key also marks what is selected, seen with the sound off.
const say = (text: string, tone: Tone) => {
  const on = document.activeElement
  if (live && on instanceof HTMLElement && on !== document.body) mark(on, 'nudge', refusalOf(live.code), STILL_MS)
  show({ id: ++answers, key: live?.name, text, tone })
}

// Says that the live key does nothing here.
export function noAction() {
  if (!live || answered) return
  answered = true
  say('no action here', 'idle')
  expiry = setTimeout(clearAnswer, ANSWER_MS)
}

// Whether the live key, or a click, may still be answered; it is taken as answered.
function takes(): boolean {
  if (live && answered) return false
  answered ||= !!live
  return true
}

// Says why an action cannot run, until the next key, press or message.
export function unavailable(why: string, tone: Tone = 'fail') {
  if (takes()) say(why, tone)
}

// Says which second press runs the action: no refusal, so nothing is marked.
export function askAgain(text: string, tone: Tone) {
  if (takes()) show({ id: ++answers, key: live?.name, text, tone })
}

const marks = { lit: new WeakMap<Element, number>(), nudge: new WeakMap<Element, number>() }

function mark(el: HTMLElement, name: keyof typeof marks, value: string, ms: number) {
  clearTimeout(marks[name].get(el))
  const drop = () => el.removeAttribute('data-' + name)
  drop()
  void el.offsetWidth // a mark set again without a layout between would not start its animation anew
  el.setAttribute('data-' + name, value)
  marks[name].set(el, window.setTimeout(drop, ms))
}

let waiting: (() => void) | undefined // drops the flash still waiting for its content

// Flashes the block that became the active one.
export function lit(el: Element | null | undefined) {
  if (!(el instanceof HTMLElement)) return
  waiting?.()
  mark(el, 'lit', '', LIT_MS)
}

// Flashes what `pick` finds once its desk or page holds no skeleton, or after DRAWN_MS; a move of the user drops it.
// Returns the cancel.
export function litWhenDrawn(pick: () => Element | null | undefined): () => void {
  waiting?.()
  const end = performance.now() + DRAWN_MS
  let frame = 0
  const cancel = () => {
    cancelAnimationFrame(frame)
    for (const type of USER_MOVES) removeEventListener(type, cancel, true)
    if (waiting === cancel) waiting = undefined
  }
  const drawn = () => {
    const el = pick()
    return !!el && !(el.closest('[data-desk], main') ?? el).querySelector('.shimmer')
  }
  const wait = () => {
    frame = requestAnimationFrame(() => {
      if (performance.now() < end && !drawn()) return wait()
      // One frame more, so the content is painted.
      frame = requestAnimationFrame(() => {
        cancel()
        lit(pick())
      })
    })
  }
  waiting = cancel
  for (const type of USER_MOVES) addEventListener(type, cancel, true)
  wait()
  return cancel
}

// Nudges what stands at the edge the live key pressed against.
export function edge(el: Element | null | undefined) {
  if (!live || answered) return
  const way = WAYS[live.code]
  if (!way || !(el instanceof HTMLElement) || el === document.body) return noAction()
  answered = true
  // A static paint needs longer than a movement to be seen.
  mark(el, 'nudge', way, still() ? STILL_MS : NUDGE_MS)
}

function hasRoom(box: Element, way: Way): boolean {
  const { overflowX, overflowY } = getComputedStyle(box)
  const [flow, at, view, all] =
    way === 'left' || way === 'right'
      ? [overflowX, box.scrollLeft, box.clientWidth, box.scrollWidth]
      : [overflowY, box.scrollTop, box.clientHeight, box.scrollHeight]
  if (flow !== 'auto' && flow !== 'scroll') return false
  return way === 'up' || way === 'left' ? at > 0 : at + view < all - 1
}

// Where the browser scrolls on the key, which it does not on a shifted arrow.
function scrollWay({ code, shiftKey }: KeyboardEvent): Way | undefined {
  if (code === 'Space') return shiftKey ? 'up' : 'down'
  return PAGERS.has(code) || (code.startsWith('Arrow') && !shiftKey) ? WAYS[code] : undefined
}

function scrolls(e: KeyboardEvent, from: Element | null): boolean {
  const way = scrollWay(e)
  let box = from === document.body ? document.querySelector('main') : from
  for (; way && box; box = box.parentElement) if (hasRoom(box, way)) return true
  return false
}

// Whether the browser itself answers the key on the focused control.
function browserActs(e: KeyboardEvent, on: Element | null): boolean {
  if (ENTERS.has(e.code))
    return !!on?.matches(`button, a[href], summary, [role="button"], [role="link"], form input, ${TOGGLE}`)
  if (e.code === 'Space' && on?.matches('[data-crew-agent]')) return true
  if (e.code === 'Tab') return !document.hasFocus()
  return (e.code.startsWith('Arrow') && !!on?.matches('[type="radio"]')) || scrolls(e, on)
}

// Answers a key no listener took. Decided in the next frame, when the listeners after this one have run.
export function missed(e: KeyboardEvent) {
  const press = live
  if (!press || answered) return
  const on = document.activeElement
  const off = ENTERS.has(e.code) ? on?.closest<HTMLElement>('[aria-disabled="true"]') : null
  const acts = browserActs(e, on)
  requestAnimationFrame(() => {
    if (newest !== press || e.defaultPrevented || document.activeElement !== on) return
    live = press
    if (off) unavailable(whyOff(off))
    else if (!acts) (e.code !== 'Space' && scrollWay(e) ? edge : noAction)(on)
    live = undefined
  })
}

const subscribe = (read: () => void) => {
  readers.add(read)
  return () => void readers.delete(read)
}

// The answer a footer shows; one that leaves the page takes it along.
export function useKeyEcho(): KeyAnswer | undefined {
  useEffect(() => clearAnswer, [])
  return useSyncExternalStore(subscribe, () => answer)
}
