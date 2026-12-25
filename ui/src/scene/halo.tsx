import { useEffect, useRef, useState } from 'react'
import clsx from 'clsx'
import { useReducedMotion } from 'motion/react'

import { useBefore } from '../lib/before'
import { useSceneLive } from './depth'

import type { Tone } from '../lib/types'

type Light = { color: string; mix: number; motion?: string }

const GLOW: Partial<Record<Tone, Light>> = {
  work: { color: 'var(--work)', mix: 26, motion: 'hero-glow-breathe' },
  you: { color: 'var(--you)', mix: 28, motion: 'hero-glow-pulse' },
  fail: { color: 'var(--fail)', mix: 22, motion: 'hero-glow-flicker' },
  done: { color: 'var(--accent)', mix: 16 },
  idle: { color: 'var(--accent)', mix: 9 },
}

const FALLBACK: Light = { color: 'var(--accent)', mix: 22 }

const BOX = 'pointer-events-none absolute top-[-23px] left-[-58px] size-56'
// Under the big critter of a Bridge scene that stands left.
const BOX_LEFT = 'pointer-events-none absolute top-5 -left-8 size-56'
// Inside the box of a low Bridge scene, under its big critter.
const BOX_SCENE = 'pointer-events-none absolute -top-3 -left-14 size-56'
const SIZE = 224
const MOVING: Tone[] = ['work', 'you', 'fail']
const TAU = Math.PI * 2

// The light under the critter as the sketch drew it: a CSS gradient moved by keyframes.
function OldGlow({ tone, box }: { tone: Tone; box: string }) {
  const g = GLOW[tone] ?? FALLBACK
  return (
    <div
      data-testid="hero-glow"
      data-tone={tone}
      className={clsx(box, 'rounded-full transition-[background] duration-500', g.motion)}
      style={{
        background: `radial-gradient(closest-side, color-mix(in srgb, ${g.color} ${g.mix}%, transparent), transparent)`,
      }}
    />
  )
}

// Paints the halo as an alpha mask, then tints it with `color`. `t` in seconds; the still tones ignore it.
function drawHalo(ctx: CanvasRenderingContext2D, size: number, tone: Tone, t: number, color: string) {
  const a = (GLOW[tone] ?? FALLBACK).mix / 100
  const c = size / 2
  let k = 1
  let jx = 0
  let burst = 0
  if (tone === 'work') k = 1 + 0.12 * Math.sin(t * 1.3) + 0.08 * Math.sin(t * 3.1 + 1)
  if (tone === 'you') k = 0.82 + 0.18 * Math.sin((t * TAU) / 1.6)
  if (tone === 'fail') {
    burst = Math.max(0, Math.sin(t * 1.9) * Math.sin(t * 0.7 + 1)) ** 2
    jx = burst * 5 * Math.sin(t * 43)
    k = 1 - 0.1 * burst
  }
  ctx.globalCompositeOperation = 'source-over'
  ctx.clearRect(0, 0, size, size)
  const g = ctx.createRadialGradient(c + jx, c, 0, c + jx, c, c)
  g.addColorStop(0, `rgba(0, 0, 0, ${a * k})`)
  g.addColorStop(0.5, `rgba(0, 0, 0, ${a * k * 0.4})`)
  g.addColorStop(1, 'rgba(0, 0, 0, 0)')
  ctx.fillStyle = g
  ctx.fillRect(0, 0, size, size)
  if (tone === 'work') {
    for (let i = 0; i < 3; i++) {
      const ang = t * 0.4 * (i + 1) + i * 2.1
      const x = c + Math.cos(ang) * size * 0.14
      const y = c + Math.sin(ang) * size * 0.14
      const r = size * 0.3
      const b = ctx.createRadialGradient(x, y, 0, x, y, r)
      b.addColorStop(0, `rgba(0, 0, 0, ${a * 0.35 * (0.5 + 0.5 * Math.sin(t * 1.7 + i * 1.9))})`)
      b.addColorStop(1, 'rgba(0, 0, 0, 0)')
      ctx.fillStyle = b
      ctx.fillRect(0, 0, size, size)
    }
  }
  if (tone === 'fail') {
    ctx.globalCompositeOperation = 'destination-out'
    for (let y = 0; y < size; y += 4) {
      const s = (0.12 + 0.5 * burst) * (0.5 + 0.5 * Math.sin(y * 0.9 + t * 18))
      ctx.fillStyle = `rgba(0, 0, 0, ${s})`
      ctx.fillRect(0, y, size, 2)
    }
  }
  ctx.globalCompositeOperation = 'source-in'
  ctx.fillStyle = color
  ctx.fillRect(0, 0, size, size)
  ctx.globalCompositeOperation = 'source-over'
}

function Canvas({ tone, box }: { tone: Tone; box: string }) {
  const ref = useRef<HTMLCanvasElement>(null)
  const live = useSceneLive(ref)
  const calm = useReducedMotion()
  const [theme, setTheme] = useState(0)
  const dpr = (typeof window !== 'undefined' && window.devicePixelRatio) || 1
  useEffect(() => {
    if (typeof MutationObserver === 'undefined') return
    const mo = new MutationObserver(() => setTheme(n => n + 1))
    mo.observe(document.documentElement, { attributes: true, attributeFilter: ['class', 'data-theme', 'style'] })
    return () => mo.disconnect()
  }, [])
  useEffect(() => {
    const cv = ref.current
    const ctx = cv?.getContext('2d')
    if (!cv || !ctx) return
    const name = (GLOW[tone] ?? FALLBACK).color.slice(4, -1)
    const color = getComputedStyle(cv).getPropertyValue(name).trim() || 'currentColor'
    const paint = (t: number) => {
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
      drawHalo(ctx, SIZE, tone, t, color)
    }
    if (!MOVING.includes(tone) || calm || !live) {
      paint(0)
      return
    }
    let id = 0
    const loop = (now: number) => {
      paint(now / 1000)
      id = requestAnimationFrame(loop)
    }
    id = requestAnimationFrame(loop)
    return () => cancelAnimationFrame(id)
  }, [tone, calm, live, theme, dpr])
  return (
    <canvas
      ref={ref}
      data-testid="hero-glow"
      data-tone={tone}
      aria-hidden
      width={SIZE * dpr}
      height={SIZE * dpr}
      className={box}
    />
  )
}

// The light under the critter, in the state's tone: a soft canvas halo with noise; the kit's Current column keeps the CSS one.
export function Halo({ tone, place }: { tone: Tone; place?: 'left' | 'scene' }) {
  const box = place ? { left: BOX_LEFT, scene: BOX_SCENE }[place] : BOX
  return useBefore() ? <OldGlow tone={tone} box={box} /> : <Canvas tone={tone} box={box} />
}
