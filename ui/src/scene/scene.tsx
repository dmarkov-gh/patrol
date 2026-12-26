import clsx from 'clsx'
import {
  Check,
  Flag,
  Hand,
  Laptop,
  Mail,
  MousePointer2,
  Package,
  Presentation,
  Search,
  X,
  Zap,
  type LucideIcon,
} from 'lucide-react'
import { AnimatePresence, motion, useIsPresent, useReducedMotion } from 'motion/react'
import {
  useContext,
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useReducer,
  useRef,
  useState,
  type CSSProperties,
  type ReactNode,
} from 'react'

import { useBefore } from '../lib/before'
import { memberTip } from '../lib/roster'
import { usePanel } from '../lib/route'
import { noteUpdate } from '../lib/update-trail'
import { AwayScene } from './away'
import { BulbScene } from './bulb'
import { LiveCritter } from './live-critter'
import { BigScene, Crowd, roomOf, SpotCell, type Face } from './spots'

import type { Tone } from '../lib/types'

type ActKind =
  | 'planner'
  | 'steward-start'
  | 'steward'
  | 'query'
  | 'idle'
  | 'wrap'
  | 'sage'
  | 'review'
  | 'design'
  | 'code'
  | 'duty'
  | 'you'
  | 'wait'
  | 'rail'
  | 'row'
  | 'stations'
  | 'alone'
  | 'node'

type StationWork = {
  key: string
  label: string
  icon: LucideIcon
  text: string
  partners?: ({ id: string; node: (size: number) => ReactNode } & Hit)[]
}

type SceneStation = {
  key: string
  label: string
  icon: LucideIcon
  paused?: boolean
}

export type RailTone = 'idle' | 'work' | 'done' | 'fail' | 'you'

export type RailStation = {
  key: string
  label: string
  sub?: string
  icon: LucideIcon
  tone: RailTone
}

type Rail = {
  stations: RailStation[]
  at: number
  travel?: boolean
  token?: LucideIcon
}

type Hit = { open?: () => void; tip?: string }

export type SceneAct = {
  kind: ActKind
  id?: string
  partner?: ReactNode
  // A page's own scene, drawn as is.
  node?: ReactNode
  partners?: ({ id: string; node: ReactNode; busy?: boolean } & Hit)[]
  rail?: Rail
  more?: number
  text?: string
  flag?: string
  stations?: SceneStation[]
  work?: StationWork[]
  sub?: string
  jobs?: SceneJob[]
  icon?: LucideIcon
  line?: ReactNode
  tone?: RailTone // the line's tone; mute when unset
  title?: string
  open?: () => void
  tip?: string
}

const PARTNER = 52
const loop = (duration: number, extra: object = {}) => ({
  duration,
  repeat: Infinity,
  ease: 'easeInOut' as const,
  ...extra,
})

function useBox<T extends HTMLElement>() {
  const ref = useRef<T>(null)
  const [w, setW] = useState(0)
  const measured = useRef(0)
  useLayoutEffect(() => {
    const el = ref.current
    if (!el) return
    const measure = () => {
      if (el.clientWidth !== measured.current) noteUpdate('useBox')
      measured.current = el.clientWidth
      setW(el.clientWidth)
    }
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    measure()
    return () => ro.disconnect()
  }, [])
  return [ref, w] as const
}

const Bubble = ({ children, className }: { children: ReactNode; className?: string }) => (
  <span
    className={clsx(
      'block max-w-full truncate rounded-xl border border-line bg-raised px-2.5 py-0.5 text-meta leading-[18px] shadow-sm',
      className,
    )}
  >
    {children}
  </span>
)

const Lane = ({ children, bubble }: { children?: ReactNode; bubble?: ReactNode }) => (
  <div className="relative h-full min-w-0 flex-1">
    <span className="absolute inset-x-1 top-[72%] border-t border-dashed border-line" />
    {bubble && <div className="absolute inset-x-1 top-3 flex justify-center">{bubble}</div>}
    {children}
  </div>
)

const Partner = ({
  children,
  from = 18,
  hit,
  hat,
}: {
  children: ReactNode
  from?: number
  hit?: Hit
  hat?: boolean
}) => {
  const props = {
    initial: { opacity: 0, x: from, scale: 0.8 },
    animate: { opacity: 1, x: 0, scale: 1, transition: { type: 'spring' as const, bounce: 0.4, duration: 0.7 } },
    style: { minWidth: PARTNER },
  }
  if (!hit?.open)
    return (
      <motion.div {...props} className="flex flex-none items-center justify-center">
        {children}
      </motion.div>
    )
  return (
    <motion.button
      {...props}
      type="button"
      onClick={hit.open}
      title={hit.tip}
      aria-label={hit.tip}
      className={`flex flex-none cursor-pointer items-center justify-center rounded-lg focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none ${hat ? '-mt-2.5 pt-2.5' : ''}`}
    >
      {children}
    </motion.button>
  )
}

function Flyer({ w, dir = 1, times = Infinity, still }: { w: number; dir?: 1 | -1; times?: number; still?: boolean }) {
  const calm = useReducedMotion()
  if (still)
    return (
      <span className="absolute top-[72%] left-1 -mt-[22px] text-work" aria-hidden>
        <Mail className="size-5" strokeWidth={2} />
      </span>
    )
  const span = Math.max(w - 24, 0)
  const from = dir > 0 ? 0 : span
  const to = dir > 0 ? span : 0
  return (
    <motion.span
      className="absolute top-[72%] left-1 -mt-[22px] text-work"
      aria-hidden
      initial={false}
      animate={
        calm
          ? { x: span / 2, y: -6, opacity: 1 }
          : {
              x: [from, (from + to) / 2, to],
              y: [0, -12, 0],
              opacity: [0, 1, 1, 0],
              scale: [0.6, 1, 0.7],
              rotate: [-12, 6, 12],
            }
      }
      transition={
        calm
          ? { duration: 0 }
          : {
              ...loop(2.2, { repeatDelay: 0.5, repeat: times }),
              opacity: { ...loop(2.2, { repeatDelay: 0.5, repeat: times }), times: [0, 0.15, 0.85, 1], ease: 'linear' },
            }
      }
    >
      <Mail className="size-5" strokeWidth={2} />
    </motion.span>
  )
}

