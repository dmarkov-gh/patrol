import { useEffect, useLayoutEffect, useRef, useState } from 'react'

import { noteUpdate } from '../lib/update-trail'

const DELAY = 150
const GAP = 6
const EDGE = 8

type Tip = { text: string; rect: DOMRect; x: number | null; ring: number; side: boolean }

const titled = (n: EventTarget | null): HTMLElement | SVGElement | null =>
  n instanceof Element ? n.closest<HTMLElement | SVGElement>('[title], [data-tip]') : null

const squash = (s: string | null | undefined) => (s ?? '').replace(/\s+/g, ' ').trim()

const clipped = (el: Element) =>
  [el, ...el.querySelectorAll('*')].some(n => n.scrollWidth > n.clientWidth + 1 || n.scrollHeight > n.clientHeight + 1)

// `[data-tip-part]` descendants, when any, alone say whether the tip text is shown in full.
function shownInFull(target: Element, text: string) {
  const parts = [...target.querySelectorAll('[data-tip-part]')]
  if (parts.length) return !parts.some(clipped)
  return squash(visibleBox(target).textContent).includes(squash(text)) && !clipped(target)
}

// A stretched row title (`after:absolute after:inset-0`) is anchored by the row it covers.
function visibleBox(el: Element): Element {
  const after = getComputedStyle(el, '::after')
  if (after.position !== 'absolute' || after.content === 'none') return el
  if (getComputedStyle(el).position !== 'static') return el
  return el instanceof HTMLElement ? (el.offsetParent ?? el) : el
}

// Largest spread of a box-shadow ring on the target, so the gap is measured from the ring.
function ringOf(el: Element) {
  const shadow = getComputedStyle(el).boxShadow
  if (shadow === 'none') return 0
  const spreads = shadow
    .split(/,(?![^(]*\))/)
    .map(s => (s.includes('inset') ? 0 : Number(/(?:-?[\d.]+px\s+){3}(-?[\d.]+)px/.exec(s)?.[1] ?? 0)))
  return Math.max(0, ...spreads)
}

// Shows every `title` as the page's own tip; the text is parked in `data-tip` and `title` blanked, not removed.
export function Tips() {
  const [tip, setTip] = useState<Tip | null>(null)
  const [pos, setPos] = useState<{ left: number; top: number } | null>(null)
  const ref = useRef<HTMLDivElement>(null)

  useEffect(() => {
    let target: Element | null = null
    let timer = 0
    let pointerX: number | null = null
    let watch = 0
    const observer = new MutationObserver(() => {
      if (!target) return
      const t = target.getAttribute('title')
      if (t === null) return hide()
      const text = t.trim()
      if (!text) return
      target.setAttribute('title', '')
      target.setAttribute('data-tip', text)
      setTip(cur => cur && { ...cur, text })
    })

    const restore = () => {
      observer.disconnect()
      window.clearInterval(watch)
      if (!target) return
      const t = target.getAttribute('data-tip')
      if (t !== null && target.getAttribute('title') === '') target.setAttribute('title', t)
      target.removeAttribute('data-tip')
      target = null
    }
    const hide = () => {
      window.clearTimeout(timer)
      restore()
      setTip(null)
    }
    const enter = (e: Event) => {
      if (e.type === 'focusin' && !(e.target instanceof Element && e.target.matches(':focus-visible'))) return
      pointerX = e instanceof PointerEvent ? e.clientX : null
      const el = titled(e.target)
      if (el === target) return
      hide()
      if (!el) return
      const text = el.getAttribute('title')?.trim()
      if (!text) return
      el.setAttribute('data-tip', text)
      el.setAttribute('title', '')
      target = el
      observer.observe(el, { attributes: true, attributeFilter: ['title'] })
      watch = window.setInterval(() => target?.isConnected || hide(), 200)
      timer = window.setTimeout(() => {
        if (!target?.isConnected) return hide()
        if (target.getAttribute('aria-expanded') === 'true') return
        const now = target.getAttribute('data-tip') ?? text
        if (shownInFull(target, now)) return
        const rect = visibleBox(target).getBoundingClientRect()
        const side = target.hasAttribute('data-tip-side')
        setTip({ text: now, rect, x: pointerX, ring: ringOf(target), side })
      }, DELAY)
    }
    const key = (e: KeyboardEvent) => e.key === 'Escape' && hide()
    const leave = (e: MouseEvent) => e.relatedTarget === null && hide()
    // A click hides the tip; the next pointer event re-enters the element under it, which may carry a new title by then.
    let rearm = false
    const down = () => {
      hide()
      rearm = true
    }
    const again = (e: Event) => {
      if (!rearm) return
      rearm = false
      enter(e)
    }

    document.addEventListener('pointerover', enter)
    document.addEventListener('pointerup', again)
    document.addEventListener('pointermove', again)
    document.addEventListener('focusin', enter)
    document.addEventListener('focusout', hide)
    document.addEventListener('pointerdown', down, true)
    document.addEventListener('scroll', hide, true)
    document.addEventListener('keydown', key)
    document.documentElement.addEventListener('mouseleave', leave)
    window.addEventListener('blur', hide)
    return () => {
      hide()
      document.removeEventListener('pointerover', enter)
      document.removeEventListener('pointerup', again)
      document.removeEventListener('pointermove', again)
      document.removeEventListener('focusin', enter)
      document.removeEventListener('focusout', hide)
      document.removeEventListener('pointerdown', down, true)
      document.removeEventListener('scroll', hide, true)
      document.removeEventListener('keydown', key)
      document.documentElement.removeEventListener('mouseleave', leave)
      window.removeEventListener('blur', hide)
    }
  }, [])

  useLayoutEffect(() => {
    const el = ref.current
    if (!tip || !el) return setPos(null)
    const { offsetWidth: width, offsetHeight: height } = el
    const { rect, ring, side } = tip
    const vw = document.documentElement.clientWidth
    const vh = window.innerHeight
    const gap = GAP + ring
    const beside = side && rect.right + gap + width <= vw - EDGE
    const below = rect.bottom + gap + height <= vh - EDGE
    const x = tip.x === null ? rect.left + rect.width / 2 : Math.min(Math.max(tip.x, rect.left), rect.right)
    let left = Math.min(Math.max(EDGE, x - width / 2), Math.max(EDGE, vw - width - EDGE))
    let top = below ? rect.bottom + gap : Math.max(EDGE, rect.top - gap - height)
    if (beside) {
      left = rect.right + gap
      top = Math.max(EDGE, Math.min(rect.top + (rect.height - height) / 2, vh - EDGE - height))
    }
    noteUpdate('Tips')
    setPos({ left, top })
  }, [tip])

  if (!tip) return null
  return (
    <div
      ref={ref}
      role="tooltip"
      style={{ left: pos?.left ?? 0, top: pos?.top ?? 0, visibility: pos ? 'visible' : 'hidden' }}
      className="pointer-events-none fixed z-[60] max-w-[min(20rem,calc(100vw-1rem))] rounded-xl border border-line bg-panel px-2.5 py-1.5 text-12 leading-snug break-words whitespace-pre-line text-fg shadow-2xl shadow-black/20 motion-safe:animate-[pop_.12s_ease-out]"
    >
      {tip.text}
    </div>
  )
}
