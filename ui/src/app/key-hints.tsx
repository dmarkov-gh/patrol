import { useEffect, useEffectEvent, useState } from 'react'

import { keyHintsOn, openBlock, overlayOpen, typingIn } from './hooks'
import { NAV } from './nav'

type Kind = 'tab' | 'head' | 'row' | 'act'
type Target = { el: HTMLElement; kind: Kind; key: string }
type Cap = { key: string; x: number; y: number }

// No Z: ⌥z is the header's switch.
const ALPHABET = 'ABCDEFGHIJKLMNOPQRSTUVWXY'

const LETTERED: [Kind, string][] = [
  ['head', 'main [data-block-head]'],
  ['row', 'main [data-key-row]'],
  ['act', '[data-key-acts] :is(button, a[href]):not([aria-hidden])'],
]

const all = (sel: string) => [...document.querySelectorAll<HTMLElement>(sel)]

function labelOf(el: HTMLElement, kind: Kind): string {
  if (kind === 'act') return el.getAttribute('aria-label') || el.title || (el.textContent ?? '')
  return el.querySelector(':scope > span:not([aria-hidden])')?.textContent ?? ''
}

// `letters` holds each target's letter while ⌥ is held, so a changed view does not reshuffle the others. A tab that
// draws its own keycap gets none.
function targets(letters: Map<HTMLElement, string>): Target[] {
  const tabs = NAV.slice(0, 4).flatMap((n, i): Target[] =>
    all(`header nav a[href="#/${n.id}"]:not(:has(kbd))`).map(el => ({ el, kind: 'tab', key: String(i + 1) })),
  )
  const found = LETTERED.flatMap(([kind, sel]) => all(sel).map(el => ({ el, kind })))
  const used = new Set(found.map(t => letters.get(t.el)))
  for (const { el, kind } of found) {
    if (letters.has(el)) continue
    const own = [...labelOf(el, kind).toUpperCase()].filter(c => ALPHABET.includes(c))
    const letter = [...own, ...ALPHABET].find(c => !used.has(c))
    if (!letter) continue
    letters.set(el, letter)
    used.add(letter)
  }
  return [
    ...tabs,
    ...found.flatMap(t => {
      const key = letters.get(t.el)
      return key ? [{ ...t, key }] : []
    }),
  ]
}

function inView(el: HTMLElement): boolean {
  if (!(el.checkVisibility?.() ?? true)) return false
  const r = el.getBoundingClientRect()
  const x = r.left + r.width / 2
  const y = r.top + r.height / 2
  const box = el.closest('main')?.getBoundingClientRect()
  const top = Math.max(0, box?.top ?? 0)
  const bottom = Math.min(innerHeight, box?.bottom ?? innerHeight)
  return r.width > 0 && r.height > 0 && x >= 0 && x <= innerWidth && y >= top && y <= bottom
}

function capOf({ el, kind, key }: Target): Cap {
  const r = el.getBoundingClientRect()
  const middle = r.top + r.height / 2
  if (kind === 'head') {
    // A head with no chevron or spacer starts with its title, so the keycap goes after its text.
    const led = el.firstElementChild?.matches('svg, [aria-hidden]')
    const after = !led && el.lastElementChild?.getBoundingClientRect()
    return { key, x: after ? after.right + 14 : r.left + 8, y: middle }
  }
  if (kind === 'row') {
    // At the screen edge it would cover the icon: it goes before the trailing chevron instead.
    const end = r.left < 12 && el.lastElementChild?.getBoundingClientRect()
    return { key, x: end ? end.left - 10 : r.left + 3, y: middle }
  }
  if (kind === 'tab' && el.hasAttribute('aria-current')) return { key, x: r.left + 4, y: middle }
  return { key, x: r.left + r.width / 2, y: r.bottom }
}

const blocked = () => typingIn(document.activeElement) || overlayOpen()

// `confirmed`: the user has given the second press, so the click passes for the mouse's.
export function pressControl(el: HTMLElement, confirmed = false) {
  el.focus()
  // A menu trigger ignores click().
  if (el.getAttribute('aria-haspopup') === 'menu')
    el.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
  else if (confirmed) el.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, detail: 1 }))
  else el.click()
}

function act({ el, kind }: Target, shift: boolean) {
  if (kind !== 'head' || !shift) return pressControl(el)
  el.focus()
  if (el.closest('[data-block-root]')?.querySelector(':scope > header [data-block-open]')) openBlock()
  else if (el.getAttribute('aria-expanded') === 'false') el.click()
}

// Keycaps on the page while ⌥ is held on a Mac; a letter or digit then acts on its target.
export function KeyHints({ enabled, openPage }: { enabled: boolean; openPage: (n: number) => void }) {
  const [caps, setCaps] = useState<Cap[]>([])
  const open = useEffectEvent(openPage)
  useEffect(() => {
    if (!enabled || !keyHintsOn()) return
    const letters = new Map<HTMLElement, string>()
    let held = false
    let frame = 0
    let drawn = '[]'
    const show = (next: Cap[]) => {
      const sig = JSON.stringify(next)
      if (sig === drawn) return
      drawn = sig
      setCaps(next)
    }
    const draw = () => {
      frame = 0
      if (held)
        show(
          blocked()
            ? []
            : targets(letters)
                .filter(t => inView(t.el))
                .map(capOf),
        )
    }
    const schedule = () => {
      if (held && !frame) frame = requestAnimationFrame(draw)
    }
    const observer = new MutationObserver(schedule)
    const events = ['scroll', 'resize', 'animationend', 'transitionend', 'focusin', 'focusout']
    const release = () => {
      held = false
      cancelAnimationFrame(frame)
      frame = 0
      observer.disconnect()
      events.forEach(e => removeEventListener(e, schedule, true))
      letters.clear()
      show([])
    }
    const hold = () => {
      held = true
      observer.observe(document.body, { subtree: true, childList: true, attributes: true, characterData: true })
      events.forEach(e => addEventListener(e, schedule, true))
      draw()
    }
    const down = (e: KeyboardEvent) => {
      if (e.metaKey || e.ctrlKey) return release()
      if (e.key === 'Alt') {
        if (!held) hold()
        return
      }
      if (!held || !e.altKey || blocked()) return
      const digit = /^Digit([1-4])$/.exec(e.code)?.[1]
      if (digit) {
        e.preventDefault()
        if (!e.repeat) open(Number(digit))
        return
      }
      const letter = /^Key([A-Z])$/.exec(e.code)?.[1]
      const target = letter && targets(letters).find(t => t.key === letter && inView(t.el))
      if (!target) return
      e.preventDefault()
      // Autorepeat would confirm an armed button.
      if (!e.repeat) act(target, e.shiftKey)
    }
    const up = (e: KeyboardEvent) => {
      if (e.key === 'Alt') release()
    }
    addEventListener('keydown', down)
    addEventListener('keyup', up)
    addEventListener('blur', release)
    return () => {
      removeEventListener('keydown', down)
      removeEventListener('keyup', up)
      removeEventListener('blur', release)
      release()
    }
  }, [enabled])
  if (!caps.length) return null
  return (
    <div data-testid="key-hints" aria-hidden className="pointer-events-none fixed inset-0 z-40">
      {caps.map(c => (
        <kbd
          key={c.key}
          className="absolute flex size-5 -translate-x-1/2 -translate-y-1/2 items-center justify-center rounded-md border border-accent bg-panel font-mono text-12 text-accent shadow-md shadow-black/20"
          style={{ left: Math.max(c.x, 10), top: c.y }}
        >
          {c.key}
        </kbd>
      ))}
    </div>
  )
}