function Mail2({
  text,
  dir = 1,
  partner,
  flag,
  times,
  you,
  hit,
}: {
  text?: string
  dir?: 1 | -1
  partner: ReactNode
  flag?: string
  times?: number
  you?: boolean
  hit?: Hit
}) {
  const [ref, w] = useBox<HTMLDivElement>()
  return (
    <>
      <div ref={ref} className="relative h-full min-w-0 flex-1">
        <Lane bubble={text && <Bubble>{text}</Bubble>}>
          <Flyer w={w} dir={dir} times={times} still={you && !text} />
        </Lane>
      </div>
      <Partner hit={hit}>
        <div className="flex flex-col items-center gap-0.5">
          {flag && <Waving label={flag} />}
          {partner}
        </div>
      </Partner>
    </>
  )
}

function Waving({ label }: { label: string }) {
  const calm = useReducedMotion()
  return (
    <span
      className={clsx(
        !calm && 'flag-wave',
        't-work chip-t ring-t inline-flex h-[18px] items-center gap-1 rounded-md px-1.5 text-10h font-medium whitespace-nowrap',
      )}
    >
      <Flag className="size-3" />
      {label}
    </span>
  )
}

function Spark({ angle, delay }: { angle: number; delay: number }) {
  return (
    <span className="absolute top-1/2 left-1/2 size-0" style={{ transform: `rotate(${angle}deg)` }}>
      <motion.span
        className="absolute -ml-px h-[5px] w-[2px] rounded-full bg-work"
        initial={{ x: 12, opacity: 0 }}
        animate={{ x: [12, 22], opacity: [0, 1, 0] }}
        transition={loop(1.1, { delay, ease: 'easeOut' })}
      />
    </span>
  )
}

function Start({ partner }: { partner: ReactNode }) {
  const calm = useReducedMotion()
  return (
    <>
      <Lane>
        <span className="absolute inset-x-1 top-[72%] h-px origin-left bg-work" />
        <motion.span
          className="absolute inset-x-1 top-[72%] h-px origin-left bg-work"
          initial={{ scaleX: 0 }}
          animate={calm ? { scaleX: 1 } : { scaleX: [0, 1, 1], opacity: [1, 1, 0] }}
          transition={loop(1.8, { ease: 'easeOut', times: [0, 0.6, 1] })}
        />
      </Lane>
      <div className="relative flex-none" style={{ width: PARTNER + 12 }}>
        <motion.div
          className="absolute inset-0 flex items-center justify-center"
          initial={{ scale: 0.2, opacity: 0 }}
          animate={{ scale: 1, opacity: 1, transition: { type: 'spring', bounce: 0.6, duration: 0.8 } }}
        >
          {partner}
        </motion.div>
        <span className="absolute top-[30%] left-[-6px] size-0">
          <motion.span
            className="absolute -mt-3 -ml-3 flex size-6 items-center justify-center rounded-full bg-work text-bg"
            initial={{ scale: 0 }}
            animate={calm ? { scale: 1 } : { scale: [0, 1.25, 1, 1, 0], rotate: [-20, 0, 0, 0, 0] }}
            transition={loop(1.8, { times: [0, 0.2, 0.3, 0.8, 1], repeatDelay: 0.3 })}
          >
            <Zap className="size-3.5" fill="currentColor" />
          </motion.span>
          {!calm && [0, 60, 120, 180, 240, 300].map((a, n) => <Spark key={a} angle={a} delay={0.2 + n * 0.02} />)}
        </span>
      </div>
    </>
  )
}

function Thought({ text, partner, hit }: { text?: string; partner: ReactNode; hit?: Hit }) {
  const calm = useReducedMotion()
  return (
    <>
      <Lane bubble={text && <Bubble>{text}</Bubble>}>
        {[0, 1, 2].map(n => (
          <motion.span
            key={n}
            className="absolute rounded-full border border-claude bg-claude/25"
            aria-hidden
            style={{ left: `${22 + n * 22}%`, top: `${74 - n * 12}%`, width: 5 + n * 3, height: 5 + n * 3 }}
            initial={false}
            animate={calm ? { opacity: 1 } : { opacity: [0.15, 1, 0.15], y: [4, -2, 4], scale: [0.8, 1.1, 0.8] }}
            transition={calm ? { duration: 0 } : loop(1.8, { delay: n * 0.3 })}
          />
        ))}
      </Lane>
      <Partner hit={hit} hat>
        {partner}
      </Partner>
    </>
  )
}

