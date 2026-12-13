import clsx from 'clsx'
import { useState, type JSX } from 'react'

const stroke = { strokeWidth: 1.5, strokeLinejoin: 'round', strokeLinecap: 'round' } as const

// The garage, lit inside: the mechanic is in there; light spills under the door, and a poke rolls the door up.
const Garage = ({ poked }: Poke) => {
  const door = poked ? 7 : 21
  return (
    <>
      <defs>
        <linearGradient id="garage-light" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="var(--you)" stopOpacity="0.15" />
          <stop offset="1" stopColor="var(--you)" stopOpacity="0.55" />
        </linearGradient>
        <radialGradient id="garage-spill" cx="0.5" cy="0" r="0.6">
          <stop offset="0" stopColor="var(--you)" stopOpacity="0.7" />
          <stop offset="1" stopColor="var(--you)" stopOpacity="0" />
        </radialGradient>
      </defs>
      <rect x="14" y="26" width="36" height="28" fill="url(#garage-light)" />
      <ellipse cx="32" cy="55" rx="24" ry="5" fill="url(#garage-spill)" />
      <path d="M6 54 V24 L32 8 L58 24 V54" fill="none" className="stroke-mute" {...stroke} />
      <rect x="14" y="26" width="36" height={door} rx="1" className="away-move fill-raised stroke-faint" {...stroke} />
      {!poked && <path d="M14 33 H50 M14 40 H50" className="stroke-faint" strokeWidth="1" />}
      <path d="M4 54 H60" className="stroke-faint" {...stroke} />
    </>
  )
}

const STICKER_TONES = ['you', 'work', 'done', 'claude', 'team']
const STICKERS_MAX = 20

// The n-th sticker's spot on the board, the same on every render: x, y, a tilt and a tone.
const sticker = (n: number) => {
  const r = (k: number) => ((n * 9301 + k * 49297) % 233280) / 233280
  return { x: 9 + r(1) * 36, y: 11 + r(2) * 22, tilt: r(3) * 30 - 15, tone: STICKER_TONES[n % STICKER_TONES.length] }
}

// A board with nothing pinned to it; each poke pins a sticker, the twenty-first sends them all falling.
const Board = ({ pokes, falling }: Poke) => {
  const count = Math.min(pokes, STICKERS_MAX)
  return (
    <>
      <rect x="6" y="8" width="52" height="34" rx="2.5" className="fill-raised stroke-mute" {...stroke} />
      <path d="M12 16 H28 M12 22 H22" className="stroke-faint" strokeWidth="1" strokeDasharray="2 3" />
      {Array.from({ length: count }, (_, n) => {
        const k = sticker(n)
        return (
          <g
            key={n}
            data-testid="sticker"
            className={falling ? 'away-fall' : 'away-pin'}
            style={falling ? { animationDelay: `${(n % 7) * 40}ms` } : undefined}
          >
            <rect
              x={k.x}
              y={k.y}
              width="10"
              height="9"
              rx="1"
              style={{ fill: `color-mix(in srgb, var(--${k.tone}) 70%, transparent)` }}
              transform={`rotate(${k.tilt} ${k.x + 5} ${k.y + 4.5})`}
            />
            <circle cx={k.x + 5} cy={k.y + 1} r="1" className="fill-fail" />
          </g>
        )
      })}
      <path d="M16 42 L11 54 M48 42 L53 54 M26 49 H38" className="stroke-faint" {...stroke} />
    </>
  )
}

// Away for coffee: a big steaming mug; a poke warms it, the coffee and steam turn amber.
const Mug = ({ poked }: Poke) => {
  const steam = (x: number, delay: string) => (
    <path
      key={x}
      className={poked ? 'away-steam away-puff stroke-[var(--you)]' : 'away-steam stroke-faint'}
      style={{ animationDelay: delay }}
      d={`M${x} 22 q-2.5 -3 0 -6 t0 -6`}
      fill="none"
      strokeWidth="1.6"
      strokeLinecap="round"
    />
  )
  return (
    <>
      {/* The handle sticks out right: the cup sits left of centre so the whole mug is centred. */}
      <g transform="translate(-4 0)">
        {steam(25, '0s')}
        {steam(32, '.6s')}
        {steam(39, '1.2s')}
        <path
          d="M18 26 H46 V46 a6 6 0 0 1 -6 6 H24 a6 6 0 0 1 -6 -6 Z"
          className="fill-raised stroke-mute"
          {...stroke}
        />
        <path d="M46 30 h3 a5.5 5.5 0 0 1 0 11 h-3" fill="none" className="stroke-mute" {...stroke} />
        <path
          d="M19.5 29.5 H44.5"
          className={clsx('bulb-glow', poked ? 'stroke-[var(--you)]' : 'stroke-faint')}
          strokeWidth={poked ? 2.5 : 1}
          strokeLinecap="round"
        />
        <path d="M14 55 H50" className="stroke-faint" {...stroke} />
      </g>
    </>
  )
}

// `poked` flips on each click; `pokes` counts them; `falling` while the board's stickers drop.
type Poke = { poked: boolean; pokes: number; falling: boolean }

const SCENES: Record<string, { name: string; draw: (p: Poke) => JSX.Element }> = {
  mechanic: { name: 'garage', draw: Garage },
  inspector: { name: 'board', draw: Board },
}

const MUG = { name: 'mug', draw: Mug }

// What an away hero's scene says, by the role's empty scene.
const AWAY_SAY: Record<string, { text: string; sub: string }> = {
  mechanic: { text: 'Tinkering in the garage', sub: 'back when something breaks' },
  inspector: { text: 'Pinning notes', sub: 'back when an MR comes in' },
  '': { text: 'Gone for coffee', sub: 'back when work comes' },
}
export const awaySay = (role: string) => AWAY_SAY[role in SCENES ? role : ''] ?? AWAY_SAY['']

// What a critter that stepped away leaves behind: its role's empty scene, else a mug; each click pokes it and calls onPoke.
export function AwayScene({ role, onPoke }: { role: string; onPoke?: () => void }) {
  const { name, draw: Scene } = SCENES[role] ?? MUG
  const say = awaySay(role)
  const [pokes, setPokes] = useState(0)
  const [falling, setFalling] = useState(false)
  const poke = () => {
    onPoke?.()
    if (falling) return
    if (name === 'board' && pokes >= STICKERS_MAX) {
      setFalling(true)
      window.setTimeout(() => {
        setFalling(false)
        setPokes(0)
      }, 1100)
      return
    }
    setPokes(p => p + 1)
  }
  return (
    <button
      type="button"
      onClick={poke}
      className="block cursor-pointer rounded-md focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none"
    >
      <svg
        viewBox="0 0 64 58"
        width="64"
        height="58"
        role="img"
        aria-label={`empty ${name}`}
        className="block overflow-visible"
      >
        <title>{`away · ${say.text.toLowerCase()} · ${say.sub}`}</title>
        <Scene poked={pokes % 2 === 1} pokes={pokes} falling={falling} />
      </svg>
    </button>
  )
}
