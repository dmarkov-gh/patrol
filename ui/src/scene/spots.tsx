import { cloneElement, createContext, isValidElement, useContext, type ReactNode } from 'react'
import clsx from 'clsx'
import { Check, type LucideIcon } from 'lucide-react'
import { AnimatePresence, motion, useReducedMotion, type TargetAndTransition, type Transition } from 'motion/react'

import { Critter, type Mood } from './critter'
import { usePair } from '../app/wide-link'
import { openSession, sessionPage } from '../crew/families'
import { listTip } from '../crew/tiles'
import { Peek } from '../ui/peek'

import type { SessionRow, Tone } from '../lib/types'

export type Say = { text: string; sub?: string; tone: Tone; icon?: LucideIcon; next?: () => void }

const SPOTS_MAX = 4
const CROWD = 4
export const LINES = 2

export type Face = { key: string; kind: string; name: string; tip: string; s?: SessionRow; mood?: Mood }

// A tap on a face brings its session's terminal forward, or opens its page when it has none.
export function Crowd({ faces, size = 26, max = CROWD }: { faces: Face[]; size?: number; max?: number }) {
  const { paired } = usePair()
  return (
    <>
      {faces.slice(0, max).map(f => (
        <button
          key={f.key}
          type="button"
          aria-disabled={!f.s || (f.s.call && !sessionPage(f.s)) || undefined}
          onClick={() => f.s && openSession(f.s, paired)}
          title={f.tip}
          aria-label={f.tip}
          className="flex-none cursor-pointer rounded-md focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none aria-disabled:cursor-default"
        >
          <Critter kind={f.kind} name={f.name} mood={f.mood ?? 'busy'} size={size} />
        </button>
      ))}
      {faces.length > max && (
        <span className="pb-0.5 text-[11.5px] text-mute" title={listTip(faces.slice(max).map(f => f.tip))}>
          +{faces.length - max}
        </span>
      )}
    </>
  )
}

type LineRow = {
  key: string
  text: string
  go: boolean
  tip?: string
  icon?: LucideIcon
  pulse?: boolean
  fail?: boolean
  // A finished row: a green done mark in place of the lane, fading out over `total` s with `left` s to go.
  done?: boolean
  fade?: { left: number; total: number }
}

const LINE_H = 16

function Line({ r, icon }: { r: LineRow; icon: LucideIcon }) {
  const calm = useReducedMotion()
  const start = r.fade ? r.fade.left / r.fade.total : 1
  return (
    <motion.span
      className="flex min-w-0 items-center gap-1.5"
      title={r.tip ?? r.text}
      initial={{ opacity: start }}
      animate={{ opacity: r.fade && !calm ? 0 : start }}
      transition={{ duration: r.fade && !calm ? r.fade.left : 0, ease: 'linear' }}
    >
      <span className={clsx('min-w-0 truncate font-mono text-[11px]', r.fail && 'text-fail')}>{r.text}</span>
      {r.done ? (
        <span className="flex h-4 min-w-10 flex-1 items-center justify-end">
          <Check className="size-4 text-done" />
        </span>
      ) : (
        <Lane go={r.go} icon={r.icon ?? icon} pulse={r.pulse} />
      )}
    </motion.span>
  )
}

// At most LINES rows off the grid; in a cell as many as it holds, at least one.
export function Lines({ rows, icon }: { rows: LineRow[]; icon: LucideIcon }) {
  const room = useSpotRoom(LINE_H)
  return (
    <span className="flex min-w-0 flex-1 flex-col gap-1">
      {rows.slice(0, room === undefined ? LINES : Math.max(1, room)).map(r => (
        <Line key={r.key} r={r} icon={icon} />
      ))}
    </span>
  )
}

export type Flash = { key: number; tone: 'fail' | 'accent' }

// A ring that fades once per `flash.key`: an event that concerns the element, in place for reduced motion too.
function FlashRing({ flash }: { flash?: Flash }) {
  if (!flash) return null
  return (
    <motion.span
      key={flash.key}
      aria-hidden
      initial={{ opacity: 1 }}
      animate={{ opacity: 0 }}
      transition={{ duration: 0.7 }}
      className={clsx(
        'pointer-events-none absolute -inset-px rounded-lg border-2',
        flash.tone === 'fail' ? 'border-fail' : 'border-accent',
      )}
    />
  )
}