function Design({ partner, text, hit }: { partner: ReactNode; text?: string; hit?: Hit }) {
  const [ref, w] = useBox<HTMLDivElement>()
  const calm = useReducedMotion()
  const span = Math.max(w - 40, 0)
  return (
    <>
      <div ref={ref} className="relative h-full min-w-0 flex-1">
        {text && (
          <div className="absolute inset-x-1 top-3 flex justify-center">
            <Bubble>{text}</Bubble>
          </div>
        )}
        <div
          className={clsx(
            'absolute inset-x-2 flex flex-col gap-[5px] rounded-md border border-line p-[5px]',
            text ? 'top-[44%]' : 'top-[22%]',
          )}
          aria-hidden
        >
          <span className="h-[5px] w-full rounded-sm bg-line" />
          {[
            [34, 58],
            [58, 34],
          ].map((r, n) => (
            <span key={n} className="flex gap-[5px]">
              {r.map((p, m) => (
                <span key={m} className="h-[9px] rounded-sm border border-line" style={{ width: p + '%' }} />
              ))}
            </span>
          ))}
        </div>
        <motion.span
          className={clsx('absolute left-1 text-work', text ? 'top-[50%]' : 'top-[28%]')}
          initial={false}
          animate={calm ? { x: span / 2 } : { x: [0, span, span * 0.4, 0], y: [0, 8, 18, 0] }}
          transition={calm ? { duration: 0 } : loop(3.6, { repeatType: 'reverse' })}
        >
          <MousePointer2 className="size-[18px]" strokeWidth={2.2} />
        </motion.span>
      </div>
      <Partner hit={hit}>{partner}</Partner>
    </>
  )
}

function Scan({ partner, text, hit }: { partner: ReactNode; text?: string; hit?: Hit }) {
  const [ref, w] = useBox<HTMLDivElement>()
  const calm = useReducedMotion()
  const span = Math.max(w - 30, 0)
  return (
    <>
      <div ref={ref} className="relative h-full min-w-0 flex-1">
        {text && (
          <div className="absolute inset-x-1 top-3 flex justify-center">
            <Bubble>{text}</Bubble>
          </div>
        )}
        <div
          className={clsx('absolute inset-x-2 flex flex-col gap-[7px]', text ? 'top-[46%]' : 'top-[28%]')}
          aria-hidden
        >
          {[88, 62, 76, 48].map((p, n) => (
            <span key={n} className="h-[3px] rounded-full bg-line" style={{ width: p + '%' }} />
          ))}
        </div>
        <motion.span
          className={clsx('absolute left-0 text-work', text ? 'top-[40%]' : 'top-[22%]')}
          initial={false}
          animate={calm ? { x: span / 2 } : { x: [0, span], y: [0, 6, -2, 4, 0], rotate: [-10, 12, -8, 10, -10] }}
          transition={
            calm
              ? { duration: 0 }
              : {
                  ...loop(2.8, { repeatType: 'reverse' }),
                  y: loop(1.4, { repeatType: 'reverse' }),
                  rotate: loop(1.4, { repeatType: 'reverse' }),
                }
          }
        >
          <Search className="size-[22px]" strokeWidth={2.2} />
        </motion.span>
      </div>
      <Partner hit={hit}>{partner}</Partner>
    </>
  )
}

function Typing({ partners, more }: { partners: SceneAct['partners']; more?: number }) {
  const calm = useReducedMotion()
  const [ref, w] = useBox<HTMLDivElement>()
  const span = Math.max(w - 20, 0)
  return (
    <>
      <div ref={ref} className="relative h-full min-w-0 flex-1">
        <Lane>
          {[0, 1, 2].map(n => (
            <motion.span
              key={n}
              className="absolute top-[72%] left-1 -mt-[2px] h-1 w-3 rounded-full bg-work"
              initial={false}
              animate={calm ? { opacity: 0.8, x: 20 + n * 24 } : { x: [0, span], opacity: [0, 1, 1, 0] }}
              transition={calm ? { duration: 0 } : { duration: 1.6, repeat: Infinity, delay: n * 0.5, ease: 'easeIn' }}
            />
          ))}
        </Lane>
      </div>
      <div className="flex flex-none items-end gap-1">
        <AnimatePresence initial>
          {partners?.map(({ id, node, open, tip }, n) => {
            const body = (
              <>
                {node}
                <motion.span
                  className="-mt-1 text-work"
                  animate={calm ? undefined : { opacity: [0.45, 1, 0.55, 1] }}
                  transition={loop(0.9, { delay: n * 0.2 })}
                >
                  <Laptop className="size-4" />
                </motion.span>
              </>
            )
            return (
              <motion.div
                key={id}
                initial={{ opacity: 0, y: 12, scale: 0.7 }}
                animate={{ opacity: 1, y: 0, scale: 1, transition: { type: 'spring', bounce: 0.5, delay: n * 0.1 } }}
                className="relative flex flex-col items-center"
              >
                {open ? (
                  <button
                    type="button"
                    onClick={open}
                    title={tip}
                    aria-label={tip}
                    className="flex cursor-pointer flex-col items-center rounded-lg focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none"
                  >
                    {body}
                  </button>
                ) : (
                  body
                )}
              </motion.div>
            )
          })}
        </AnimatePresence>
        {!!more && <span className="mb-1 font-mono text-time text-mute">+{more}</span>}
      </div>
    </>
  )
}

export function YouPartner({ count, still }: { count?: number; still?: boolean } = {}) {
  const calm = useReducedMotion() || still
  return (
    <span
      className={clsx(
        'relative flex size-[52px] items-center justify-center rounded-full',
        still ? 'bg-raised text-faint' : 't-you chip-t ring-t',
      )}
    >
      {!calm && <span className="ring-out absolute inset-0 rounded-full border-2 border-you" aria-hidden />}
      <span className={calm ? undefined : 'hand-wiggle'}>
        <Hand className="size-6" />
      </span>
      {count !== undefined && (
        <span
          className={clsx(
            'absolute -top-1.5 -right-1.5 flex h-5 min-w-5 items-center justify-center rounded-full px-1 text-time font-semibold tabular-nums',
            still ? 'border border-line bg-raised text-mute' : 'bg-you text-white',
          )}
        >
          {count}
        </span>
      )}
    </span>
  )
}

