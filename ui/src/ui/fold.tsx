import clsx from 'clsx'
import { useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode } from 'react'

import { noteUpdate } from '../lib/update-trail'

const LONG = 320
const CLIP = 240
const FADE = 'linear-gradient(to bottom, #000 calc(100% - 3rem), transparent)'

const clipped: CSSProperties = { maxHeight: CLIP, overflow: 'hidden', maskImage: FADE, WebkitMaskImage: FADE }

const MARGIN = 32

// The top edge of the nearest scrolling ancestor, else of the window.
function scrollerTop(el: HTMLElement) {
  for (let p = el.parentElement; p; p = p.parentElement) {
    if (/auto|scroll/.test(getComputedStyle(p).overflowY)) return p.getBoundingClientRect().top
  }
  return 0
}

// `count` rows are named on Show all; `inset` puts the button on a section's heading inset.
export function Fold({ count, inset, children }: { count?: number; inset?: boolean; children: ReactNode }) {
  const [open, setOpen] = useState(false)
  const [long, setLong] = useState(false)
  const outer = useRef<HTMLDivElement>(null)
  const body = useRef<HTMLDivElement>(null)
  const measured = useRef(false) // read by the observer, which keeps the first `measure`
  const measure = () => {
    const el = body.current
    if (!el) return
    const next = el.scrollHeight > LONG
    if (next !== measured.current) noteUpdate('Fold')
    measured.current = next
    setLong(next)
  }
  useLayoutEffect(measure)
  useLayoutEffect(() => {
    const el = body.current
    if (!el || typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    for (const c of Array.from(el.children)) ro.observe(c)
    return () => ro.disconnect()
  }, [])
  const clip = long && !open
  const back = useRef(false)
  useLayoutEffect(() => {
    if (back.current) outer.current?.scrollIntoView({ block: 'start' })
    back.current = false
  }, [open])
  const toggle = () => {
    const el = outer.current
    back.current = open && !!el && el.getBoundingClientRect().top < scrollerTop(el) + MARGIN
    setOpen(!open)
  }
  return (
    <div ref={outer} className="min-w-0" style={{ scrollMarginTop: MARGIN }}>
      <div ref={body} data-fold={clip ? 'clipped' : 'whole'} style={clip ? clipped : undefined}>
        {children}
      </div>
      {long && (
        <button
          type="button"
          aria-expanded={open}
          onClick={toggle}
          className={clsx('mt-1 cursor-pointer text-[12px] text-accent hover:underline', inset && 'px-3 pb-2')}
        >
          {open ? 'Show less' : 'Show all' + (count ? ' ' + count : '')}
        </button>
      )}
    </div>
  )
}
