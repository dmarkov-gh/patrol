import { useEffect, useEffectEvent, useId, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import clsx from 'clsx'
import { motion } from 'motion/react'

const PEEK_W = 320
// A spot card holds a 4-unit spot (314) inside the card's padding and border.
const PEEK_FILL_W = 340
const PEEK_GAP = 4
const PEEK_EDGE = 8
const PEEK_TAIL = 4 // the tail's reach past the gap
const PEEK_DELAY = 300
// Past the scroll that brings the focused one into sight, which would close the card.
const HELD_DELAY = 50
const BY_KEY = 'data-by-key'

// Focuses a list row for j/k: no Peek opens, its card would cover the rows they move to.
export function focusRow(row: HTMLElement, options?: FocusOptions) {
  row.setAttribute(BY_KEY, '')
  row.focus(options)
  row.removeAttribute(BY_KEY)
}

// A card on hover (after 300ms) or focus of its child, drawn in a portal so no panel clips it.
export function Peek({
  card,
  children,
  align = 'left',
  pinned,
  block,
  fill,
  open: shown,
  off,
  passEsc,
  held,
  className,
  cardWidth,
}: {
  cardWidth?: number // px, in place of the usual one
  card?: ReactNode
  children: ReactNode
  align?: 'left' | 'right'
  pinned?: boolean // the card hangs from the whole track (`[data-track]`), not from the child
  block?: boolean // the child is a whole row: the wrapper takes its width
  fill?: boolean // the child fills a grid cell: the wrapper takes its whole box
  open?: boolean // the card is shown from the start
  off?: boolean // the card is closed and does not open
  passEsc?: boolean // Escape with the focus in the child closes the card and goes on to the page
  held?: boolean // what holds the child has the keyboard's focus: the card is open while it does
  className?: string // joins the wrapper's classes
}) {
  const id = useId()
  const width = cardWidth ?? (fill ? PEEK_FILL_W : PEEK_W)
  const [isOpen, setOpen] = useState(!!shown)
  if (off && isOpen) setOpen(false)

  const open = isOpen && !off
  const trigger = useRef<HTMLSpanElement>(null)
  const box = useRef<HTMLSpanElement>(null)
  const timer = useRef<number>(undefined)
  const clear = () => window.clearTimeout(timer.current)
  const show = (delay: number) => {
    clear()
    if (!off) timer.current = window.setTimeout(() => setOpen(true), delay)
  }
  const hide = () => {
    clear()
    timer.current = window.setTimeout(() => setOpen(false), 80)
  }
  useEffect(() => clear, [])
  useEffect(() => {
    if (off) clear()
  }, [off])
  const follow = useEffectEvent(() => (held ? show(HELD_DELAY) : hide()))
  useEffect(() => {
    if (held !== undefined) follow()
  }, [held])
  useEffect(() => {
    if (!open) return
    const close = () => setOpen(false)
    const esc = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return
      if (!(passEsc && trigger.current?.contains(document.activeElement))) e.preventDefault()
      close()
    }
    // A scroll inside the card moves nothing it hangs from.
    const scrolled = (e: Event) => {
      if (!(e.target instanceof Node && box.current?.contains(e.target))) close()
    }
    document.addEventListener('keydown', esc)
    window.addEventListener('resize', close)
    window.addEventListener('scroll', scrolled, true)
    return () => {
      document.removeEventListener('keydown', esc)
      window.removeEventListener('resize', close)
      window.removeEventListener('scroll', scrolled, true)
    }
  }, [open, passEsc])
  useLayoutEffect(() => {
    const from = (pinned ? trigger.current?.closest('[data-track]') : null) ?? trigger.current
    const el = box.current
    if (!open || !from || !el) return
    const r = from.getBoundingClientRect()
    const w = Math.min(width, window.innerWidth - 2 * PEEK_EDGE)
    const h = el.getBoundingClientRect().height
    const left = Math.max(
      PEEK_EDGE,
      Math.min(align === 'right' ? r.right - w : r.left, window.innerWidth - w - PEEK_EDGE),
    )
    const below = r.bottom + PEEK_GAP
    const flip = below + h > window.innerHeight - PEEK_EDGE && r.top - PEEK_GAP - h >= PEEK_EDGE
    el.style.left = `${left}px`
    const tail = document.documentElement.dataset.keyCue ? PEEK_TAIL : 0
    el.style.top = `${flip ? r.top - PEEK_GAP - h - tail : below + tail}px`
    el.style.setProperty('--tail', `${Math.min(w - 16, Math.max(16, r.left + r.width / 2 - left))}px`)
    el.toggleAttribute('data-above', flip)
    if (shown) return
    // A layout change moves the trigger with no event, so its box is read each frame.
    let frame = 0
    const watch = () => {
      // A key nudge shifts the box and puts it back.
      const now = from.closest('[data-nudge]') ? r : from.getBoundingClientRect()
      if ((['left', 'top', 'width', 'height'] as const).some(k => Math.abs(now[k] - r[k]) > 1)) setOpen(false)
      else frame = requestAnimationFrame(watch)
    }
    frame = requestAnimationFrame(watch)
    return () => cancelAnimationFrame(frame)
  }, [open, pinned, align, width, shown])
  const wrap = clsx(block || fill ? 'block min-w-0' : 'flex flex-none', fill && 'h-full', className)
  if (!card) return <span className={wrap}>{children}</span>
  return (
    <span
      ref={trigger}
      className={wrap}
      aria-describedby={open ? id : undefined}
      onMouseEnter={() => show(PEEK_DELAY)}
      onMouseLeave={hide}
      onFocus={e => {
        if (!e.target.hasAttribute(BY_KEY)) show(0)
      }}
      onBlur={hide}
    >
      {children}
      {open &&
        createPortal(
          <motion.span
            ref={box}
            id={id}
            role="tooltip"
            data-peek
            initial={{ opacity: 0 }}
            animate={{ opacity: 1 }}
            transition={{ duration: 0.12 }}
            onMouseEnter={clear}
            onMouseLeave={hide}
            style={{ width: Math.min(width, window.innerWidth - 2 * PEEK_EDGE) }}
            className="fixed z-50 block rounded-xl border border-line bg-panel p-3 text-12 font-normal shadow-2xl shadow-black/30"
          >
            {card}
          </motion.span>,
          document.body,
        )}
    </span>
  )
}
