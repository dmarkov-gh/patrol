import { routeOf } from '../lib/hash'
import { FOCUSABLE } from '../ui/desk-keys'
import { frame, onSub, OVERLAY } from './blocks'

// Marks the box that took a lost focus over: its readers take it for `body`.
const HELD = 'data-focus-held'
const BOXES =
  '[role="dialog"], [data-record-row], [data-list-row], [data-desk-row], [data-column-row], [data-pick], ' +
  '[data-setting], [data-setting-group], [data-desk-detail], [data-column], [data-page-block]'
// A column or a record keeps the focus for its own block.
const INNER = ':is([data-column], [data-desk-detail]) [data-page-block]'
// Blocks on a page without a desk alone.
const SUB_BOXES = '[data-block-root], [data-sub-block], [data-page-head]'
const FRAMED = `[data-page-block], ${SUB_BOXES}`
const PRESSABLE = `${FOCUSABLE}, [tabindex]`

const shown = (el: Element) => el.isConnected && !el.closest('[hidden], [inert]') && el.checkVisibility?.() !== false

const drawnRoute = () => routeOf(location.hash).join('/')

// A press of the mouse or a finger frames and outlines nothing.
function land(el: HTMLElement, pointer: boolean) {
  const framed = !pointer && el.matches(FRAMED)
  const added = !framed && !el.hasAttribute('tabindex')
  el.setAttribute(HELD, pointer ? 'pointer' : '')
  if (framed) frame(el, true)
  else {
    if (added) el.tabIndex = -1
    el.focus({ preventScroll: true, ...(pointer && { focusVisible: false }) })
  }
  const settle = (e: FocusEvent) => {
    const over = e.target instanceof Element ? e.target.closest(OVERLAY) : null
    // A menu or dialog over the box hands the focus back.
    if (document.activeElement === el || (over && !over.contains(el))) return
    el.removeAttribute(HELD)
    if (added) el.removeAttribute('tabindex')
    document.removeEventListener('focusin', settle)
  }
  document.addEventListener('focusin', settle)
}

// A focused element removed or hidden passes the focus to the nearest box around it still drawn, a frame later, so a
// page's own restore wins. Returns the removal.
export function holdFocus(): () => void {
  let held: { el: HTMLElement; chain: HTMLElement[]; route: string } | undefined
  let queued = 0
  let pointer = false
  const keyed = () => (pointer = false)
  const keep = (el: HTMLElement) => {
    const chain: HTMLElement[] = []
    for (let up = el.parentElement; up; up = up.parentElement) chain.push(up)
    held = { el, chain, route: drawnRoute() }
  }
  const focused = (e: FocusEvent) => {
    if (e.target instanceof HTMLElement && e.target !== document.body) keep(e.target)
  }
  // WebKit does not focus a pressed button.
  const pressed = (e: Event) => {
    pointer = true
    const el = e.target instanceof Element ? e.target.closest<HTMLElement>(PRESSABLE) : null
    if (el) keep(el)
    else held = undefined
  }
  // A removal may blur first, and a window switch keeps the element active.
  const left = (e: FocusEvent) => {
    const was = held
    if (e.target !== was?.el) return
    queueMicrotask(() => {
      if (held === was && shown(was.el) && document.activeElement !== was.el) held = undefined
    })
  }
  const check = () => {
    queued = 0
    const was = held
    if (!was || shown(was.el)) return
    held = undefined
    const at = document.activeElement
    if (at instanceof HTMLElement && at !== document.body && at !== was.el) return keep(at)
    const boxes = onSub() ? `${BOXES}, ${SUB_BOXES}` : BOXES
    // The box of a whole page waits for `frameFirst` on a new route.
    const page = was.route === drawnRoute() ? null : document.querySelector('main [data-sub-block]')
    const to = was.chain.find(a => a !== page && a.matches(boxes) && !a.matches(INNER) && shown(a))
    if (to) land(to, pointer)
  }
  const drawn = new MutationObserver(() => {
    if (held && !queued) queued = requestAnimationFrame(check)
  })
  const attributeFilter = ['hidden', 'inert', 'class', 'style', 'open']
  drawn.observe(document.body, { childList: true, subtree: true, attributeFilter })
  document.addEventListener('focusin', focused, true)
  document.addEventListener('focusout', left, true)
  document.addEventListener('pointerdown', pressed, true)
  document.addEventListener('keydown', keyed, true)
  // The app loads this module late: a focus may be there already.
  if (document.activeElement instanceof HTMLElement && document.activeElement !== document.body)
    keep(document.activeElement)
  return () => {
    drawn.disconnect()
    cancelAnimationFrame(queued)
    document.removeEventListener('focusin', focused, true)
    document.removeEventListener('focusout', left, true)
    document.removeEventListener('pointerdown', pressed, true)
    document.removeEventListener('keydown', keyed, true)
  }
}
