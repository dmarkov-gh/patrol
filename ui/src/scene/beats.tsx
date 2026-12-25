import clsx from 'clsx'
import { AnimatePresence, motion, useReducedMotion } from 'motion/react'
import { useEffect, useEffectEvent, useRef, useState, type RefObject } from 'react'

import type { Flash, HeroBeat } from '../app/nav-marks'
import type { Tone } from '../lib/types'

// Up to this many slots draw as sockets; more fall back to the `N/M slots` words.
export const SOCKETS_MAX = 4
// How long a new your-move row keeps the critter turned to it.
export const POINT_MS = 1600

const LAND_MS = 800
const DONE_MS = 1250

// `note` names what an item outside the slots does.
export type SlotItem = { id: string; tone: Tone; items: number[]; note?: string }

type Pt = { x: number; y: number }
type Dot = {
  key: number
  from: Pt
  to: Pt
  tone: 'done' | 'fail' | 'work'
  // What the dot does where it lands: pose the critter or light the background.
  then?: { pose: Flash } | { back: Flash }
}

// Each id keeps its socket while it stays; a new id takes a free one, so a freed socket moves no other item.
function place(prev: (string | null)[], want: string[], cap: number): (string | null)[] {
  const next = Array.from({ length: cap }, (_, i) => (prev[i] && want.includes(prev[i]) ? prev[i] : null))
  for (const id of want) if (!next.includes(id)) next[next.indexOf(null)] = id
  return next
}

// One socket per slot holder, filled in the item's tone; `items` are the holders only.
// `noun` names what fills a socket; the label lists each item's note.
export function Sockets({
  items,
  slots,
  still,
  noun = 'slots',
}: {
  items: SlotItem[]
  slots: number
  still?: boolean
  noun?: string
}) {
  const calm = !!useReducedMotion() || !!still
  const notes = items.filter(it => it.note).map(it => `${it.id} ${it.note}`)
  const label = `${items.length}/${slots} ${noun}` + (notes.length ? ': ' + notes.join(', ') : '')
  const held = items.slice(0, slots)
  const [at, setAt] = useState<(string | null)[]>([])
  const placed = place(
    at,
    held.map(it => it.id),
    slots,
  )
  if (placed.join() !== at.join()) setAt(placed)
  if (slots > SOCKETS_MAX)
    return (
      <span data-slots title={label} className="text-mute">
        {label}
      </span>
    )
  return (
    <span
      role="img"
      aria-label={label}
      title={label}
      data-slots
      data-testid="slot-sockets"
      className="inline-flex items-center gap-1 align-middle"
    >
      {Array.from({ length: slots }, (_, i) => {
        const it = held.find(x => x.id === placed[i])
        return (
          <span key={i} className="relative size-2.5 rounded-full border border-line bg-bg/60">
            <AnimatePresence initial={false}>
              {it && (
                <motion.span
                  key={it.id}
                  data-slot={it.id}
                  data-items={it.items.join(' ')}
                  className={clsx('t-' + it.tone, 'tone absolute inset-px rounded-full bg-[var(--t)]')}
                  style={it.tone === 'you' || it.tone === 'fail' ? { boxShadow: '0 0 6px 1px var(--t)' } : undefined}
                  initial={calm ? false : { y: -10, opacity: 0, scale: 0.6 }}
                  animate={{ y: 0, opacity: 1, scale: 1 }}
                  exit={{ opacity: 0, transition: { duration: 0 } }}
                  transition={calm ? { duration: 0 } : { type: 'spring', stiffness: 420, damping: 14 }}
                />
              )}
            </AnimatePresence>
          </span>
        )
      })}
    </span>
  )
}

const centre = (r: DOMRect, box: DOMRect): Pt => ({
  x: r.left + r.width / 2 - box.left,
  y: r.top + r.height / 2 - box.top,
})

const homeOf = (el: HTMLElement, box: DOMRect) => {
  const h = el.querySelector<HTMLElement>('[data-home]')
  return h && centre(h.getBoundingClientRect(), box)
}

function BackFlash({ tone }: { tone: 'done' | 'fail' }) {
  return (
    <motion.span
      aria-hidden
      className={clsx('t-' + tone, 'tone absolute inset-0')}
      style={{ background: 'radial-gradient(ellipse at 20% 40%, var(--t), transparent 70%)' }}
      initial={{ opacity: 0 }}
      animate={{ opacity: [0, 0.22, 0] }}
      transition={{ duration: 0.9, ease: 'easeOut' }}
    />
  )
}

// A dot on an arc between two points of the hero, with a ring where it lands.
function SignalDot({ d, land, done }: { d: Dot; land: () => void; done: () => void }) {
  const onLand = useEffectEvent(land)
  const onDone = useEffectEvent(done)
  useEffect(() => {
    const a = setTimeout(onLand, LAND_MS)
    const b = setTimeout(onDone, DONE_MS)
    return () => {
      clearTimeout(a)
      clearTimeout(b)
    }
  }, [])
  const tone = 't-' + d.tone
  return (
    <>
      <motion.span
        aria-hidden
        data-signal={d.tone}
        className={clsx(tone, 'tone absolute top-0 left-0 -mt-1 -ml-1 size-2 rounded-full bg-[var(--t)]')}
        style={{ boxShadow: '0 0 10px 3px var(--t)' }}
        initial={{ x: d.from.x, y: d.from.y, opacity: 0, scale: 0.4 }}
        animate={{
          x: [d.from.x, (d.from.x + d.to.x) / 2, d.to.x],
          y: [d.from.y, Math.min(d.from.y, d.to.y) - 30, d.to.y],
          opacity: [0, 1, 1, 0],
          scale: [0.4, 1, 0.7],
        }}
        transition={{ duration: LAND_MS / 1000, ease: 'easeInOut' }}
      />
      <motion.span
        aria-hidden
        className={clsx(tone, 'tone absolute rounded-full border-2 border-[var(--t)]')}
        style={{ left: d.to.x - 20, top: d.to.y - 20, width: 40, height: 40 }}
        initial={{ opacity: 0, scale: 0.4 }}
        animate={{ opacity: [0, 0.9, 0], scale: [0.4, 1.3] }}
        transition={{ duration: 0.5, delay: 0.72 }}
      />
    </>
  )
}