// The grid cell a spot stands in: it fills the cell, and a one-row cell shows the head line only.
export const SpotCell = createContext<{ rows: number; cols: number } | undefined>(undefined)

const GAP = 6
const PAD_Y = 12
const PAD_X = 16
const HEAD = 16 + 4

// How many lines `line` px tall, `gap` apart, fit below the head line of a spot `rows` units tall.
export function roomOf(rows: number, line: number, gap = 4) {
  const free = rows * UNIT_H + (rows - 1) * GAP - PAD_Y - HEAD + gap
  return Math.max(0, Math.floor(free / (line + gap)))
}

// The alone size that holds `lines` lines of `line` px: max while they are `base` or fewer, else the fewest rows of
// the static alone that hold them.
export function aloneFit(fit: SpotFit, lines: number, line: number, base: number, gap?: number): SpotFit {
  const { alone } = fit
  if (!alone) return fit
  if (lines <= base) return { ...fit, alone: fit.max }
  let rows = alone[1]
  for (let r = fit.max[1]; r <= alone[1]; r++)
    if (roomOf(r, line, gap) >= lines) {
      rows = r
      break
    }
  return { ...fit, alone: [alone[0], rows] }
}

// How many items `item` px wide, 6px apart, fit across a spot `cols` units wide.
export function perRowOf(cols: number, item: number) {
  return Math.floor((cols * UNIT_W + (cols - 1) * GAP - PAD_X + GAP) / (item + GAP))
}

export function useSpotRoom(line: number, gap = 4): number | undefined {
  const cell = useContext(SpotCell)
  return cell && roomOf(cell.rows, line, gap)
}

// One live process on a hero's scene: its label, what it does, and the critters or props doing it.
export function Spot({
  icon: Icon,
  label,
  text,
  wide,
  flash,
  anchor,
  role,
  'aria-label': ariaLabel,
  children,
}: {
  icon: LucideIcon
  label: string
  text?: string
  wide?: boolean
  flash?: Flash
  // Names the spot for the hero's signals, which start and end at it.
  anchor?: string
  role?: string
  'aria-label'?: string
  children: ReactNode
}) {
  const cell = useContext(SpotCell)
  return (
    <motion.div
      layout="position"
      initial={{ opacity: 0, scale: 0.9 }}
      animate={{ opacity: 1, scale: 1 }}
      exit={{ opacity: 0, scale: 0.9, transition: { duration: 0.15 } }}
      data-testid="spot"
      data-anchor={anchor}
      role={role}
      aria-label={ariaLabel}
      className={clsx(
        'relative flex min-w-0 flex-col gap-1 rounded-lg bg-raised/70 px-2 py-1.5',
        cell ? 'h-full min-h-0' : wide && 'col-span-full',
      )}
    >
      <span className="flex min-w-0 items-center gap-1.5 text-[11.5px] leading-[16px] text-mute">
        <Icon className="size-3.5 flex-none" />
        <span className={cell ? 'truncate' : 'flex-none'}>{label}</span>
        {text && (
          <span className="truncate" title={text}>
            · {text}
          </span>
        )}
      </span>
      {cell?.rows !== 1 && (
        <div className={clsx('flex min-h-[30px] min-w-0 items-end gap-1.5', cell && 'flex-1')}>{children}</div>
      )}
      <FlashRing flash={flash} />
    </motion.div>
  )
}

