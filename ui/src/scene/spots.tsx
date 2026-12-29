import {
  cloneElement,
  createContext,
  isValidElement,
  useContext,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from 'react'
import clsx from 'clsx'
import { Check, LayoutGrid, type LucideIcon } from 'lucide-react'
import { AnimatePresence, motion, useReducedMotion, type TargetAndTransition, type Transition } from 'motion/react'

import { Critter, type Mood } from './critter'
import { HeroPanel } from './hero-panel'
import { rowCap, RowShare } from './row-share'
import { openSession, sessionPage } from '../crew/families'
import { listTip, rowMore } from '../crew/tiles'
import { useWindowWidth } from '../lib/panel'
import { Peek } from '../ui/peek'
import { plural } from '../ui/text'

import type { SessionRow, Tone } from '../lib/types'

export type Say = { text: string; sub?: string; tone: Tone; icon?: LucideIcon; next?: () => void }

const SPOTS_MAX = 4
const CROWD = 4
export const LINES = 2

export type Face = { key: string; kind: string; name: string; tip: string; s?: SessionRow; mood?: Mood }

// A tap on a face brings its session's terminal forward, or opens its page when it has none.
export function Crowd({ faces, size = 26, max = CROWD }: { faces: Face[]; size?: number; max?: number }) {
  return (
    <>
      {faces.slice(0, max).map(f => (
        <button
          key={f.key}
          type="button"
          data-face
          aria-disabled={!f.s || (f.s.call && !sessionPage(f.s)) || undefined}
          onClick={() => f.s && openSession(f.s)}
          title={f.tip}
          aria-label={f.tip}
          className="flex-none cursor-pointer rounded-md focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none aria-disabled:cursor-default"
        >
          <Critter kind={f.kind} name={f.name} mood={f.mood ?? 'busy'} size={size} />
        </button>
      ))}
      {faces.length > max && (
        <span className="pb-0.5 text-meta text-mute" title={listTip(faces.slice(max).map(f => f.tip))}>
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
      <span className={clsx('min-w-0 truncate font-mono text-time', r.fail && 'text-fail')}>{r.text}</span>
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

// Set by a Bridge hero: the scene stands taller and its critter larger; `low` under the header in the hero's band, `row`
// in the folded hero, where the spots are chips.
export const BigScene = createContext<false | 'tall' | 'low' | 'row'>(false)

// Set by a folded hero: takes what opens the panel of its spots, undefined while it has none.
export const SpotsOpener = createContext<((open?: () => void) => void) | undefined>(undefined)

// The grid cell a spot stands in: it fills the cell, and a one-row cell shows the head line only. `full`: a card or the
// panel, where its label is never cut.
export const SpotCell = createContext<{ rows: number; cols: number; full?: boolean } | undefined>(undefined)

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
  href,
  slim,
  head,
  tip,
  tone,
  children,
}: {
  icon: LucideIcon
  label: string
  text?: string
  // Stands for `label` and `text` in the head line, cut, with `tip` as its whole text.
  head?: ReactNode
  tip?: string
  tone?: 'fail'
  wide?: boolean
  flash?: Flash
  // Names the spot for the hero's signals, which start and end at it.
  anchor?: string
  role?: string
  'aria-label'?: string
  // Where the head line leads.
  href?: string
  // A narrow spot drops `text`.
  slim?: boolean
  children: ReactNode
}) {
  const cell = useContext(SpotCell)
  const calm = useReducedMotion()
  const out = calm ? { opacity: 0 } : { opacity: 0, scale: 0.9 }
  const Head = href ? 'a' : 'span'
  return (
    <motion.div
      layout={cell ? undefined : 'position'}
      initial={out}
      animate={calm ? { opacity: 1 } : { opacity: 1, scale: 1 }}
      exit={{ ...out, transition: { duration: 0.15 } }}
      data-testid="spot"
      data-anchor={anchor}
      role={role}
      aria-label={ariaLabel}
      className={clsx(
        'relative flex min-w-0 flex-col gap-1 rounded-lg bg-raised/70 px-2 py-1.5',
        cell ? 'h-full min-h-0' : wide && 'col-span-full',
        slim && '@container',
      )}
    >
      <Head
        href={href}
        className={clsx(
          'flex min-w-0 items-center gap-1.5 text-meta leading-[16px] text-mute',
          href && 'rounded hover:text-fg focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none',
        )}
      >
        <Icon className="size-3.5 flex-none" />
        {head ? (
          <span className={clsx('truncate', tone === 'fail' && 'text-fail')} title={tip}>
            {head}
          </span>
        ) : (
          <span className={cell && !cell.full ? 'max-w-[calc(100%-1.25rem)] flex-none truncate' : 'flex-none'}>
            {label}
          </span>
        )}
        {text && (
          <span className={clsx('truncate', slim && '@max-[11rem]:hidden')} title={text}>
            · {text}
          </span>
        )}
      </Head>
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
    <span className="relative ml-2 h-4 min-w-10 flex-1">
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
        <span title={say.text} className={clsx('line-clamp-2 text-14 font-medium', 't-' + say.tone, 'tone')}>
          {say.text}
        </span>
        {say.sub && (
          <span title={say.sub} className="line-clamp-2 text-12 text-mute">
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
// `alone`: the size of its hover card, where more room shows more.
export type SpotFit = { min: Size; max: Size; weight: number; alone?: Size }

type Cells = { col: number; row: number; cols: number; rows: number }
type Placed<K> = { key: K } & Cells

const emptyGrid = () => Array.from({ length: GRID_ROWS }, () => Array<boolean>(GRID_COLS).fill(false))

function take(used: boolean[][], { col, row, cols, rows }: Cells) {
  for (let r = row; r < row + rows; r++) for (let c = col; c < col + cols; c++) used[r][c] = true
}

// Takes the first free cells of the size, row-major; undefined when it does not fit.
function claim(used: boolean[][], [cols, rows]: Size): Cells | undefined {
  for (let row = 0; row + rows <= GRID_ROWS; row++)
    for (let col = 0; col + cols <= GRID_COLS; col++) {
      if (used.slice(row, row + rows).some(r => r.slice(col, col + cols).includes(true))) continue
      const at = { col, row, cols, rows }
      take(used, at)
      return at
    }
}

// First fit on the 4×4 matrix; undefined when one does not fit.
function pack<K>(items: { key: K; size: Size }[]): Placed<K>[] | undefined {
  const used = emptyGrid()
  const out: Placed<K>[] = []
  for (const { key, size } of items) {
    const at = claim(used, size)
    if (!at) return undefined
    out.push({ key, ...at })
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

// Every key of `prev`, gone ones included, holds its cells; the other items, heaviest first, take free ones at max,
// else at min, else shrink lighter ones to their min where they stand, else go to the mini strip. With `prev` empty it
// is `gridLayout`.
function keepLayout<K>(prev: Placed<K>[], items: { key: K; fit: SpotFit }[]): { placed: Placed<K>[]; mini: K[] } {
  if (!prev.length) return gridLayout(items)
  let used = emptyGrid()
  for (const p of prev) take(used, p)
  const old = new Map(prev.map(p => [p.key, p]))
  const placed: Placed<K>[] = []
  const mini: K[] = []
  const order = [...items].sort((a, b) => b.fit.weight - a.fit.weight)
  // Room for `fit`, taken from the lightest first; nothing shrinks unless it gets in.
  const squeeze = ({ max, min, weight }: SpotFit) => {
    const free = used.map(r => [...r])
    const shrunk: Placed<K>[] = []
    for (const { key, fit } of [...order].reverse()) {
      const p = old.get(key)
      if (!p || fit.weight >= weight || (p.cols <= fit.min[0] && p.rows <= fit.min[1])) continue
      const small = { ...p, cols: Math.min(p.cols, fit.min[0]), rows: Math.min(p.rows, fit.min[1]) }
      for (let r = p.row; r < p.row + p.rows; r++) free[r].fill(false, p.col, p.col + p.cols)
      take(free, small)
      shrunk.push(small)
      const at = claim(free, max) ?? claim(free, min)
      if (!at) continue
      for (const s of shrunk) old.set(s.key, s)
      used = free
      return at
    }
  }
  for (const { key, fit } of order) {
    const kept = old.get(key)
    const at = kept ? undefined : (claim(used, fit.max) ?? claim(used, fit.min) ?? squeeze(fit))
    if (kept) placed.push(kept)
    else if (at) placed.push({ key, ...at })
    else mini.push(key)
  }
  return { placed, mini }
}

const byWeight = (a: { fit: SpotFit }, b: { fit: SpotFit }) => a.fit.weight - b.fit.weight

// `own` always gets in at its least or more, the lightest others leaving for the mini strip; as it comes, all are laid
// out afresh if that keeps more of them off the strip.
function heavyLayout<K>(
  prev: Placed<K>[],
  items: { key: K; fit: SpotFit }[],
  { key, fit }: { key: K; fit: SpotFit },
): { placed: Placed<K>[]; mini: K[] } {
  const work = items.filter(it => it.key !== key)
  const { min, max } = fit
  const held = prev.filter(p => p.key !== key || (p.cols >= min[0] && p.rows >= min[1]))
  let best = keepLayout(held, items)
  const out: K[] = []
  const lightest = [...work].sort(byWeight)
  while (best.mini.includes(key)) {
    const { placed } = best
    const gone = lightest.find(it => placed.some(p => p.key === it.key))
    if (!gone) break
    out.push(gone.key)
    best = keepLayout(
      held.filter(p => !out.includes(p.key)),
      items.filter(it => !out.includes(it.key)),
    )
  }
  best = { placed: best.placed, mini: [...best.mini, ...out.reverse()] }
  const keys = new Set(items.map(it => it.key))
  if (held.some(p => p.key === key || !keys.has(p.key))) return best
  for (const size of [max, min]) {
    const afresh = gridLayout([...work, { key, fit: { ...fit, max: size } }])
    if (afresh.mini.length < best.mini.length) best = afresh
  }
  return best
}

// `prev` where a spot cut to one row takes the first free cells of its least, the heaviest first.
function regrow<K>(prev: Placed<K>[], items: { key: K; fit: SpotFit }[]): Placed<K>[] {
  let out = prev
  for (const { key, fit } of [...items].sort((a, b) => byWeight(b, a))) {
    const p = out.find(p => p.key === key)
    if (!p || p.rows > 1 || fit.min[1] <= 1) continue
    const used = emptyGrid()
    for (const other of out) if (other !== p) take(used, other)
    const at = claim(used, fit.min)
    if (at) out = out.map(o => (o === p ? { key, ...at } : o))
  }
  return out
}

// `keepLayout` with one spot, `standing`, that is no work: light, it has only cells the work needs not; heavy, it always
// gets in, and work goes down to one row, the lightest first, before any leaves for the mini strip.
function standingLayout<K>(
  prev: Placed<K>[],
  items: { key: K; fit: SpotFit }[],
  standing?: { key: K; heavy: boolean },
): { placed: Placed<K>[]; mini: K[] } {
  const own = standing && items.find(it => it.key === standing.key)
  if (!own) return keepLayout(regrow(prev, items), items)
  const { key } = own
  const work = items.filter(it => it !== own)
  const { min, max } = own.fit
  if (standing.heavy) {
    let best = heavyLayout(prev, items, own)
    const short = new Map<K, Size>()
    for (const { key, fit } of [...work].sort(byWeight)) {
      if (!best.mini.length) break
      short.set(key, [Math.min(fit.min[0], GRID_COLS / 2), 1])
      const next = heavyLayout(
        // Held cells that need no cut stay the same object, which SpotGrid compares.
        prev.map(p => {
          const [cols, rows] = short.get(p.key) ?? [p.cols, p.rows]
          if (p.cols <= cols && p.rows <= rows) return p
          return { ...p, cols: Math.min(p.cols, cols), rows: Math.min(p.rows, rows) }
        }),
        items.map(it => {
          const size = short.get(it.key)
          return size ? { ...it, fit: { ...it.fit, min: size, max: size } } : it
        }),
        own,
      )
      if (next.mini.length < best.mini.length) best = next
    }
    return best
  }
  const rest = regrow(
    prev.filter(p => p.key !== key),
    work,
  )
  const without = keepLayout(rest, work)
  if (rest.length < prev.length) {
    const kept = keepLayout(prev, items)
    const size = new Map(kept.placed.map(p => [p.key, p]))
    const whole = without.placed.every(p => {
      const k = size.get(p.key)
      return k && k.cols >= p.cols && k.rows >= p.rows
    })
    if (whole) return kept
  }
  // The cells of the work and of the spots still leaving.
  const live = new Set(work.map(it => it.key))
  const used = emptyGrid()
  for (const p of [...without.placed, ...rest.filter(p => !live.has(p.key))]) take(used, p)
  const at = claim(used, max) ?? claim(used, min)
  if (!at) return { placed: without.placed, mini: [...without.mini, key] }
  return { placed: [...without.placed, { key, ...at }], mini: without.mini }
}

// A count or a short state, a failure in the `fail` tone.
export type SpotChip = { text?: string; tone?: 'fail' }

export type GridSpot = {
  key: string
  fit: SpotFit
  icon: LucideIcon
  label: string
  node: ReactNode
  // Running now: its mini chip's icon pulses.
  busy?: boolean
  // Its place among the kinds in the folded hero's row, the last without one.
  rank?: number
  chip?: SpotChip
  // No chip of the folded hero's row, which draws it another way.
  noChip?: boolean
}

const CHIP =
  'flex h-8 w-full flex-none items-center justify-center rounded-lg bg-raised/70 text-mute outline-none focus-visible:ring-2 focus-visible:ring-accent'

const STOP =
  'relative h-full outline-none focus-visible:after:pointer-events-none focus-visible:after:absolute focus-visible:after:inset-0 focus-visible:after:rounded-lg focus-visible:after:border-2 focus-visible:after:border-accent'

// A spot's full size, in units: what it shows with room to spare.
const fullOf = (s: GridSpot): Size => s.fit.alone ?? s.fit.max

// The spot drawn at its full size: the facts a smaller cell or a chip no longer shows. `wide` fills its grid cell.
export function FullSpot({ spot, wide }: { spot: GridSpot; wide?: boolean }) {
  const [cols, rows] = fullOf(spot)
  const height = rows * UNIT_H + (rows - 1) * GAP
  return (
    <div
      data-testid="spot-card"
      className="min-w-0 overflow-hidden"
      style={{
        maxWidth: '100%',
        ...(wide
          ? { width: '100%', height: '100%', minHeight: height }
          : { width: cols * UNIT_W + (cols - 1) * GAP, height }),
      }}
    >
      <SpotCell.Provider value={{ rows, cols, full: true }}>{spot.node}</SpotCell.Provider>
    </div>
  )
}

// Each of `keys` that has a slot in `prev` keeps it, a gone one leaves a hole; the rest take the first hole, else the
// end, in their order.
function seat<K extends NonNullable<unknown>>(prev: (K | undefined)[], keys: K[]): (K | undefined)[] {
  const left = new Set(keys)
  const out = prev.map(k => (k !== undefined && left.delete(k) ? k : undefined))
  for (const k of left) {
    const hole = out.indexOf(undefined)
    if (hole < 0) out.push(k)
    else out[hole] = k
  }
  while (out.length && out[out.length - 1] === undefined) out.pop()
  return out
}

// The strip's slots, of which those behind `+N` are not kept.
function seatChips<K extends NonNullable<unknown>>(prev: (K | undefined)[], mini: K[]): (K | undefined)[] {
  const onScreen = prev.length > CHIPS_MAX_ICONS ? CHIPS_MAX_ICONS - 1 : CHIPS_MAX_ICONS
  return seat(prev.slice(0, onScreen), mini)
}

// The slots of the folded hero's row: the first `drawn` of `ranked`.
const seatRow = <K extends NonNullable<unknown>>(prev: (K | undefined)[], ranked: K[], drawn: number) =>
  seat(prev.slice(0, drawn), ranked.slice(0, drawn))

const ROW_CHIP =
  'flex h-7 w-24 flex-none items-center gap-1.5 rounded-lg px-2 text-meta outline-none focus-visible:ring-2 focus-visible:ring-accent'

const chipTone = (chip?: SpotChip) => (chip?.tone === 'fail' ? 't-fail chip-t' : 'bg-raised/70 text-mute')

const tipOfSpot = (s: GridSpot) => [s.label, s.chip?.text].filter(Boolean).join(' · ')

// The spots of a folded hero: the first by `rank` as chips, each in its slot while on screen, the rest behind `+N`,
// which opens the panel of them all.
function SpotRow({ spots }: { spots: GridSpot[] }) {
  const row = useContext(RowShare)
  const cap = rowCap(useWindowWidth())
  const takeOpener = useContext(SpotsOpener)
  const [root, setRoot] = useState<HTMLElement | null>(null)
  const [open, setOpen] = useState(false)
  const [slots, setSlots] = useState<(string | undefined)[]>([])
  const ranked = [...spots].sort((a, b) => (a.rank ?? Infinity) - (b.rank ?? Infinity) || 0)
  const drawn = row ? row.share.chips : cap
  const seated = seatRow(
    slots,
    ranked.map(s => s.key),
    drawn,
  )
  if (seated.length !== slots.length || seated.some((k, i) => k !== slots[i])) setSlots(seated)
  const total = spots.length
  if (open && !total) setOpen(false)
  const report = row?.report
  const used = seated.length
  useLayoutEffect(() => {
    report?.('chips', { total, slots: used })
  }, [report, total, used])
  useLayoutEffect(() => () => report?.('chips', { total: 0 }), [report])
  useEffect(() => {
    if (!total || !takeOpener) return
    takeOpener(() => setOpen(true))
    return () => takeOpener(undefined)
  }, [takeOpener, total])
  if (!total) return null
  const by = new Map(spots.map(s => [s.key, s]))
  const hidden = ranked.slice(drawn)
  const failed = hidden.filter(s => s.chip?.tone === 'fail').length
  return (
    <div ref={setRoot} data-testid="spot-row" className="flex flex-none items-center gap-1.5">
      {seated.map((key, i) => {
        const s = key === undefined ? undefined : by.get(key)
        if (!s) return <span key={`hole ${i}`} aria-hidden className="w-24 flex-none" />
        return (
          <Peek key={s.key} passEsc card={<FullSpot spot={s} />}>
            <span
              data-testid="row-chip"
              data-hero-stop
              role="button"
              tabIndex={0}
              aria-label={tipOfSpot(s)}
              className={clsx(ROW_CHIP, chipTone(s.chip))}
            >
              <s.icon className="size-4 flex-none" />
              <span className="min-w-0 truncate tabular-nums">{s.chip?.text}</span>
            </span>
          </Peek>
        )
      })}
      {hidden.length > 0 && (
        <button
          type="button"
          data-testid="spots-more"
          data-hero-stop
          aria-haspopup="dialog"
          aria-expanded={open}
          aria-label={`${plural(hidden.length, 'more spot')}${failed ? `, ${failed} failed` : ''}`}
          title={listTip(hidden.map(tipOfSpot))}
          onClick={() => setOpen(o => !o)}
          className={rowMore(!drawn, failed > 0)}
        >
          {!drawn && <LayoutGrid className="size-3.5 flex-none" />}+{hidden.length}
        </button>
      )}
      {open && root && (
        <HeroPanel
          block="spots"
          label="Spots"
          count={total}
          stops="[data-hero-stop]"
          at={root}
          onClose={() => setOpen(false)}
        >
          <div className="grid grid-cols-3 gap-2 p-3">
            {ranked.map(s => (
              // eslint-disable-next-line jsx-a11y-x/no-noninteractive-tabindex -- a keyboard stop whose Enter opens its first link
              <div key={s.key} data-hero-stop tabIndex={0} role="group" aria-label={s.label} className={STOP}>
                <FullSpot spot={s} wide />
              </div>
            ))}
          </div>
        </HeroPanel>
      )}
    </div>
  )
}

const CLOSE_MS = 5000

// The pointer or focus is in the strip or in a hover card of it, which is drawn outside it.
function inUse(strip: Element) {
  const cards = Array.from(strip.querySelectorAll('[aria-describedby]'), el =>
    document.getElementById(el.getAttribute('aria-describedby') ?? ''),
  )
  return [strip, ...cards].some(el => el && (el.matches(':hover') || el.contains(document.activeElement)))
}

// The spots that left the grid: an icon each in its slot, sliding as holes close, its full size in a hover card.
export function MiniStrip({ chips }: { chips: (GridSpot | undefined)[] }) {
  const stop = useContext(BigScene) === 'low'
  const calm = useReducedMotion()
  const over = chips.length > CHIPS_MAX_ICONS
  const shown = over ? chips.slice(0, CHIPS_MAX_ICONS - 1) : chips
  const hidden = chips.slice(CHIPS_MAX_ICONS - 1).filter(c => c !== undefined)
  return (
    <div
      className="grid w-full min-w-0 justify-start gap-1.5"
      style={{
        gridTemplateColumns: `repeat(${shown.length + (over ? 1 : 0)}, ${ICON_CHIP})`,
      }}
    >
      {shown.map((c, i) =>
        c ? (
          <motion.div
            key={c.key}
            layout={calm ? false : 'position'}
            layoutDependency={i}
            transition={{ layout: { duration: 0.18, ease: 'easeOut' } }}
            className="min-w-0"
          >
            <Peek fill passEsc={stop} card={<FullSpot spot={c} />}>
              <span
                data-testid="mini-chip"
                data-hero-stop={stop || undefined}
                role="button"
                tabIndex={0}
                aria-label={c.label}
                className={CHIP}
              >
                <c.icon className={clsx('size-4', c.busy && 'animate-pulse text-work')} />
              </span>
            </Peek>
          </motion.div>
        ) : (
          <span key={`hole ${i}`} aria-hidden />
        ),
      )}
      {over && (
        <Peek
          fill
          passEsc={stop}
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
            data-hero-stop={stop || undefined}
            role="button"
            tabIndex={0}
            aria-label={listTip(hidden.map(c => c.label))}
            className={clsx(CHIP, 'text-meta')}
          >
            +{hidden.length}
          </span>
        </Peek>
      )}
    </div>
  )
}

// The hero's spot of a standing state, which `GridSpots` and `Spots` add to their own.
export const StandingSpot = createContext<GridSpot | undefined>(undefined)

// Whether a standing spot goes before work.
const isHeavy = (s: GridSpot) => s.fit.weight > 0

// The standing spot with no work beside it: at full size under the say, which it does not silence.
function StandingAlone({ spot, say }: { spot: GridSpot; say?: Say }) {
  const stop = useContext(BigScene) === 'low'
  const [cols, rows] = fullOf(spot)
  const node = <SpotCell.Provider value={{ rows, cols, full: true }}>{spot.node}</SpotCell.Provider>
  return (
    <div className="flex max-h-full min-w-0 flex-col items-center justify-center gap-1.5">
      {say && <SayLine say={say} />}
      <div className="w-full min-w-0 flex-none" style={{ height: rows * UNIT_H + (rows - 1) * GAP }}>
        {stop ? (
          // eslint-disable-next-line jsx-a11y-x/no-noninteractive-tabindex -- a keyboard stop whose Enter opens its first link
          <div data-hero-stop tabIndex={0} role="group" aria-label={spot.label} className={STOP}>
            {node}
          </div>
        ) : (
          node
        )}
      </div>
    </div>
  )
}

export function GridSpots({ spots, say }: { spots: (GridSpot | false | undefined)[]; say?: Say }) {
  const work = spots.filter((s): s is GridSpot => !!s)
  const standing = useContext(StandingSpot)
  const live = standing ? [...work, standing] : work
  return useContext(BigScene) === 'row' ? (
    <SpotRow spots={live.filter(s => !s.noChip)} />
  ) : (
    <SpotGrid live={live} standing={standing} say={say} />
  )
}

// The Patrol stage: a 4×4 grid of 74×30 units over the mini strip. A spot keeps its cells while on screen, and a
// leaving one holds them until it has faded. `standing` is one of `live`.
function SpotGrid({ live, standing, say }: { live: GridSpot[]; standing?: GridSpot; say?: Say }) {
  const stop = useContext(BigScene) === 'low'
  const [held, setHeld] = useState<(Placed<string> & { gone: boolean })[]>([])
  const lone = standing && live.length === 1 && held.every(h => h.key === standing.key) ? standing : undefined
  const items = lone ? [] : live.map(s => ({ key: s.key, fit: s.fit }))
  const { placed, mini } = standingLayout(
    held,
    items,
    standing && !lone ? { key: standing.key, heavy: isHeavy(standing) } : undefined,
  )
  const by = new Map(live.map(s => [s.key, s]))
  const [slots, setSlots] = useState<(string | undefined)[]>([])
  const seated = seatChips(slots, mini)
  if (seated.length !== slots.length || seated.some((k, i) => k !== slots[i])) setSlots(seated)
  const strip = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!slots.includes(undefined)) return
    let timer: number
    const close = () => {
      if (strip.current && inUse(strip.current)) timer = window.setTimeout(close, CLOSE_MS)
      else setSlots(now => now.filter(k => k !== undefined))
    }
    timer = window.setTimeout(close, CLOSE_MS)
    return () => window.clearTimeout(timer)
  }, [slots])
  const known = new Set<Placed<string>>(held)
  if (lone) {
    if (held.length) setHeld([])
  } else if (placed.some(p => !known.has(p)) || held.some(h => h.gone === by.has(h.key)))
    setHeld([
      ...placed.map(p => ({ ...p, gone: false })),
      ...held.filter(h => !by.has(h.key)).map(h => ({ ...h, gone: true })),
    ])
  if (lone) return <StandingAlone spot={lone} say={say} />
  if (!live.length && !held.length)
    return say ? (
      <div className="flex min-w-0 items-center justify-center">
        <SayLine say={say} />
      </div>
    ) : null
  return (
    <div className="flex max-h-full min-w-0 flex-col items-center gap-1.5">
      <div
        className="grid w-full min-w-0 gap-1.5"
        style={{
          gridTemplateColumns: `repeat(${GRID_COLS}, minmax(0, 1fr))`,
          gridTemplateRows: `repeat(${GRID_ROWS}, ${UNIT_H}px)`,
        }}
      >
        <AnimatePresence onExitComplete={() => setHeld(now => now.filter(h => !h.gone))}>
          {placed.map(p => {
            const s = by.get(p.key)
            const [fullCols, fullRows] = s ? fullOf(s) : [p.cols, p.rows]
            const shrunk = p.cols < fullCols || p.rows < fullRows
            const node = <SpotCell.Provider value={{ rows: p.rows, cols: p.cols }}>{s?.node}</SpotCell.Provider>
            return (
              <div
                key={p.key}
                className="min-h-0 min-w-0"
                style={{ gridColumn: `${p.col + 1} / span ${p.cols}`, gridRow: `${p.row + 1} / span ${p.rows}` }}
              >
                <Peek fill passEsc={stop} card={s && shrunk ? <FullSpot spot={s} /> : undefined}>
                  {stop ? (
                    // The ring is drawn over the spot, which would hide an outline or a shadow.
                    // eslint-disable-next-line jsx-a11y-x/no-noninteractive-tabindex -- a keyboard stop that presses nothing
                    <div data-hero-stop tabIndex={0} role="group" aria-label={s?.label} className={STOP}>
                      {node}
                    </div>
                  ) : (
                    node
                  )}
                </Peek>
              </div>
            )
          })}
        </AnimatePresence>
      </div>
      <div ref={strip} className="h-8 w-full min-w-0 flex-none">
        {seated.length > 0 && <MiniStrip chips={seated.map(k => (k === undefined ? undefined : by.get(k)))} />}
      </div>
    </div>
  )
}

const isWide = (n: ReactNode) => isValidElement<{ wide?: boolean }>(n) && !!n.props.wide

// At most four spots on two columns, wide ones counting two, the last to go; in the folded hero's row the standing one
// alone. A light standing spot takes a place left over, a heavy one the last place.
export function Spots({ spots, say }: { spots: (ReactNode | false | undefined)[]; say?: Say }) {
  const standing = useContext(StandingSpot)
  if (useContext(BigScene) === 'row') return standing ? <SpotRow spots={[standing]} /> : null
  const live = spots.filter(Boolean)
  const wide = live.filter(isWide)
  const max = wide.length ? SPOTS_MAX - 1 : SPOTS_MAX
  const heavy = !!standing && isHeavy(standing)
  const kept = new Set([...wide, ...live.filter(n => !isWide(n))].slice(0, heavy ? max - 1 : max))
  const work = live.filter(n => kept.has(n))
  if (standing && !work.length) return <StandingAlone spot={standing} say={say} />
  const shown = standing && work.length < max ? [...work, standing.node] : work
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
