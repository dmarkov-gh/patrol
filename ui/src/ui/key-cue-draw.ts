import type { DeskHint } from './desk'

export type Kind = 'go' | 'act'

export type Style = Partial<CSSStyleDeclaration>

const MORPH = { duration: 180, easing: 'ease-out' }

// jsdom has no `matchMedia`.
export const still = () =>
  typeof window.matchMedia === 'function' && window.matchMedia('(prefers-reduced-motion: reduce)').matches

// Where Enter leads from `on`: beside it, to an act or another page, or neither, as on a step that only shows its card.
export function kindOf(enter: DeskHint | undefined, on: Element): Kind | undefined {
  if (!enter) return undefined
  if (on.closest('[data-track]')) return on.matches('a[href]') ? 'go' : undefined
  // A pin leaves for another page.
  if (on.closest('[data-pin]')) return 'act'
  return enter.beside ? 'go' : 'act'
}

export const box = (el: Element | null | undefined) => {
  const r = el?.getBoundingClientRect()
  return r && r.width > 0 && r.height > 0 ? r : undefined
}

export function show(el: HTMLElement | null, style?: Style) {
  if (!el) return
  el.style.display = style ? '' : 'none'
  if (style) Object.assign(el.style, style)
}

// A page block draws a frame of its own.
export const BLOCK =
  '[data-page-block], [data-block-root], [data-sub-block], [data-page-head], [data-list-block][data-framed]'

// The card a record row is the whole content of, which then stands for it.
export function cardOf(row: Element) {
  const card = row.matches('[data-record-row]') ? row.parentElement?.closest('[data-sub-block]') : undefined
  if (!card || !(parseFloat(getComputedStyle(card).borderTopLeftRadius) > 0)) return undefined
  return card.querySelectorAll('[data-record-row]').length === 1 ? card : undefined
}

export const areaOf = (el: Element) =>
  el.closest('[data-column], [data-sub-block], [data-block-root], [data-page-block]')

// The right corners to draw: the element's own, else those of the rounded card whose corner it stands in.
function corners(el: Element) {
  const r = el.getBoundingClientRect()
  return (['top', 'bottom'] as const).map(side => {
    const prop = side === 'top' ? 'borderTopRightRadius' : 'borderBottomRightRadius'
    for (let at: Element | null = el; at && at !== document.body; at = at.parentElement) {
      const c = at.getBoundingClientRect()
      if (at !== el && (Math.abs(c.right - r.right) > 6 || Math.abs(c[side] - r[side]) > 14)) continue
      const radius = parseFloat(getComputedStyle(at)[prop]) || 0
      if (radius) return radius
    }
    return 0
  })
}

// Tailwind's `shadow-none` computes to layers of a clear colour, no ring.
const CLEAR = /rgba\([^)]*, 0\)|\/ 0\)|transparent|#0000\b/
const shadowed = (shadow: string) => shadow !== 'none' && shadow.split(/,(?![^(]*\))/).some(x => !CLEAR.test(x))

// A control with a ring of its own already has the whole border.
const ringed = (on: Element, style: CSSStyleDeclaration) =>
  on.matches('button, a[href], [role="button"], [data-pin]') &&
  (shadowed(style.boxShadow) || style.outlineStyle !== 'none')

// The right sign of `kind` go, the whole frame of act, around `target`, the box of the selected `on`.
export function edgeStyle(seen: DOMRect, on: Element, target: Element, kind: Kind): Style | undefined {
  const style = getComputedStyle(target)
  const whole = { left: `${seen.left}px`, top: `${seen.top}px`, height: `${seen.height}px` }
  if (kind === 'act') {
    if (ringed(on, style)) return undefined
    return { ...whole, width: `${seen.width}px`, borderRadius: style.borderRadius, borderWidth: '1.5px' }
  }
  const [tr, br] = corners(target)
  // The right border stands outside, over none of the content.
  if (tr && br)
    return { ...whole, width: `${seen.width + 3}px`, borderRadius: `0 ${tr}px ${br}px 0`, borderWidth: '0 3px 0 0' }
  // A square side gets a short capsule, the twin of the Space bar: in the padding, else just outside.
  const tall = Math.min(32, seen.height * 0.6)
  const inside = parseFloat(style.paddingRight) >= 6
  return {
    left: `${seen.right + (inside ? -6 : 1)}px`,
    top: `${seen.top + (seen.height - tall) / 2}px`,
    width: '3px',
    height: `${tall}px`,
    borderRadius: '3px',
    borderWidth: '0 3px 0 0',
  }
}