// A parcel on its way from patrol to the target, or waiting at patrol's end while queued.
export function Lane({
  go,
  icon: Icon,
  back,
  pulse,
}: {
  go: boolean
  icon: LucideIcon
  back?: boolean
  pulse?: boolean
}) {
  const calm = useReducedMotion()
  const [from, to] = back ? ['100%', '0%'] : ['0%', '100%']
  let animate: TargetAndTransition = { left: go ? to : from }
  let transition: Transition = { duration: 0 }
  if (go && !calm && pulse) {
    animate = { left: to, opacity: [1, 0.35, 1] }
    transition = { left: { duration: 0 }, opacity: { duration: 1.2, repeat: Infinity, ease: 'easeInOut' } }
  } else if (go && !calm) {
    animate = { left: [from, to] }
    transition = { duration: 1.4, repeat: Infinity, repeatDelay: 0.3, ease: 'easeInOut' }
  }
  return (
    <span className="relative h-4 min-w-10 flex-1">
      <span className="absolute inset-x-1 top-1/2 border-t border-dashed border-line" />
      <motion.span
        className={clsx('absolute top-0 -ml-2', go ? 'text-work' : 'text-faint')}
        initial={{ left: pulse ? to : from }}
        animate={animate}
        transition={transition}
      >
        <Icon className="size-4" />
      </motion.span>
    </span>
  )
}

// What a mascot says while its scene has nothing running; with `next` the bubble is a button that calls it.
export function SayLine({ say }: { say: Say }) {
  const Icon = say.icon
  const Bubble = say.next ? motion.button : motion.div
  return (
    <Bubble
      key={say.text}
      type={say.next ? 'button' : undefined}
      onClick={say.next}
      initial={{ opacity: 0, y: 4 }}
      animate={{ opacity: 1, y: 0 }}
      className={clsx(
        'flex w-fit max-w-full min-w-0 items-center gap-2 rounded-xl border px-3 py-1.5',
        say.tone === 'idle' ? 'border-dashed border-line' : 'border-line bg-raised',
        say.next &&
          'cursor-pointer text-left focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none',
      )}
    >
      {Icon && <Icon className="size-4 flex-none text-mute" />}
      <span className="flex min-w-0 flex-col">
        <span title={say.text} className={clsx('line-clamp-2 text-[14px] font-medium', 't-' + say.tone, 'tone')}>
          {say.text}
        </span>
        {say.sub && (
          <span title={say.sub} className="line-clamp-2 text-[12px] text-mute">
            {say.sub}
          </span>
        )}
      </span>
    </Bubble>
  )
}

const GRID_COLS = 4
const GRID_ROWS = 4
const UNIT_W = 74
const UNIT_H = 30
// Icon-only chips: eight across the stage edge to edge; fewer keep that width from the left, so a new one never moves the rest.
const CHIPS_MAX_ICONS = 8
const ICON_CHIP = `calc((100% - ${(CHIPS_MAX_ICONS - 1) * 6}px) / ${CHIPS_MAX_ICONS})`

type Size = [cols: number, rows: number]

// A spot's size range on the stage grid, in units, and its weight: a heavier spot stands higher.
// `alone`: the size it grows to with the stage to itself, where more room shows more.
export type SpotFit = { min: Size; max: Size; weight: number; alone?: Size }

type Placed<K> = { key: K; col: number; row: number; cols: number; rows: number }

// First fit, row-major, on the 4×4 matrix; undefined when one does not fit.
function pack<K>(items: { key: K; size: Size }[]): Placed<K>[] | undefined {
  const used = Array.from({ length: GRID_ROWS }, () => Array<boolean>(GRID_COLS).fill(false))
  const free = (col: number, row: number, [cols, rows]: Size) => {
    if (col + cols > GRID_COLS || row + rows > GRID_ROWS) return false
    for (let r = row; r < row + rows; r++) for (let c = col; c < col + cols; c++) if (used[r][c]) return false
    return true
  }
  const out: Placed<K>[] = []
  for (const { key, size } of items) {
    let at: [number, number] | undefined
    for (let row = 0; row < GRID_ROWS && !at; row++)
      for (let col = 0; col < GRID_COLS && !at; col++) if (free(col, row, size)) at = [col, row]
    if (!at) return undefined
    const [col, row] = at
    for (let r = row; r < row + size[1]; r++) for (let c = col; c < col + size[0]; c++) used[r][c] = true
    out.push({ key, col, row, cols: size[0], rows: size[1] })
  }
  return out
}

