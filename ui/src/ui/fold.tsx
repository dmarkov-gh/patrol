import clsx from 'clsx'
import { useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode } from 'react'

import { noteUpdate } from '../lib/update-trail'

const LONG = 320
const CLIP = 240
const FADE = 'linear-gradient(to bottom, #000 calc(100% - 3rem), transparent)'

const clippedAt = (height: number): CSSProperties => ({
  maxHeight: height,
  overflow: 'hidden',
  maskImage: FADE,
  WebkitMaskImage: FADE,
})

const MARGIN = 32

// The top edge of the nearest scrolling ancestor, else of the window.
function scrollerTop(el: HTMLElement) {
  for (let p = el.parentElement; p; p = p.parentElement) {
    if (/auto|scroll/.test(getComputedStyle(p).overflowY)) return p.getBoundingClientRect().top
  }
  return 0
}

// `count` rows are named on Show all; `inset` puts the button on a section's heading inset; `clip` is the folded
// height; a `wide` button spans the row, so ↓ reaches it from a control at the row's far end.
export function Fold({
  count,
  inset,
  clip = CLIP,
  wide,
  children,
}: {
  count?: number
  inset?: boolean
  clip?: number
  wide?: boolean
  children: ReactNode
}) {
  const [open, setOpen] = useState(false)
  const [long, setLong] = useState(false)
  const outer = useRef<HTMLDivElement>(null)
  const body = useRef<HTMLDivElement>(null)
  const measured = useRef(false) // read by the observer, which keeps the first `measure`
  const limit = useRef(clip)
  const fresh = useRef(false) // long, and the clipped body is not measured yet
  const held = useRef<number | null>(null) // that height: clipping may itself take it under the threshold
  const measure = () => {
    const el = body.current
    if (!el) return
    const height = el.scrollHeight
    if (fresh.current && el.dataset.fold === 'clipped') {
      held.current = height
      fresh.current = false
    }
    const next = height > limit.current + LONG - CLIP || (held.current !== null && height >= held.current)
    if (next !== measured.current) {
      noteUpdate('Fold')
      fresh.current = next
      if (!next) held.current = null
    }
    measured.current = next
    setLong(next)
  }
  useLayoutEffect(() => {
    if (limit.current !== clip) {
      fresh.current = false
      held.current = null
    }
    limit.current = clip
    measure()
  })
  useLayoutEffect(() => {
    const el = body.current
    if (!el || typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    for (const c of Array.from(el.children)) ro.observe(c)
    return () => ro.disconnect()
  }, [])
  const clipped = long && !open
  const back = useRef(false)
  const button = useRef<HTMLButtonElement>(null)
  useLayoutEffect(() => {
    if (back.current) outer.current?.scrollIntoView({ block: 'start' })
    // The opened text pushes a `wide` button, which holds the selection, out of sight.
    else if (wide && open) button.current?.scrollIntoView({ block: 'nearest' })
    back.current = false
  }, [open, wide])
  const toggle = () => {
    const el = outer.current
    back.current = open && !!el && el.getBoundingClientRect().top < scrollerTop(el) + MARGIN
    setOpen(!open)
  }
  return (
    <div ref={outer} className="min-w-0" style={{ scrollMarginTop: MARGIN }}>
      {/* Widened leftwards, so a list's hanging numbers are inside the clip. */}
      <div
        ref={body}
        data-fold={clipped ? 'clipped' : 'whole'}
        className="-ml-3 pl-3"
        style={clipped ? clippedAt(clip) : undefined}
      >
        {children}
      </div>
      {long && (
        <button
          ref={button}
          type="button"
          aria-expanded={open}
          onClick={toggle}
          className={clsx(
            'mt-1 cursor-pointer text-12 text-accent hover:underline',
            inset && 'px-3 pb-2',
            wide && 'block w-full scroll-mb-1 rounded text-left focus-visible:outline-2 focus-visible:outline-accent',
          )}
        >
          {open ? 'Show less' : 'Show all' + (count ? ' ' + count : '')}
        </button>
      )}
    </div>
  )
}
