import clsx from 'clsx'
import { useReducedMotion } from 'motion/react'
import { useEffect, useRef, useState, type CSSProperties, type ReactNode } from 'react'

import { PoseTone } from './critter'

import type { Tone } from '../lib/types'

const LOOK = 1.5
const TILT = 4
const REACH = 240
const POKE_MS = 500
const BLINK_MS = 150

const REST: CSSProperties = Object.assign<CSSProperties, Record<string, string>>(
  {},
  { '--look-x': '0px', '--look-y': '0px', '--head-tilt': '0deg' },
)

// patrol's robot in its hero: eyes and head follow the pointer, it blinks every 3-6 s and breathes, a click makes it
// hop, the pose follows the tone. Tone idle sleeps (breathes and hops only); reduced motion stills it all.
export function LiveCritter({ tone, children }: { tone: Tone; children: ReactNode }) {
  const calm = !!useReducedMotion()
  const asleep = tone === 'idle'
  const ref = useRef<HTMLSpanElement>(null)
  const [blink, setBlink] = useState(false)
  const [poked, setPoked] = useState(false)

  useEffect(() => {
    const el = ref.current
    const hero = el?.closest<HTMLElement>('[data-hero]')
    if (calm || asleep || !el || !hero) return
    let frame = 0
    let at = { x: 0, y: 0 }
    const set = (x: number, y: number, tilt: number) => {
      el.style.setProperty('--look-x', `${x.toFixed(2)}px`)
      el.style.setProperty('--look-y', `${y.toFixed(2)}px`)
      el.style.setProperty('--head-tilt', `${tilt.toFixed(2)}deg`)
    }
    const move = (e: PointerEvent) => {
      at = { x: e.clientX, y: e.clientY }
      if (frame) return
      frame = requestAnimationFrame(() => {
        frame = 0
        const r = el.getBoundingClientRect()
        const dx = at.x - (r.left + r.width / 2)
        const dy = at.y - (r.top + r.height / 3)
        const far = Math.hypot(dx, dy)
        const k = Math.min(1, far / REACH) / (far || 1)
        set(dx * k * LOOK, dy * k * LOOK, dx * k * TILT)
      })
    }
    const leave = () => {
      cancelAnimationFrame(frame)
      frame = 0
      set(0, 0, 0)
    }
    hero.addEventListener('pointermove', move)
    hero.addEventListener('pointerleave', leave)
    return () => {
      hero.removeEventListener('pointermove', move)
      hero.removeEventListener('pointerleave', leave)
      leave()
    }
  }, [calm, asleep])

  useEffect(() => {
    if (calm || asleep) return
    let timer = 0
    const next = () => {
      timer = window.setTimeout(
        () => {
          setBlink(true)
          timer = window.setTimeout(() => {
            setBlink(false)
            next()
          }, BLINK_MS)
        },
        3000 + Math.random() * 3000,
      )
    }
    next()
    return () => {
      clearTimeout(timer)
      setBlink(false)
    }
  }, [calm, asleep])

  useEffect(() => {
    const el = ref.current
    if (calm || !el) return
    const poke = () => setPoked(true)
    el.addEventListener('click', poke)
    return () => el.removeEventListener('click', poke)
  }, [calm])

  useEffect(() => {
    if (!poked) return
    const t = window.setTimeout(() => setPoked(false), POKE_MS)
    return () => clearTimeout(t)
  }, [poked])

  return (
    <span ref={ref} data-pose={tone} className={clsx('critter-live', blink && 'blink', poked && 'poked')} style={REST}>
      <PoseTone.Provider value={tone}>{children}</PoseTone.Provider>
    </span>
  )
}