// Heavier spots first, each at its max; while one does not fit the lightest not yet at min shrinks (the heaviest last),
// then the lightest leaves for the mini strip and the rest are placed afresh.
export function gridLayout<K>(items: { key: K; fit: SpotFit }[]): { placed: Placed<K>[]; mini: K[] } {
  let rest = [...items].sort((a, b) => b.fit.weight - a.fit.weight)
  const mini: K[] = []
  for (;;) {
    const small = new Set<number>()
    for (;;) {
      const placed = pack(rest.map((it, i) => ({ key: it.key, size: small.has(i) ? it.fit.min : it.fit.max })))
      if (placed) return { placed, mini }
      let lightest = -1
      for (let i = rest.length - 1; i >= 0 && lightest < 0; i--) {
        const { min, max } = rest[i].fit
        if (!small.has(i) && (min[0] !== max[0] || min[1] !== max[1]) && (i > 0 || rest.length === 1)) lightest = i
      }
      if (lightest < 0) break
      small.add(lightest)
    }
    const gone = rest[rest.length - 1]
    mini.unshift(gone.key)
    rest = rest.slice(0, -1)
  }
}

// Each spot grows rightwards over the cells free in all its rows, up to the grid's edge.
function widen<K>(placed: Placed<K>[]): Placed<K>[] {
  const used = Array.from({ length: GRID_ROWS }, () => Array<boolean>(GRID_COLS).fill(false))
  for (const p of placed)
    for (let r = p.row; r < p.row + p.rows; r++) for (let c = p.col; c < p.col + p.cols; c++) used[r][c] = true
  return placed.map(p => {
    let cols = p.cols
    const free = (c: number) => {
      for (let r = p.row; r < p.row + p.rows; r++) if (used[r][c]) return false
      return true
    }
    while (p.col + cols < GRID_COLS && free(p.col + cols)) {
      for (let r = p.row; r < p.row + p.rows; r++) used[r][p.col + cols] = true
      cols++
    }
    return { ...p, cols }
  })
}

export type GridSpot = {
  key: string
  fit: SpotFit
  icon: LucideIcon
  label: string
  node: ReactNode
  // Running now: its mini chip's icon pulses.
  busy?: boolean
}

const CHIP =
  'flex h-8 w-full flex-none items-center justify-center rounded-lg bg-raised/70 text-mute outline-none focus-visible:ring-2 focus-visible:ring-accent'

// A spot's full size, in units: what it shows with room to spare.
const fullOf = (s: GridSpot): Size => s.fit.alone ?? s.fit.max

// The spot drawn at its full size: the facts a smaller cell or a mini chip no longer shows.
export function FullSpot({ spot }: { spot: GridSpot }) {
  const [cols, rows] = fullOf(spot)
  return (
    <div
      data-testid="spot-card"
      className="min-w-0 overflow-hidden"
      style={{ maxWidth: '100%', width: cols * UNIT_W + (cols - 1) * GAP, height: rows * UNIT_H + (rows - 1) * GAP }}
    >
      <SpotCell.Provider value={{ rows, cols }}>{spot.node}</SpotCell.Provider>
    </div>
  )
}

// The spots that left the grid: an icon each, laid from the left, each with its full size in a hover card.
export function MiniStrip({ chips }: { chips: GridSpot[] }) {
  const over = chips.length > CHIPS_MAX_ICONS
  const shown = over ? chips.slice(0, CHIPS_MAX_ICONS - 1) : chips
  const hidden = chips.slice(CHIPS_MAX_ICONS - 1)
  return (
    <div
      className="grid w-full min-w-0 justify-start gap-1.5"
      style={{ gridTemplateColumns: `repeat(${shown.length + (over ? 1 : 0)}, ${ICON_CHIP})` }}
    >
      {shown.map(c => (
        <Peek key={c.key} fill card={<FullSpot spot={c} />}>
          <span data-testid="mini-chip" role="button" tabIndex={0} aria-label={c.label} className={CHIP}>
            <c.icon className={clsx('size-4', c.busy && 'animate-pulse text-work')} />
          </span>
        </Peek>
      ))}
      {over && (
        <Peek
          fill
          card={
            <span className="flex flex-col gap-1.5">
              {hidden.map(c => (
                <FullSpot key={c.key} spot={c} />
              ))}
            </span>
          }
        >
          <span
            data-testid="mini-chip"
            role="button"
            tabIndex={0}
            aria-label={listTip(hidden.map(c => c.label))}
            className={clsx(CHIP, 'text-[11.5px]')}
          >
            +{hidden.length}
          </span>
        </Peek>
      )}
    </div>
  )
}