function Zzz() {
  const calm = useReducedMotion()
  return (
    <div className="relative h-full min-w-0 flex-1" aria-hidden>
      {[0, 1, 2].map(n => (
        <motion.span
          key={n}
          className="absolute font-mono font-semibold text-faint"
          style={{ left: `${38 + n * 9}%`, top: '52%', fontSize: 11 + n * 3 }}
          initial={{ opacity: 0 }}
          animate={
            calm ? { opacity: 0.6, y: -8 - n * 10 } : { opacity: [0, 1, 1, 0], y: [0, -8, -18, -28], x: [0, 3, 5, 8] }
          }
          transition={calm ? { duration: 0 } : loop(2.6, { delay: n * 0.8, ease: 'linear', times: [0, 0.25, 0.7, 1] })}
        >
          z
        </motion.span>
      ))}
    </div>
  )
}

const NODE = 36
const HALF = 40

function RailNode({ s }: { s: RailStation }) {
  const calm = useReducedMotion()
  let Mark = s.icon
  if (s.tone === 'done') Mark = Check
  else if (s.tone === 'fail') Mark = X
  return (
    <div className="absolute top-3 flex flex-col items-center" style={{ width: HALF * 2 }}>
      <span
        className={clsx(
          'ring-t relative flex items-center justify-center rounded-full',
          s.tone === 'idle' ? 'border border-line bg-raised text-faint' : ['chip-t', 't-' + s.tone],
        )}
        style={{ width: NODE, height: NODE }}
      >
        {s.tone === 'work' && !calm && (
          <motion.span
            className="absolute inset-0 rounded-full border-2 border-work"
            aria-hidden
            initial={{ scale: 1, opacity: 0.7 }}
            animate={{ scale: 1.5, opacity: 0 }}
            transition={{ duration: 1.3, repeat: Infinity, ease: 'easeOut' }}
          />
        )}
        <motion.span
          key={s.tone}
          initial={{ scale: 0.5 }}
          animate={{ scale: 1, transition: { type: 'spring', bounce: 0.6 } }}
        >
          <Mark className="size-4" strokeWidth={s.tone === 'done' || s.tone === 'fail' ? 3 : 2} />
        </motion.span>
      </span>
      <span className="mt-1 max-w-full truncate text-time leading-[14px]">{s.label}</span>
      <span className="h-3 max-w-full truncate font-mono text-10 leading-3 text-faint">{s.sub}</span>
    </div>
  )
}

function RailAct({ rail }: { rail: Rail }) {
  const calm = useReducedMotion()
  const [ref, w] = useBox<HTMLDivElement>()
  const { stations, at, travel, token: Token = Package } = rail
  const last = stations.length - 1
  const span = Math.max(w - HALF * 2, 0)
  const cx = (i: number) => HALF + (last ? (span * i) / last : 0)
  const GAP = NODE / 2 + 14
  const rest = at % 1 ? cx(at) : cx(at) + (at < last ? GAP : -GAP)
  const from = cx(at) + GAP - 10
  const to = cx(Math.min(at + 1, last)) - GAP - 10
  const top = 12 + NODE / 2 - 10
  return (
    <div ref={ref} className="relative h-full min-w-0 flex-1">
      <span
        className="absolute border-t border-dashed border-line"
        style={{ left: HALF, right: HALF, top: 12 + NODE / 2 }}
      />
      {w > 0 &&
        stations.map((s, i) => (
          <div key={s.key} className="absolute inset-y-0" style={{ left: cx(i) - HALF, width: HALF * 2 }}>
            <RailNode s={s} />
          </div>
        ))}
      {w > 0 && at >= 0 && (
        <motion.span
          className="absolute left-0 flex size-5 items-center justify-center rounded-md bg-work text-bg shadow-sm"
          style={{ top }}
          aria-hidden
          initial={false}
          animate={
            travel && !calm
              ? { x: [from, to, to], opacity: [0, 1, 0], scale: [0.7, 1, 0.8] }
              : { x: travel ? (from + to) / 2 : rest - 10, opacity: 1, scale: 1 }
          }
          transition={
            travel && !calm
              ? { duration: 1.8, repeat: Infinity, ease: 'easeInOut', times: [0, 0.8, 1], repeatDelay: 0.3 }
              : { type: 'spring', bounce: 0.3, duration: 0.7 }
          }
        >
          <Token className="size-3" strokeWidth={2.4} />
        </motion.span>
      )}
    </div>
  )
}

function CritterRow({ partners, more }: { partners: SceneAct['partners']; more?: number }) {
  const calm = useReducedMotion()
  return (
    <div className="relative h-full min-w-0 flex-1">
      <span className="absolute inset-x-1 top-[78%] border-t border-dashed border-line" />
      <div className="absolute inset-x-0 bottom-[calc(20%-2px)] flex items-end justify-end gap-1">
        <AnimatePresence initial>
          {partners?.map(({ id, node, busy, open, tip }, n) => {
            const badge = busy && (
              <motion.span
                className="absolute right-0.5 bottom-0.5 text-work"
                animate={calm ? undefined : { opacity: [0.45, 1, 0.55, 1] }}
                transition={loop(0.9, { delay: n * 0.2 })}
              >
                <Laptop className="size-3.5" />
              </motion.span>
            )
            return (
              <motion.div
                key={id}
                layout="position"
                initial={{ opacity: 0, y: 12, scale: 0.7 }}
                exit={{ opacity: 0, scale: 0.8, transition: { duration: 0.15 } }}
                animate={{ opacity: 1, y: 0, scale: 1, transition: { type: 'spring', bounce: 0.5, delay: n * 0.07 } }}
                className="relative flex-none"
              >
                {open ? (
                  <button
                    type="button"
                    onClick={open}
                    title={tip}
                    aria-label={tip}
                    className="relative block cursor-pointer rounded-lg p-0.5 pr-1.5 pb-1.5 focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none"
                  >
                    {node}
                    {badge}
                  </button>
                ) : (
                  <div className="relative p-0.5 pr-1.5 pb-1.5">
                    {node}
                    {badge}
                  </div>
                )}
              </motion.div>
            )
          })}
        </AnimatePresence>
        {!!more && <span className="mb-1 font-mono text-time text-mute">+{more}</span>}
      </div>
    </div>
  )
}