// The signals over a hero: a dot per beat from its `data-anchor` spot or `data-slot` socket to the `data-home` critter,
// and one from the critter to a spot that appears. Spot rects are kept, so one that left with its run still starts a dot.
export function Signals({
  beats,
  root,
  onPose,
  still,
}: {
  beats: HeroBeat[]
  root: RefObject<HTMLElement | null>
  onPose: (kind: Flash) => void
  still?: boolean
}) {
  const calm = !!useReducedMotion() || !!still
  const [dots, setDots] = useState<Dot[]>([])
  const [back, setBack] = useState<{ k: number; tone: 'done' | 'fail' }>()
  const spots = useRef(new Map<string, Pt>())
  const known = useRef<Set<string> | null>(null)
  const handled = useRef(new Set<number>())
  const n = useRef(0)

  const send = useEffectEvent((from: Pt, to: Pt, tone: Dot['tone'], then?: Dot['then']) => {
    n.current += 1
    const key = n.current
    setDots(xs => [...xs, { key, from, to, tone, then }])
  })

  const scan = useEffectEvent(() => {
    const el = root.current
    if (!el) return
    const box = el.getBoundingClientRect()
    const now = new Set<string>()
    el.querySelectorAll<HTMLElement>('[data-anchor]').forEach(a => {
      const name = a.dataset.anchor ?? ''
      now.add(name)
      spots.current.set(name, centre(a.getBoundingClientRect(), box))
    })
    const prev = known.current
    known.current = calm ? null : now
    if (!prev || calm) return
    const from = homeOf(el, box)
    for (const name of now) {
      const to = spots.current.get(name)
      if (!prev.has(name) && from && to) send(from, to, 'work')
    }
  })

  useEffect(() => {
    const el = root.current
    if (!el) return
    scan()
    const observer = new MutationObserver(() => scan())
    observer.observe(el, { childList: true, subtree: true, attributes: true, attributeFilter: ['data-anchor'] })
    return () => observer.disconnect()
  }, [root])

  useEffect(() => {
    const el = root.current
    for (const b of beats) {
      if (handled.current.has(b.key)) continue
      handled.current.add(b.key)
      if (calm || !el) continue
      const box = el.getBoundingClientRect()
      const to = homeOf(el, box)
      const tone = b.kind === 'ok' ? 'done' : 'fail'
      if (b.run) {
        const from = spots.current.get('run')
        if (from && to) send(from, to, tone, { pose: b.kind })
        else onPose(b.kind)
        continue
      }
      const socket =
        el.querySelector<HTMLElement>(`[data-slot][data-items~="${b.item}"]`) ??
        el.querySelector<HTMLElement>('[data-slots]')
      if (socket && to) send(centre(socket.getBoundingClientRect(), box), to, tone, { back: b.kind })
    }
  }, [beats, calm, root, onPose])

  if (calm) return null
  return (
    <div aria-hidden data-testid="signals" className="pointer-events-none absolute inset-0 z-10">
      {back && <BackFlash key={back.k} tone={back.tone} />}
      {dots.map(d => (
        <SignalDot
          key={d.key}
          d={d}
          land={() => {
            if (d.then && 'pose' in d.then) onPose(d.then.pose)
            else if (d.then) setBack({ k: d.key, tone: d.then.back === 'ok' ? 'done' : 'fail' })
          }}
          done={() => setDots(xs => xs.filter(x => x.key !== d.key))}
        />
      ))}
    </div>
  )
}

// True for POINT_MS once a `data-ask` row the last render lacked appears under `root`; the first render's rows and
// reduced motion turn nothing.
export function useAskTurn(root: RefObject<HTMLElement | null>, still?: boolean): boolean {
  const calm = !!useReducedMotion() || !!still
  const [turn, setTurn] = useState<object>()

  useEffect(() => {
    const el = root.current
    if (!el || calm) return
    const rows = () => new Set(Array.from(el.querySelectorAll('[data-ask]'), a => a.getAttribute('data-ask') ?? ''))
    let known = rows()
    const watch = new MutationObserver(() => {
      const now = rows()
      if ([...now].some(k => !known.has(k))) setTurn({})
      known = now
    })
    watch.observe(el, { childList: true, subtree: true, attributes: true, attributeFilter: ['data-ask'] })
    return () => watch.disconnect()
  }, [root, calm])

  useEffect(() => {
    if (!turn) return
    const t = setTimeout(() => setTurn(undefined), POINT_MS)
    return () => clearTimeout(t)
  }, [turn])

  return !!turn && !calm
}