// Under a frame the bar stands clear of it, else the two read as one line.
function barDrop(on: Element, target: Element, acts: boolean) {
  // The hero's frame stands inside its box.
  if (on.matches('[data-page-block="hero"]')) return -4
  // An act's whole frame, the sign's or the control's own ring.
  if (acts) return 3
  const style = getComputedStyle(target)
  const framed =
    parseFloat(style.borderTopLeftRadius) > 0 && (parseFloat(style.borderTopWidth) > 0 || style.outlineStyle !== 'none')
  return framed ? 3 : -1
}

// The hero's fold button lies over its bottom line, where the bar would stand: the bar goes under the button.
function underFold(seen: DOMRect, on: Element) {
  if (!on.matches('[data-page-block="hero"]')) return undefined
  const fold = box(document.querySelector('[data-hero-fold]'))
  return fold && Math.abs(fold.top + fold.height / 2 - seen.bottom) < fold.height / 2 ? fold.bottom + 1 : undefined
}

export function barStyle(seen: DOMRect, on: Element, target: Element, kind?: Kind): Style {
  const width = Math.round(Math.min(72, Math.max(24, seen.width * 0.5)))
  return {
    left: `${seen.left + (seen.width - width) / 2}px`,
    top: `${underFold(seen, on) ?? seen.bottom + barDrop(on, target, kind === 'act')}px`,
    width: `${width}px`,
  }
}

// What `o` moves: the record beside the list or the last column by its left edge, else the list by its right one.
export function widened(on: Element | null) {
  const columns = document.querySelectorAll('[data-column]')
  const record = document.querySelector('[data-page-block="record"]') ?? columns[columns.length - 1]
  const r = box(record ?? on?.closest('[data-page-block]'))
  return r && { r, left: !!record }
}

// The keyframe that lays `from` over `to`.
const over = (from: DOMRect, to: DOMRect) => ({
  transformOrigin: 'top left',
  translate: `${from.left - to.left}px ${from.top - to.top}px`,
  scale: `${from.width / to.width} ${from.height / to.height}`,
})

const lay = (r: DOMRect, by = 0) => ({
  left: `${r.left - by}px`,
  top: `${r.top - by}px`,
  width: `${r.width + 2 * by}px`,
  height: `${r.height + 2 * by}px`,
})

// An element of the body that lives for one animation.
function ghost(className: string, style: Style, frames: Keyframe[], timing: KeyframeAnimationOptions) {
  const el = document.createElement('div')
  el.className = 'pointer-events-none fixed z-50 ' + className
  Object.assign(el.style, style)
  document.body.append(el)
  const run = el.animate?.(frames, timing)
  if (run) run.onfinish = () => el.remove()
  else el.remove()
}

// A ring leaving the element's frame, over none of its content.
export function ripple(on: Element) {
  const r = on.getBoundingClientRect()
  ghost(
    'border-2 border-accent',
    { ...lay(r), borderRadius: getComputedStyle(on).borderRadius },
    [
      { ...lay(r), opacity: 1 },
      { ...lay(r, 9), opacity: 0 },
    ],
    { duration: 320, easing: 'ease-out' },
  )
}

// An accent box flying between a cue and what it opens: out of `from`, or with `back` folding into `to`.
export function fly(from: DOMRect, to: DOMRect, back?: boolean, solid?: boolean) {
  const at = back ? from : to
  const origin = { transformOrigin: 'top left' }
  const frames = back
    ? [
        { ...origin, opacity: 0.25 },
        { ...over(to, at), opacity: 1 },
      ]
    : [
        { ...over(from, at), opacity: 1 },
        { ...origin, opacity: 0 },
      ]
  ghost('rounded-lg ' + (solid ? 'bg-accent' : 'border-2 border-accent bg-accent/10'), lay(at), frames, MORPH)
}

// The menu grows from the Space bar.
export function grow(menu: HTMLElement, from: DOMRect, to: DOMRect) {
  menu.animate?.([{ ...over(from, to), backgroundColor: 'var(--color-accent)' }, {}], MORPH)
}