function Ring({ icon: Icon }: { icon: LucideIcon }) {
  const calm = useReducedMotion()
  const [ref, w] = useBox<HTMLDivElement>()
  const span = Math.max(w - 14, 0)
  return (
    <>
      <div ref={ref} className="relative h-full min-w-0 flex-1">
        <Lane>
          {[0, 1].map(n => (
            <motion.span
              key={n}
              className="absolute top-[72%] left-1 -mt-[3px] size-1.5 rounded-full bg-work"
              initial={false}
              animate={calm ? { x: 30 + n * 30, opacity: 1 } : { x: [0, span], opacity: [0, 1, 1, 0] }}
              transition={
                calm ? { duration: 0 } : { duration: 1.5, repeat: Infinity, delay: n * 0.75, ease: 'easeInOut' }
              }
            />
          ))}
        </Lane>
      </div>
      <Partner>
        <span className="relative flex size-[52px] items-center justify-center rounded-full bg-raised text-work">
          <svg viewBox="0 0 52 52" className="absolute inset-0 -rotate-90" aria-hidden>
            <circle cx="26" cy="26" r="23" fill="none" strokeWidth="3" className="stroke-line" />
            <motion.circle
              cx="26"
              cy="26"
              r="23"
              fill="none"
              strokeWidth="3"
              strokeLinecap="round"
              className="stroke-work"
              initial={{ pathLength: 0 }}
              animate={calm ? { pathLength: 0.6 } : { pathLength: [0, 1, 1], opacity: [1, 1, 0] }}
              transition={{ ...loop(2.6, { times: [0, 0.8, 1], ease: 'easeOut' }), duration: calm ? 0 : 2.6 }}
            />
          </svg>
          <Icon className="size-5" />
        </span>
      </Partner>
    </>
  )
}

export type SceneJob = {
  key: string
  label: string
  icon: LucideIcon
  state: string
}

const MIN_SHOWN = 1200
const FLASH = 600
const MAX_CELLS = 6

type Phase = 'run' | 'ok' | 'fail'
type Chip = {
  id: string
  job: SceneJob
  phase: Phase
  since: number
}
type Pos = {
  dx: number
  dy: number
}

// Chips both shown keep their slot; a chip that left is replaced by one that enters. Slots stop at `cap`.
function assign(prev: (string | null)[], want: string[], cap: number): (string | null)[] {
  const next = prev.slice(0, cap).map(id => (id && want.includes(id) ? id : null))
  const enter = want.filter(id => !next.includes(id))
  for (const id of enter) {
    const hole = next.indexOf(null)
    if (hole >= 0) next[hole] = id
    else next.push(id)
  }
  while (next.length && next[next.length - 1] === null) next.pop()
  return next
}

const cell = (slot: number, one?: boolean) =>
  one ? { gridColumn: 1, gridRow: slot + 1 } : { gridColumn: (slot % 2) + 1, gridRow: Math.floor(slot / 2) + 1 }
// Two 116px chips, their gap and the packets' lane on the left.
const NARROW_QUERY = 2 * 116 + 3 + 20

function Idle({ stations }: { stations: SceneStation[] }) {
  const panel = usePanel()
  return (
    <div className="flex h-full min-w-0 flex-1 items-center justify-end">
      <div className={clsx('grid gap-x-3 gap-y-1.5', panel ? 'grid-cols-5' : 'grid-cols-3')}>
        {stations.map(({ key, label, icon: Icon, paused }) => {
          return (
            <span
              key={key}
              title={label}
              className={clsx(
                'inline-flex items-center gap-1 text-meta leading-[18px] text-faint',
                paused && 'opacity-50',
              )}
            >
              <Icon className="size-3.5 flex-none" />
              {!panel && <span className="truncate">{label}</span>}
            </span>
          )
        })}
      </div>
    </div>
  )
}

function packetVars(dx: number, dy: number, n: number): CSSProperties & Record<'--dx' | '--dy', string> {
  return { '--dx': `${dx}px`, '--dy': `${dy}px`, animationDelay: `${n * 0.4}s` }
}

function Packets({ pos, calm }: { pos: Pos; calm: boolean }) {
  const { dx, dy } = pos
  return (
    <span className="pointer-events-none absolute top-1/2 left-1 size-0" aria-hidden>
      {[0, 1, 2].map(n =>
        calm ? (
          <span
            key={n}
            className="absolute -mt-[3px] -ml-[3px] size-1.5 rounded-full bg-work opacity-80"
            style={{ transform: `translate(${dx * (0.3 + n * 0.25)}px, ${dy * (0.3 + n * 0.25)}px)` }}
          />
        ) : (
          <span key={n} className="packet-x absolute" style={packetVars(dx, dy, n)}>
            <span
              className="packet-y absolute -mt-[3px] -ml-[3px] size-1.5 rounded-full bg-work"
              style={{ animationDelay: `${n * 0.4}s` }}
            />
          </span>
        ),
      )}
    </span>
  )
}

const CHIP_TONE: Record<Phase, string> = { run: 't-work chip-t', ok: 't-done chip-t', fail: 't-fail chip-t' }

