import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react'
import clsx from 'clsx'
import { AnimatePresence, MotionConfig, motion } from 'motion/react'

import { NowDot, type Flash, type HeroBeat } from '../app/nav-marks'
import { Meta } from '../rows/parts'
import { Actions, type ActList } from '../ui/menu'
import { usePanel } from '../lib/route'
import { awaySay } from './away'
import { Signals, useAskTurn } from './beats'
import { Halo } from './halo'
import { HomeZone, Scene, type SceneAct } from './scene'
import { Spots, type Face, type Say } from './spots'

import type { DeckLine } from '../api/web'
import type { Now } from '../lib/board'
import type { Tone } from '../lib/types'

export const Pop = ({ i = 0, children }: { i?: number; children: ReactNode }) => (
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
  'inline-flex items-center gap-1.5 h-7 px-2.5 rounded-lg border text-[12px] font-medium whitespace-nowrap cursor-pointer transition-colors'

// A square icon-only title button; the caller adds its border colours and the text as title and aria-label.
export const headIcon =
  'inline-flex size-7 items-center justify-center rounded-lg border text-[12px] font-medium cursor-pointer transition-colors'

export const headPressed =
  'border-line bg-panel hover:bg-hover aria-pressed:border-accent aria-pressed:bg-accent/15 aria-pressed:text-accent'

const HERO_W = 430
const TITLE_BUTTONS = 3

type HeroProps = {
  act: SceneAct
  // The roster role whose nick, title and job the mascot's tip shows.
  who?: string
  // Drawn in the pose tone: the hero's, or a beat's or a new your-move row's for a moment.
  mascot: (size: number, tone: Tone) => ReactNode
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
  band?: boolean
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

// The one hero of every page that has one: scene, title line, act line, then the page's slot, the only part that grows.
export function Hero({
  act,
  who,
  mascot,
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
  band: bandAsked,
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
  tiles,
  since,
}: HeroProps) {
  const panel = usePanel()
  const root = useRef<HTMLDivElement>(null)
  const [lit, setLit] = useState(!!litAtStart)
  const [react, setReact] = useState<{ tone: Tone }>()
  const turned = useAskTurn(root, still)
  const line = useDeckLine(deck)
  const pose = react?.tone ?? (turned ? 'you' : tone)
  const posed = useCallback((kind: Flash) => setReact({ tone: kind === 'ok' ? 'done' : 'fail' }), [])
  useEffect(() => {
    if (!react) return
    const t = setTimeout(() => setReact(undefined), REACT_MS)
    return () => clearTimeout(t)
  }, [react])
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
      node: <Spots spots={[]} say={{ ...awaySay(who ?? ''), tone: 'idle', ...(line && { sub: awayFact(line) }) }} />,
      line: act.line,
    }
  const reason = off ? (offTip ?? 'off · turn on in its feature') : 'back when work comes'
  const said = (gone || off) && (act.line == null || act.line === false || act.line === '') ? reason : act.line
  const band = bandAsked ?? panel
  return (
    <div ref={root} data-hero className={clsx('relative overflow-hidden', band ? 'border-b border-line' : 'card')}>
      {deep && <Halo tone={tone} />}
      <Signals beats={beats} root={root} onPose={posed} still={still} />
      <div className="relative p-3" style={{ maxWidth: HERO_W }}>
        <Scene
          act={shown}
          home={
            <HomeZone
              who={who}
              mascot={mascot}
              tone={pose}
              icons={icons}
              guests={guests}
              expert={expert}
              away={away}
              off={off}
              offTip={offTip}
              lit={lit}
              onLit={() => setLit(v => !v)}
              onPoke={line?.next}
            />
          }
        />
        <div aria-hidden className="h-1" />
        {!untitled && (
          <div className="flex items-center gap-1.5 text-[14px] font-semibold">
            <div
              className={clsx('min-w-0 truncate', bare ? 'flex-1' : 'max-w-[60%] shrink-0')}
              title={typeof title === 'string' ? title : undefined}
            >
              {title}
            </div>
            {!bare && (
              <NowDot now={gone || off ? 'sleep' : (now ?? (tone === 'work' ? 'busy' : 'sleep'))} loop={loop} />
            )}
            {!bare && (gone || state) && (
              <span
                title={!gone && typeof state === 'string' ? state : undefined}
                className={clsx(
                  't-' + (gone ? 'idle' : tone),
                  'tone min-w-0 shrink-[999] truncate text-[12px] font-medium whitespace-nowrap',
                )}
              >
                {gone ? 'away' : state}
              </span>
            )}
            {note && <span className="min-w-0 truncate text-[11.5px] font-normal text-mute">{note}</span>}
            <div className="ml-auto flex flex-none items-center gap-1.5" data-testid="title-buttons">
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
              'h-[18px] text-[12.5px] leading-[18px]',
              since ? 'flex min-w-0 items-baseline gap-1' : 'truncate',
              act.tone ? 't-' + act.tone + ' tone' : 'text-mute',
            )}
          >
            {since ? (
              <>
                <span className="min-w-0 truncate">{said}</span>
                <span className="shrink-0 text-mute">·</span>
                <span className="shrink-0 text-[11px] text-faint">{since}</span>
              </>
            ) : (
              said
            )}
          </div>
        )}
        <MotionConfig reducedMotion="user">
          <motion.div layout transition={{ duration: 0.3, ease: 'easeInOut' }} data-testid="page-slot">
            {form && <div className={stepper ? 'mt-2.5 mb-2.5' : 'mt-2.5'}>{form}</div>}
            {stepper}
            {meta && <Meta className={stepper ? 'mt-2' : 'mt-1'} items={meta} />}
            {extra}
            <Tiles tiles={tiles} className="mt-2 border-t border-line pt-2.5" />
          </motion.div>
        </MotionConfig>
      </div>
    </div>
  )
}
