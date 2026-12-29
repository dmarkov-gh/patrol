import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from 'react'
import { createPortal } from 'react-dom'
import clsx from 'clsx'
import { ChevronDown, ChevronUp, LayoutGrid } from 'lucide-react'
import { AnimatePresence, MotionConfig, motion, useReducedMotion } from 'motion/react'

import { NowDot, type Flash, type HeroBeat } from '../app/nav-marks'
import { Meta } from '../rows/parts'
import { Kbd } from '../ui/marks'
import { Actions, type ActList } from '../ui/menu'
import { BottomFade, TopFade, useEdges } from '../ui/scroll-fade'
import { memberTip } from '../lib/roster'
import { usePanel } from '../lib/route'
import { AwayScene, awaySay } from './away'
import { Signals, useAskTurn } from './beats'
import { BulbScene } from './bulb'
import { Halo } from './halo'
import { BIG_H, HomeZone, Scene, type SceneAct } from './scene'
import { RowShare, useRowShare } from './row-share'
import { useMacSpot } from './mac-spot'
import { BigScene, GridSpots, Spots, SpotsOpener, StandingSpot, type Face, type GridSpot, type Say } from './spots'

import type { DeckLine } from '../api/web'
import type { Now } from '../lib/board'
import type { Tone } from '../lib/types'

const Pop = ({ i = 0, children }: { i?: number; children: ReactNode }) => (
  <motion.div
    initial={{ opacity: 0, scale: 0.8, y: 8 }}
    animate={{ opacity: 1, scale: 1, y: 0, transition: { type: 'spring', bounce: 0.4, delay: Math.min(i, 8) * 0.045 } }}
    exit={{ opacity: 0, scale: 0.9, transition: { duration: 0.15 } }}
    className="min-w-0"
  >
    {children}
  </motion.div>
)

export const headBtn =
  'inline-flex items-center gap-1.5 h-7 px-2.5 rounded-lg border text-12 font-medium whitespace-nowrap cursor-pointer transition-colors'

// A square icon-only title button; the caller adds its border colours and the text as title and aria-label.
export const headIcon =
  'inline-flex size-7 items-center justify-center rounded-lg border text-12 font-medium cursor-pointer transition-colors'

export const headPressed =
  'border-line bg-panel hover:bg-hover aria-pressed:border-accent aria-pressed:bg-accent/15 aria-pressed:text-accent'

const TITLE_BUTTONS = 3

// The page head a Bridge hero draws in its text column (PageTop).
export const HeroHead = createContext<ReactNode>(null)

// Where a Bridge hero's crew draws, under the text in its column; null until it mounts, undefined in Lookout, where the
// crew stays in the page slot.
export const CrewSlot = createContext<HTMLElement | null | undefined>(undefined)

// The kept choice of every desk page: its hero folded to one row.
export const HERO_FOLD = 'hero:folded'

// The Bridge shell's: `slot` takes the box the header stands in, `report` the hero's actions, `folded` draws the hero as
// one row, `toggle` draws the fold button on the band's bottom line. Null in Lookout and the UI kit.
export const HeroBand = createContext<{
  slot: (el: HTMLElement | null) => void
  report: (acts: ActList) => void
  folded?: boolean
  toggle?: () => void
} | null>(null)

// Where a hero in a `HeroBox` draws its fold line, past the box that would clip it.
const HeroLine = createContext<HTMLElement | null | undefined>(undefined)

// Adds no height: the button lies over the line under the band.
function FoldLine({ folded, toggle }: { folded: boolean; toggle: () => void }) {
  const tip = folded ? 'Unfold the hero' : 'Fold the hero'
  const Chevron = folded ? ChevronDown : ChevronUp
  return (
    <div className="relative z-20 h-0 flex-none">
      <button
        type="button"
        data-hero-fold
        title={tip}
        aria-label={tip}
        onMouseDown={e => e.preventDefault()}
        onClick={toggle}
        className="absolute top-0 left-1/2 inline-flex h-5 -translate-x-1/2 -translate-y-1/2 cursor-pointer items-center gap-1 rounded-full border border-line bg-bg pr-2 pl-1 text-mute hover:bg-hover hover:text-fg"
      >
        <Kbd>z</Kbd>
        <Chevron aria-hidden className="size-3.5" />
      </button>
    </div>
  )
}