function QueryChip({
  chip,
  slot,
  one,
  setRef,
}: {
  chip: Chip
  slot: number
  one?: boolean
  setRef: (el: HTMLElement | null) => void
}) {
  const calm = useReducedMotion()
  const {
    job: { label, icon },
    phase,
  } = chip
  let Mark = icon
  if (phase === 'ok') Mark = Check
  else if (phase === 'fail') Mark = X
  const present = useIsPresent()
  return (
    <motion.span
      ref={setRef}
      layout={present ? 'position' : false}
      style={cell(slot, one)}
      transition={{ layout: { duration: 0.15, ease: 'easeOut' } }}
      initial={{ opacity: 0, scale: 0.85 }}
      animate={{ opacity: 1, scale: 1, transition: { duration: 0.15, ease: 'easeOut' } }}
      exit={{ opacity: 0, scale: 0.85, transition: { duration: 0.15 } }}
      className={clsx(
        'ring-t relative inline-flex h-5 w-[116px] max-w-full items-center gap-1 overflow-hidden rounded-md px-1.5 text-time',
        CHIP_TONE[phase],
      )}
    >
      <motion.span
        key={phase}
        className="flex-none"
        initial={phase === 'run' ? false : { scale: 0.4 }}
        animate={{ scale: 1, transition: { type: 'spring', bounce: 0.6 } }}
      >
        <Mark className="size-3" strokeWidth={phase === 'run' ? 2 : 3} />
      </motion.span>
      <span className="truncate">{label}</span>
      {phase === 'run' && !calm && (
        <motion.span
          className="pointer-events-none absolute inset-y-0 left-0 w-8 -skew-x-12 bg-gradient-to-r from-transparent via-work/30 to-transparent"
          aria-hidden
          initial={{ x: -40 }}
          animate={{ x: 130 }}
          transition={{ duration: 1.1, repeat: Infinity, repeatDelay: 0.3, ease: 'easeInOut' }}
        />
      )}
    </motion.span>
  )
}

type ChipAction =
  | { type: 'run'; job: SceneJob; since: number; id: string }
  | { type: 'end'; job: SceneJob; phase: Phase }
  | { type: 'drop'; key: string }

function chipsReducer(chips: Record<string, Chip>, a: ChipAction): Record<string, Chip> {
  switch (a.type) {
    case 'run':
      return { ...chips, [a.job.key]: { id: a.id, job: a.job, phase: 'run', since: a.since } }
    case 'end': {
      const cur = chips[a.job.key]
      return cur ? { ...chips, [a.job.key]: { ...cur, job: a.job, phase: a.phase } } : chips
    }
    case 'drop': {
      const { [a.key]: _, ...rest } = chips
      return rest
    }
  }
}

export function Query({ jobs }: { jobs: SceneJob[] }) {
  const calm = useReducedMotion()
  const layer = useRef<HTMLDivElement>(null)
  const els = useRef(new Map<string, HTMLElement>())
  const timers = useRef(new Map<string, number>())
  const seq = useRef(0)
  const [chips, dispatch] = useReducer(chipsReducer, {})
  const [pos, setPos] = useState<Record<string, Pos>>({})
  const [narrow, setNarrow] = useState(false)
  const spot = useContext(SpotCell)
  const cellsMax = spot ? 2 * Math.max(1, roomOf(spot.rows, 20, 3)) : MAX_CELLS

  const sync = useEffectEvent((jobs: SceneJob[]) => {
    const now = Date.now()
    const clear = (k: string) => {
      clearTimeout(timers.current.get(k))
      timers.current.delete(k)
    }
    for (const job of jobs) {
      const cur = chips[job.key]
      if (job.state === 'running') {
        if (!cur || cur.phase !== 'run') {
          clear(job.key)
          dispatch({ type: 'run', job, since: now, id: job.key + '#' + ++seq.current })
        } else clear(job.key)
      } else if (cur?.phase === 'run' && !timers.current.has(job.key)) {
        const phase: Phase = job.state === 'error' ? 'fail' : 'ok'
        const wait = Math.max(0, cur.since + MIN_SHOWN - now)
        timers.current.set(
          job.key,
          window.setTimeout(() => {
            dispatch({ type: 'end', job, phase })
            timers.current.set(
              job.key,
              window.setTimeout(() => {
                timers.current.delete(job.key)
                dispatch({ type: 'drop', key: job.key })
              }, FLASH),
            )
          }, wait),
        )
      }
    }
  })
  useEffect(() => sync(jobs), [jobs])

  useEffect(() => () => timers.current.forEach(t => clearTimeout(t)), [])

  const shown = Object.values(chips).sort(
    (a, b) => +(b.phase === 'run') - +(a.phase === 'run') || a.since - b.since || a.job.key.localeCompare(b.job.key),
  )
  // Too narrow for two chips and the packets' lane: one column of half as many.
  const one = narrow
  const most = one ? cellsMax / 2 : cellsMax
  const over = shown.length > most
  const cap = over ? most - 1 : most
  const want = shown.slice(0, cap)
  const hidden = shown.slice(want.length)
  const [held, setHeld] = useState<(string | null)[]>([])
  const slots = assign(
    held,
    want.map(c => c.id),
    cap,
  )
  if (slots.join() !== held.join()) setHeld(slots)
  const [peak, setPeak] = useState(0)
  const cells = over ? most : slots.length
  if (cells > peak) setPeak(cells)
  const rows = Math.min(cellsMax / 2, Math.ceil(Math.max(peak, cells) / (one ? 1 : 2)))
  const height = Math.max(30, rows * 20 + Math.max(0, rows - 1) * 3)
  const visible = slots.flatMap((id, slot) => {
    const chip = shown.find(c => c.id === id)
    return chip ? [{ chip, slot }] : []
  })
  const sig = visible.map(v => v.chip.id).join()

  const measure = () => {
    const el = layer.current
    if (!el) return
    noteUpdate('Query')
    setNarrow(el.clientWidth < NARROW_QUERY)
    const next: Record<string, Pos> = {}
    els.current.forEach((c, k) => {
      next[k] = {
        dx: Math.round(c.offsetLeft - 6),
        dy: Math.round(c.offsetTop + c.offsetHeight / 2 - el.clientHeight / 2),
      }
    })
    setPos(next)
  }
  useLayoutEffect(() => {
    const el = layer.current
    if (!el) return
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    measure()
    return () => ro.disconnect()
  }, [sig])

  return (
    <div
      ref={layer}
      className={clsx('relative flex h-full min-w-0 flex-1 items-center justify-end overflow-hidden', one && 'pl-5')}
    >
      <div
        style={{ height }}
        className={clsx('grid content-center gap-[3px]', one ? 'min-w-0 grid-cols-1' : 'grid-cols-2')}
      >
        <AnimatePresence initial={false} onExitComplete={measure}>
          {visible.map(({ chip, slot }) => (
            <QueryChip
              key={chip.id}
              chip={chip}
              slot={slot}
              one={one}
              setRef={el => {
                if (el) els.current.set(chip.id, el)
                else els.current.delete(chip.id)
              }}
            />
          ))}
        </AnimatePresence>
        {hidden.length > 0 && (
          <span
            style={cell(cap, one)}
            className="self-center font-mono text-time text-mute"
            title={hidden.map(c => c.job.label).join('\n')}
          >
            +{hidden.length}
          </span>
        )}
      </div>
      {visible
        .filter(v => v.chip.phase === 'run' && pos[v.chip.id])
        .map(v => (
          <Packets key={v.chip.id} pos={pos[v.chip.id]} calm={!!calm} />
        ))}
    </div>
  )
}