// The Patrol stage: spots on a 4×4 grid of 74×30 units by weight; what does not fit stands in the mini strip below.
export function GridSpots({ spots, say }: { spots: (GridSpot | false | undefined)[]; say?: Say }) {
  const live = spots.filter((s): s is GridSpot => !!s)
  const laid = live.length ? gridLayout(live.map(s => ({ key: s.key, fit: s.fit }))) : undefined
  if (!laid)
    return say ? (
      <div className="flex min-w-0 items-center justify-center">
        <SayLine say={say} />
      </div>
    ) : null
  const { mini } = laid
  const alone = laid.placed.length === 1 && !mini.length ? live[0].fit.alone : undefined
  const placed = widen(alone ? [{ ...laid.placed[0], col: 0, row: 0, cols: alone[0], rows: alone[1] }] : laid.placed)
  const by = new Map(live.map(s => [s.key, s]))
  const rows = Math.max(...placed.map(p => p.row + p.rows))
  return (
    <div className="flex max-h-full min-w-0 flex-col items-center gap-1.5">
      <div
        className="grid max-w-full min-w-0 gap-1.5"
        style={{
          gridTemplateColumns: `repeat(${GRID_COLS}, minmax(0, ${UNIT_W}px))`,
          gridTemplateRows: `repeat(${rows}, ${UNIT_H}px)`,
        }}
      >
        <AnimatePresence mode="popLayout">
          {placed.map(p => {
            const s = by.get(p.key)
            const [fullCols, fullRows] = s ? fullOf(s) : [p.cols, p.rows]
            const shrunk = p.cols < fullCols || p.rows < fullRows
            return (
              <div
                key={p.key}
                className="min-h-0 min-w-0"
                style={{ gridColumn: `${p.col + 1} / span ${p.cols}`, gridRow: `${p.row + 1} / span ${p.rows}` }}
              >
                <Peek fill card={s && shrunk ? <FullSpot spot={s} /> : undefined}>
                  <SpotCell.Provider value={{ rows: p.rows, cols: p.cols }}>{s?.node}</SpotCell.Provider>
                </Peek>
              </div>
            )
          })}
        </AnimatePresence>
      </div>
      {mini.length > 0 && <MiniStrip chips={mini.flatMap(k => by.get(k) ?? [])} />}
    </div>
  )
}

const isWide = (n: ReactNode) => isValidElement<{ wide?: boolean }>(n) && !!n.props.wide

// At most four spots on two columns, wide ones counting two and outlasting the rest; an unpaired narrow one takes its row.
export function Spots({ spots, say }: { spots: (ReactNode | false | undefined)[]; say?: Say }) {
  const live = spots.filter(Boolean)
  const wide = live.filter(isWide)
  const kept = new Set([...wide, ...live.filter(n => !isWide(n))].slice(0, wide.length ? SPOTS_MAX - 1 : SPOTS_MAX))
  const shown = live.filter(n => kept.has(n))
  if (!shown.length)
    return say ? (
      <div className="flex min-w-0 items-center justify-center">
        <SayLine say={say} />
      </div>
    ) : null
  const narrow = shown.filter(n => !isWide(n))
  const lone = narrow.length % 2 === 1 ? narrow[narrow.length - 1] : undefined
  return (
    <div className="grid max-h-full min-w-0 grid-flow-row-dense grid-cols-2 content-center gap-1.5">
      <AnimatePresence mode="popLayout">
        {shown.map(n => (n === lone && isValidElement<{ wide?: boolean }>(n) ? cloneElement(n, { wide: true }) : n))}
      </AnimatePresence>
    </div>
  )
}