// Runs from the band's left edge over its top padding into the column gap; the folded `row` has neither. It and the row
// stick to the top of a desk's hero box (`data-hero-box`) that scrolls.
const BarSlot = ({ take, row }: { take: (el: HTMLElement | null) => void; row?: boolean }) => (
  <div
    ref={take}
    className={clsx(
      'relative z-10 h-12',
      row
        ? 'flex-none'
        : '-mt-4 -mr-5 -ml-6 in-[[data-hero-box]]:sticky in-[[data-hero-box]]:top-0 in-[[data-hero-box]]:bg-bg',
    )}
  />
)

// A desk page's box of the hero and what stands under it: it gives way to the desk and scrolls, its hidden edges faded.
// The scroll padding keeps a focused block and its frame clear of the bar and the fade.
export function HeroBox({ children }: { children: ReactNode }) {
  const { ref, top, bottom } = useEdges()
  const [line, setLine] = useState<HTMLDivElement | null>(null)
  return (
    <HeroLine.Provider value={line}>
      <div ref={ref} data-hero-box className="min-h-0 flex-initial scroll-pt-12 scroll-pb-8 overflow-y-auto">
        <TopFade show={top} page />
        {children}
        <BottomFade show={bottom} page />
      </div>
      <div ref={setLine} className="flex-none" />
    </HeroLine.Provider>
  )
}

// overflow-hidden here would be the scroll box its bar sticks to.
const BAND = 'relative overflow-clip border-b border-line'
const BAND_PAD = 'relative px-6 py-4'
const ROW = 'sticky top-0 z-10 flex h-12 items-center gap-3 bg-bg pr-3'
const TWO_COLUMNS = 'grid grid-cols-[minmax(0,1.15fr)_minmax(0,1fr)] items-start gap-8'

// The band of a Bridge page whose hero is still loading: it holds the header where the hero will.
export function HeroStandIn() {
  const band = useContext(HeroBand)
  if (!band) return null
  if (band.folded)
    return (
      <div className={BAND} data-testid="hero-stand-in">
        <div className={ROW}>
          <BarSlot take={band.slot} row />
        </div>
      </div>
    )
  return (
    <div className={BAND} data-testid="hero-stand-in">
      <div className={BAND_PAD}>
        <div className={TWO_COLUMNS}>
          <div className="min-w-0">
            <BarSlot take={band.slot} />
            <div className="shimmer rounded-lg" style={{ height: BIG_H.low }} />
          </div>
          <div className="flex min-w-0 flex-col gap-3">
            <div className="shimmer h-8 w-1/2 rounded" />
            <div className="shimmer h-4 w-4/5 rounded" />
            <div className="shimmer h-4 w-2/3 rounded" />
            <div className="shimmer h-14 rounded-lg" />
          </div>
        </div>
      </div>
    </div>
  )
}

// Who stands in the mascot's place for a while.
export type StandIn = {
  who: string
  tip: string
  href: string
  mascot: (size: number) => ReactNode
}

// Who holds the mascot's place; `enter` plays the arrival.
function Swap({ who, enter, done, children }: { who: string; enter: boolean; done: () => void; children: ReactNode }) {
  const calm = useReducedMotion()
  return (
    <motion.span
      key={who}
      initial={enter && !calm ? { opacity: 0, scale: 0.6 } : false}
      animate={{ opacity: 1, scale: 1 }}
      transition={{ duration: 0.18, ease: 'easeOut' }}
      onAnimationComplete={done}
      data-swap={who}
      className="relative z-[1] block size-full"
    >
      {children}
    </motion.span>
  )
}