function StationBox({ w, big }: { w: StationWork; big: boolean }) {
  const Icon = w.icon
  return (
    <div className="flex min-w-0 flex-col gap-1 rounded-lg border border-line bg-raised/60 px-2 py-1.5">
      <span className="flex min-w-0 items-center gap-1.5 text-meta leading-[16px] text-mute">
        <Icon className="size-3.5 flex-none" />
        <span className="flex-none">{w.label}</span>
        <span className="truncate">· {w.text}</span>
      </span>
      {!!w.partners?.length && (
        <span className={clsx('flex items-end gap-1', big && 'justify-around')}>
          {w.partners.map(({ id, node, open, tip }) => {
            const body = node(big ? 44 : 28)
            return open ? (
              <button
                key={id}
                type="button"
                onClick={open}
                title={tip}
                aria-label={tip}
                className="cursor-pointer rounded-md focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none"
              >
                {body}
              </button>
            ) : (
              <span key={id}>{body}</span>
            )
          })}
        </span>
      )}
    </div>
  )
}

function Stations({ work }: { work: StationWork[] }) {
  const lone = work.length === 1
  return (
    <div className="grid min-w-0 grid-cols-2 gap-1.5">
      {work.map((w, n) => (
        <div key={w.key} className={clsx('min-w-0', (lone || (work.length === 3 && n === 2)) && 'col-span-2')}>
          <StationBox w={w} big={lone} />
        </div>
      ))}
    </div>
  )
}

function Alone({ text, sub }: { text?: string; sub?: string }) {
  return (
    <div className="flex min-w-0 flex-col justify-center gap-0.5 pl-2">
      <span className="text-15 font-medium text-you">{text}</span>
      {sub && <span className="truncate text-12 text-mute">{sub}</span>}
    </div>
  )
}

function Body({ act }: { act: SceneAct }) {
  const { kind, partner, text } = act
  if (kind === 'planner') return <Mail2 text={text} partner={partner} flag={act.flag} hit={act} />
  if (kind === 'you') return <Mail2 text={text} partner={partner} flag={act.flag} times={3} you hit={act} />
  if (kind === 'wait') return <Thought text={text} partner={partner} hit={act} />
  if (kind === 'rail') return act.rail ? <RailAct rail={act.rail} /> : null
  if (kind === 'row') return <CritterRow partners={act.partners ?? []} more={act.more} />
  if (kind === 'steward') return <Mail2 text={text} partner={partner} flag={act.flag} />
  if (kind === 'wrap') return <Mail2 text={text} dir={-1} partner={partner} />
  if (kind === 'steward-start') return <Start partner={partner} />
  if (kind === 'sage') return <Thought text={text} partner={partner} hit={act} />
  if (kind === 'review') return <Scan partner={partner} text={text} hit={act} />
  if (kind === 'design') return <Design partner={partner} text={text} hit={act} />
  if (kind === 'code') return <Typing partners={act.partners ?? []} more={act.more} />
  if (kind === 'duty') return <Ring icon={act.icon ?? Check} />
  if (kind === 'query') return <Query jobs={act.jobs ?? []} />
  if (kind === 'stations') return <Stations work={act.work ?? []} />
  if (kind === 'alone') return <Alone text={act.text} sub={act.sub} />
  if (kind === 'node') return act.node
  return act.stations ? <Idle stations={act.stations} /> : <Zzz />
}

const actKey = (a: SceneAct) => a.kind + (a.id ? ':' + a.id : '')

const SCENE_H = 188
export const BIG_H = { tall: 232, low: 200 }

// patrol's live robot stands a tenth over the 64px the other critters are drawn at.
const MASCOT = 64
const ROBOT = 70
const BIG = 1.3

type HomeProps = {
  // The roster role whose nick, title and job the critter's tip shows.
  who?: string
  mascot: (size: number, tone: Tone) => ReactNode
  // The tone the live critters pose by.
  tone: Tone
  icons?: ReactNode[]
  guests?: Face[]
  expert?: Face
  away?: boolean
  off?: 'not-live' | 'not-ready'
  offTip?: string
  // An off home zone's lamp, lit by its switch.
  lit?: boolean
  onLit?: () => void
  // Called on each poke of an away home zone's scene.
  onPoke?: () => void
  // A stand-in's tip and link, in place of the member's tip.
  stand?: { tip: string; href: string }
}

// A feature that is down: the bulb hangs unlit; its switch lights it in a lamp's own warm light, for show.
function Lamp({ tip, lit, onToggle }: { tip: string; lit: boolean; onToggle: () => void }) {
  return (
    <span className="relative flex h-full justify-center" title={tip}>
      {lit && (
        <span
          aria-hidden
          className="pointer-events-none absolute -top-12 left-1/2 size-40 -translate-x-1/2 rounded-full"
          style={{
            background: 'radial-gradient(closest-side, color-mix(in srgb, var(--you) 24%, transparent), transparent)',
          }}
        />
      )}
      <BulbScene lit={lit} onToggle={onToggle} scale={1.5} warm />
    </span>
  )
}
// The heroes whose critter is live: posed by the hero's tone, poked by a click. Away, off and before heroes are not.
const LIVE = new Set([
  'patrol',
  'steward',
  'foreman',
  'inspector',
  'planner',
  'chat',
  'review',
  'rollout',
  'scout',
  'kitten',
  'coder',
  'user',
  'editor',
  'architect',
  'scribe',
  'designer',
  'renovator',
  'mechanic',
  'guard',
  'keeper',
  'curator',
  'treasurer',
  'supervisor',
])
const GUESTS_CENTER_MAX = 2
const GUEST_CENTER = 20

// The critter's own zone, the critter centred on both axes: state icons top-right, guests and an expert along the bottom.
export function HomeZone({
  who,
  mascot,
  tone,
  icons,
  guests,
  expert,
  away,
  off,
  offTip,
  lit,
  onLit,
  onPoke,
  stand,
}: HomeProps) {
  const before = useBefore()
  const live = LIVE.has(who ?? '') && !stand && !away && !off && !before
  const scale = useContext(BigScene) ? BIG : 1
  const size = Math.round((live && who === 'patrol' ? ROBOT : MASCOT) * scale)
  let body: ReactNode
  if (off) body = <Lamp tip={offTip ?? off.replace('-', ' ')} lit={!!lit} onToggle={() => onLit?.()} />
  else if (away) body = <AwayScene role={who ?? ''} onPoke={onPoke} />
  else body = live ? <LiveCritter tone={tone}>{mascot(size, tone)}</LiveCritter> : mascot(size, tone)
  const tip = stand?.tip ?? (who && !away && !off ? memberTip(who) : undefined)
  return (
    <div className={clsx('relative flex h-full min-w-0 justify-center', off ? 'items-start' : 'items-center')}>
      <span
        data-home
        className="relative block flex-none"
        style={{ width: size, height: (size * 58) / 64 }}
        title={tip}
      >
        {!away && !off && (
          <span
            aria-hidden
            className="absolute inset-x-2 -bottom-1 h-2.5 rounded-[50%] bg-black/35 blur-[3px] dark:bg-black/50"
          />
        )}
        {stand ? (
          <a href={stand.href} aria-label={stand.tip} className="relative block h-full">
            {body}
          </a>
        ) : (
          <span className="relative block h-full">{body}</span>
        )}
        {!!icons?.length && (
          <span className="absolute -top-1 -right-2 z-[2] flex flex-col gap-0.5 rounded-full bg-panel p-0.5">
            {icons}
          </span>
        )}
      </span>
      {(!!guests?.length || expert) && (
        <div className="absolute inset-x-0 bottom-0 flex items-end justify-center gap-1.5">
          {expert && (
            <span className="relative" data-testid="expert">
              <Crowd faces={[expert]} size={GUEST_CENTER} />
              <span
                role="img"
                aria-label="conference"
                title="Expert call"
                className="absolute -top-1 -right-1 flex size-3 items-center justify-center rounded-full bg-panel text-mute"
              >
                <Presentation className="size-2" />
              </span>
            </span>
          )}
          {!!guests?.length && (
            <span className="flex items-end -space-x-1.5 [&>span]:ml-1" data-testid="guests">
              <Crowd faces={guests} size={GUEST_CENTER} max={GUESTS_CENTER_MAX} />
            </span>
          )}
        </div>
      )}
    </div>
  )
}

export function Scene({ home, act }: { home: ReactNode; act: SceneAct }) {
  const flow = act.kind === 'stations' || act.kind === 'alone' || act.kind === 'node'
  const big = useContext(BigScene)
  return (
    <div
      data-testid="scene"
      className={clsx('grid', big ? 'grid-cols-[112px_12px_minmax(0,1fr)]' : 'grid-cols-[84px_8px_minmax(0,1fr)]')}
      style={{ height: big && big !== 'row' ? BIG_H[big] : SCENE_H }}
    >
      <div className="min-w-0">{home}</div>
      <div aria-hidden className="mx-auto my-3 w-px bg-gradient-to-b from-transparent via-faint/50 to-transparent" />
      {/* A critter moves between the mascot place and a spot of a `node` act, which a clip would cut. */}
      <div className={clsx('relative min-w-0', act.kind !== 'node' && 'overflow-hidden')}>
        <AnimatePresence initial={false}>
          <motion.div
            key={actKey(act)}
            className={clsx('absolute inset-0 flex', flow ? 'flex-col justify-center' : 'items-center gap-2')}
            initial={{ opacity: 0 }}
            animate={{ opacity: 1, transition: { duration: 0.35, delay: 0.1 } }}
            exit={{ opacity: 0, transition: { duration: 0.2 } }}
          >
            <Body act={act} />
          </motion.div>
        </AnimatePresence>
      </div>
    </div>
  )
}