// True from a change of `who` the mounted hero saw until `done`: a remount by fold or page load plays nothing.
function useArrival(who: string | undefined) {
  const [seen, setSeen] = useState(who)
  const [enter, setEnter] = useState(false)
  if (seen !== who) {
    setSeen(who)
    setEnter(seen !== undefined && who !== undefined)
  }
  const done = useCallback(() => setEnter(false), [])
  return { enter, done }
}

type HeroProps = {
  act: SceneAct
  // The roster role whose nick, title and job the mascot's tip shows.
  who?: string
  // Drawn in the pose tone: the hero's, or a beat's or a new your-move row's for a moment.
  mascot: (size: number, tone: Tone) => ReactNode
  // Replaces the mascot, also while away; null when nobody does but someone may.
  standIn?: StandIn | null
  // The ends to draw: a dot from each one's spot or slot to the critter.
  beats?: HeroBeat[]
  // Draws the end state only, as reduced motion does.
  still?: boolean
  // State icons beside the critter: intake paused, an open ask.
  icons?: ReactNode[]
  guests?: Face[]
  expert?: Face
  // Nothing to do for a while: the role's empty scene stands in for the critter.
  away?: boolean
  // The feature is down: a lamp with its switch stands in for the critter.
  off?: 'not-live' | 'not-ready'
  offTip?: string
  // What the member says while off or away: a fact on a slow timer and on a poke of the away scene.
  deck?: Say[]
  // The off lamp's state on mount; its switch flips it.
  lit?: boolean
  compact?: boolean
  // Drops the whole title line (title, state, note, buttons, `⋯`), for a page whose head draws them; then `title` and `actions` may go.
  untitled?: boolean
  title?: ReactNode
  state: ReactNode
  // Drops the state word and the dot beside the title, for a page whose chip row shows the state.
  bare?: boolean
  tone: Tone
  // What the work dot shows; else busy for tone work, sleep for the rest.
  now?: Now
  // Repeats the dot's flash, for a still catalogue.
  loop?: boolean
  // Mute words beside the state, such as slots.
  note?: ReactNode
  // Every action of the page in `⋯`; the first three with a `button` also show as icon-only title buttons.
  actions?: ActList
  // preventDefault keeps focus from returning to the `⋯` trigger once its menu closes.
  onMenuClose?: (e: Event) => void
  // An open form, under the title line before the stepper.
  form?: ReactNode
  stepper?: ReactNode
  meta?: ReactNode[]
  extra?: ReactNode
  // Under `extra`; the folded row draws it too.
  crew?: ReactNode
  // The deputy's tile after the stages in the folded row, where its box has `data-row`.
  deputy?: ReactNode
  // A spot of the scene that the away one keeps.
  kept?: GridSpot
  tiles?: { key: string; node: ReactNode }[]
  // Since when the act line holds, kept whole after the cut text.
  since?: ReactNode
}

const REACT_MS = 1400
const NO_BEATS: HeroBeat[] = []

// An off agent's scene says what the empty Crew does, and changes when its lamp is lit.
const LIGHTS_OUT: Say = { text: 'Lights out.', tone: 'idle' }
const STILL_NOBODY: Say = { text: 'Still nobody.', tone: 'idle' }

const DECK_MS = 20_000

// A member's deck lines as the says of its idle scene.
export const toSays = (lines?: DeckLine[]): Say[] =>
  (lines ?? []).map(l => ({ text: l.text, sub: l.sub, tone: 'idle' as const }))

// The fact under an away say: a tip keeps its label in front, where a cut line leaves it.
const awayFact = (line: Say) => (line.sub === 'tip' ? 'tip · ' : '') + line.text

// The deck's current line, the next one every DECK_MS and on each `next` of the line; none for an empty deck.
export function useDeckLine(deck: Say[] | undefined): Say | undefined {
  const [at, setAt] = useState(0)
  const n = deck?.length ?? 0
  const next = useCallback(() => setAt(v => v + 1), [])
  useEffect(() => {
    if (n < 2) return
    const t = setInterval(next, DECK_MS)
    return () => clearInterval(t)
  }, [n, at, next])
  return deck?.length ? { ...deck[at % n], next: n > 1 ? next : undefined } : undefined
}

const Tiles = ({
  tiles,
  className,
  grid = 'grid grid-cols-[repeat(auto-fill,minmax(11rem,1fr))] gap-1.5',
}: Pick<HeroProps, 'tiles'> & { className?: string; grid?: string }) =>
  !!tiles?.length && (
    <div className={clsx('relative', grid, className)}>
      <MotionConfig reducedMotion="user">
        <AnimatePresence initial={false}>
          {tiles.map((t, i) => (
            <Pop key={t.key} i={i}>
              {t.node}
            </Pop>
          ))}
        </AnimatePresence>
      </MotionConfig>
    </div>
  )

const FOLD_MS = 180

// Plays a turn of `folded` in `box`: its height goes from the last one to the new content's, not under reduced motion,
// and each `data-enter` part but the header fades in. It waits for `slot` in the box: the crew is drawn there a render late.
function useFoldPlay(box: RefObject<HTMLElement | null>, slot: HTMLElement | null, folded: boolean, on: boolean) {
  const calm = useReducedMotion()
  const seen = useRef(folded)
  const tall = useRef(0)
  const run = useRef<Animation>(undefined)
  useEffect(() => {
    const el = box.current
    if (!on || !el || typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver(() => (tall.current = el.offsetHeight))
    ro.observe(el)
    return () => ro.disconnect()
  }, [box, on])
  useLayoutEffect(() => {
    const el = box.current
    if (seen.current === folded || !el || !slot || !el.contains(slot)) return
    seen.current = folded
    run.current?.cancel()
    const parts = el.querySelectorAll('[data-enter]')
    parts.forEach(part => part.animate?.({ opacity: [0, 1] }, { duration: FOLD_MS }))
    if (calm || !tall.current) return
    const from = `${tall.current}px`
    // The crew's tiles mount in renders that follow this effect, all before paint and before a microtask.
    queueMicrotask(() => {
      const height = [from, `${el.offsetHeight}px`]
      run.current = el.animate?.({ height }, { duration: FOLD_MS, easing: 'ease-out' })
    })
  }, [box, slot, folded, calm])
}

const CRITTER = 28

// The critter of the folded row, or what stands in for it, at its size.
function RowCritter({ who, away, off, offTip, lit, onLit, stand, children }: RowCritterProps) {
  if (off)
    return (
      <span data-enter title={offTip ?? off.replace('-', ' ')} className="flex-none">
        <BulbScene lit={lit} onToggle={onLit} warm />
      </span>
    )
  if (stand)
    return (
      <a data-enter href={stand.href} title={stand.tip} aria-label={stand.tip} className="block flex-none">
        {children}
      </a>
    )
  if (away)
    return (
      <span data-enter className="block h-[26px] w-7 flex-none">
        <span className="block w-16 origin-top-left scale-[.4375]">
          <AwayScene role={who ?? ''} />
        </span>
      </span>
    )
  return (
    <span data-enter title={who && memberTip(who)} className="block flex-none">
      {children}
    </span>
  )
}

type RowCritterProps = Pick<HeroProps, 'who' | 'away' | 'off' | 'offTip'> & {
  lit: boolean
  onLit: () => void
  stand?: StandIn
  children: ReactNode
}

// Mounted while the hero is folded: divides the room of `tail` among the row's parts, the crew's portal included.
function SharedRow({ tail, deputyAt, children }: SharedRowProps) {
  return <RowShare.Provider value={useRowShare(tail, deputyAt)}>{children}</RowShare.Provider>
}

type SharedRowProps = {
  tail: RefObject<HTMLDivElement | null>
  deputyAt: HTMLDivElement | null
  children: ReactNode
}

type RowTailProps = {
  box: RefObject<HTMLDivElement | null>
  stepper?: ReactNode
  deputy?: ReactNode
  deputySlot: (el: HTMLDivElement | null) => void
  crewSlot: (el: HTMLDivElement | null) => void
  children: ReactNode // the spots
}

// The in-work chip, the deputy, then the spots and the crew, all at the right end, a divider between the last two only
// when both are there. Without the chip it keeps the room of its least, so a long state word is cut first.
function RowTail({ box, stepper, deputy, deputySlot, crewSlot, children }: RowTailProps) {
  const least = useContext(RowShare)?.least
  return (
    <div
      ref={box}
      data-enter
      className="flex min-w-0 flex-1 basis-0 items-center justify-end gap-3"
      style={{ minWidth: stepper ? undefined : least }}
    >
      {stepper && <div className="flex-none empty:hidden">{stepper}</div>}
      {deputy && (
        <div ref={deputySlot} data-row className="flex-none">
          {deputy}
        </div>
      )}
      <div className="peer flex-none empty:hidden">{children}</div>
      <span aria-hidden className="h-6 w-px flex-none bg-line peer-empty:hidden [&:has(+:empty)]:hidden" />
      <div ref={crewSlot} className="flex-none empty:hidden" />
    </div>
  )
}

// The one hero of every page that has one: scene, title line, act line, then the page's slot, the only part that grows.
export function Hero({
  act,
  who,
  mascot,
  standIn,
  beats = NO_BEATS,
  still,
  icons,
  guests,
  expert,
  away,
  off,
  offTip,
  deck,
  lit: litAtStart,
  compact,
  untitled,
  title,
  state,
  bare,
  tone,
  now,
  loop,
  note,
  actions = [],
  onMenuClose,
  form,
  stepper,
  meta,
  extra,
  crew,
  deputy,
  kept,
  tiles,
  since,
}: HeroProps) {
  const panel = usePanel()
  const head = useContext(HeroHead)
  const band = useContext(HeroBand)
  const lineAt = useContext(HeroLine)
  const folded = !panel && !!band?.folded
  // The text column's first row, 32px high, centres on the header bar's line.
  const level = !!band
  const [openSpots, setOpenSpots] = useState<() => void>()
  const takeSpots = useCallback((open?: () => void) => setOpenSpots(() => open), [])
  const acts: ActList =
    folded && openSpots
      ? [
          {
            label: 'Open spots',
            icon: <LayoutGrid className="size-3.5" />,
            opens: true,
            onSelect: openSpots,
          },
          ...actions,
        ]
      : actions
  useEffect(() => band?.report(acts))
  useEffect(() => () => band?.report([]), [band])
  const tail = useRef<HTMLDivElement>(null)
  const [crewAt, setCrewAt] = useState<HTMLDivElement | null>(null)
  const [deputyAt, setDeputyAt] = useState<HTMLDivElement | null>(null)
  const root = useRef<HTMLDivElement>(null)
  const box = useRef<HTMLDivElement>(null)
  useFoldPlay(box, crewAt, folded, !panel && !!band)
  const [lit, setLit] = useState(!!litAtStart)
  const [react, setReact] = useState<{ tone: Tone }>()
  const calm = still || folded
  const turned = useAskTurn(root, calm)
  const line = useDeckLine(deck)
  const pose = react?.tone ?? (turned ? 'you' : tone)
  const posed = useCallback((kind: Flash) => setReact({ tone: kind === 'ok' ? 'done' : 'fail' }), [])
  useEffect(() => {
    if (!react) return
    const t = setTimeout(() => setReact(undefined), REACT_MS)
    return () => clearTimeout(t)
  }, [react])
  const mac = useMacSpot()
  const standing = off ? undefined : mac
  const gone = away && !off
  const deep = !away && !off
  let shown: SceneAct = act
  if (off)
    shown = {
      kind: 'node',
      id: lit ? 'lit' : 'dark',
      node: <Spots spots={[]} say={line ?? (lit ? STILL_NOBODY : LIGHTS_OUT)} />,
      line: act.line,
    }
  else if (gone)
    shown = {
      kind: 'node',
      id: 'away',
      node: (
        <GridSpots spots={[kept]} say={{ ...awaySay(who ?? ''), tone: 'idle', ...(line && { sub: awayFact(line) }) }} />
      ),
      line: act.line,
    }
  const stand = off ? undefined : (standIn ?? undefined)
  const holder = standIn === undefined ? undefined : (stand?.who ?? who ?? '')
  const arrival = useArrival(holder)
  const drawn = (size: number, tone: Tone) => {
    if (holder === undefined) return mascot(size, tone)
    return (
      <Swap who={holder} {...arrival}>
        {stand ? stand.mascot(size) : mascot(size, tone)}
      </Swap>
    )
  }
  const reason = off ? (offTip ?? 'off · turn on in its feature') : 'back when work comes'
  const said = (gone || off) && (act.line == null || act.line === false || act.line === '') ? reason : act.line
  const scene = (
    <StandingSpot.Provider value={standing}>
      <Scene
        act={shown}
        home={
          <HomeZone
            who={who}
            mascot={drawn}
            stand={stand}
            tone={pose}
            icons={icons}
            guests={guests}
            expert={expert}
            away={away && !stand}
            off={off}
            offTip={offTip}
            lit={lit}
            onLit={() => setLit(v => !v)}
            onPoke={line?.next}
          />
        }
      />
    </StandingSpot.Provider>
  )
  const dot = <NowDot now={gone || off ? 'sleep' : (now ?? (tone === 'work' ? 'busy' : 'sleep'))} loop={loop} />
  const row = () => {
    const tips = [gone ? 'away' : state, act.title ?? said].filter(x => x && typeof x === 'string')
    return (
      <SharedRow tail={tail} deputyAt={deputyAt}>
        <div className={ROW} data-hero-row data-testid="hero-row">
          {band && <BarSlot take={band.slot} row />}
          <span aria-hidden className="h-6 w-px flex-none bg-line" />
          <RowCritter
            who={who}
            away={away}
            off={off}
            offTip={offTip}
            lit={lit}
            onLit={() => setLit(v => !v)}
            stand={stand}
          >
            {drawn(CRITTER, pose)}
          </RowCritter>
          <div
            data-enter
            className={clsx('flex items-center gap-1.5 text-14 font-semibold', stepper ? 'flex-none' : 'min-w-0')}
          >
            <span className="max-w-40 min-w-0 truncate" title={typeof title === 'string' ? title : undefined}>
              {title}
            </span>
            {dot}
            <span
              title={tips.join(' · ') || undefined}
              className={clsx(
                't-' + (gone ? 'idle' : tone),
                'tone text-12 font-medium whitespace-nowrap',
                stepper ? 'flex-none' : 'min-w-0 truncate',
              )}
            >
              {gone ? 'away' : state}
            </span>
          </div>
          <RowTail box={tail} stepper={stepper} deputy={deputy} deputySlot={setDeputyAt} crewSlot={setCrewAt}>
            {!off && (
              <SpotsOpener.Provider value={takeSpots}>
                <StandingSpot.Provider value={standing}>
                  <BigScene.Provider value="row">
                    {deep && act.kind === 'node' ? act.node : <GridSpots spots={[]} />}
                  </BigScene.Provider>
                </StandingSpot.Provider>
              </SpotsOpener.Provider>
            )}
          </RowTail>
          <div data-enter data-key-acts className="flex flex-none items-center">
            <Actions acts={acts} max={0} always onMenuClose={onMenuClose} />
          </div>
        </div>
        {form && (
          <div data-enter className="px-6 pt-1 pb-4 empty:hidden">
            {form}
          </div>
        )}
        {crew}
      </SharedRow>
    )
  }
  const text = (
    <>
      {!untitled && (
        <div
          className={clsx(
            'flex items-center gap-1.5 text-14 font-semibold phone:flex-wrap',
            level && !head && 'min-h-8',
          )}
        >
          <div
            className={clsx('min-w-0 truncate', bare ? 'flex-1' : 'max-w-[60%] shrink-0')}
            title={typeof title === 'string' ? title : undefined}
          >
            {title}
          </div>
          {!bare && dot}
          {!bare && (gone || state) && (
            <span
              title={!gone && typeof state === 'string' ? state : undefined}
              className={clsx(
                't-' + (gone ? 'idle' : tone),
                'tone min-w-0 truncate text-12 font-medium whitespace-nowrap',
              )}
            >
              {gone ? 'away' : state}
            </span>
          )}
          {note && <span className="min-w-0 shrink-[999] truncate text-meta font-normal text-mute">{note}</span>}
          <div className="ml-auto flex flex-none items-center gap-1.5" data-testid="title-buttons" data-key-acts>
            <Actions acts={actions} max={TITLE_BUTTONS} always onMenuClose={onMenuClose} />
          </div>
        </div>
      )}
      {!compact && (
        <div
          data-act
          title={act.title ?? (typeof said === 'string' ? said : undefined)}
          className={clsx(
            untitled ? 'mt-0.5' : 'mt-1.5',
            'h-[18px] text-12h leading-[18px] phone:h-auto phone:min-h-[18px]',
            since ? 'flex min-w-0 items-baseline gap-1' : 'truncate',
            act.tone ? 't-' + act.tone + ' tone' : 'text-mute',
          )}
        >
          {since ? (
            <>
              <span className="min-w-0 truncate">{said}</span>
              <span className="shrink-0 text-mute">·</span>
              <span className="shrink-0 text-time text-faint">{since}</span>
            </>
          ) : (
            said
          )}
        </div>
      )}
      <MotionConfig reducedMotion="user">
        <div className="flow-root [clip-path:inset(-0.25rem_-100vmax_-100vmax)] has-[[data-miniboard]:is(:hover,:focus-visible)]:[clip-path:none]">
          <motion.div layout transition={{ duration: 0.3, ease: 'easeInOut' }} data-testid="page-slot">
            {form && <div className={stepper ? 'mt-2.5 mb-2.5' : 'mt-2.5'}>{form}</div>}
            {stepper}
            {meta && <Meta className={stepper ? 'mt-2' : 'mt-1'} items={meta} />}
            {extra}
            {crew}
            <Tiles tiles={tiles} className="mt-2 border-t border-line pt-2.5" />
          </motion.div>
        </div>
      </MotionConfig>
    </>
  )
  const fold = !panel && band?.toggle && <FoldLine folded={folded} toggle={band.toggle} />
  const hero = (
    <div
      ref={root}
      data-hero
      data-page-block={band ? 'hero' : undefined}
      data-own-keys={band ? 'ArrowUp ArrowDown ArrowLeft ArrowRight Enter NumpadEnter Space Escape' : undefined}
      className={BAND}
    >
      {deep && !band && <Halo tone={tone} place={panel ? undefined : 'left'} />}
      <Signals beats={beats} root={root} onPose={posed} still={calm} />
      {panel ? (
        <div className="relative p-3">
          {scene}
          <div aria-hidden className="h-1" />
          {text}
        </div>
      ) : (
        <CrewSlot.Provider value={crewAt}>
          <div ref={box}>
            {folded ? (
              row()
            ) : (
              <div className={BAND_PAD}>
                <div className={TWO_COLUMNS}>
                  <div data-enter className={clsx('min-w-0', level && '-mt-2')}>
                    {head}
                    {text}
                    <div ref={setCrewAt} />
                  </div>
                  <BigScene.Provider value={band ? 'low' : 'tall'}>
                    <div className="order-first min-w-0 self-stretch">
                      {band && <BarSlot take={band.slot} />}
                      {band ? (
                        <div data-enter className="relative">
                          {deep && <Halo tone={tone} place="scene" />}
                          {scene}
                        </div>
                      ) : (
                        scene
                      )}
                    </div>
                  </BigScene.Provider>
                </div>
              </div>
            )}
          </div>
        </CrewSlot.Provider>
      )}
    </div>
  )
  return (
    <>
      {hero}
      {fold && (lineAt === undefined ? fold : lineAt && createPortal(fold, lineAt))}
    </>
  )
}
