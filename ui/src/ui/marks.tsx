import type { ReactNode } from 'react'

import clsx from 'clsx'
import { ArrowUpRight, Hourglass, Loader2, TriangleAlert, type LucideIcon } from 'lucide-react'

import { useBoard, usePageClock } from '../lib/store'

import type { CommandAct, Tone } from '../lib/types'

// What a row is, tinted by its state.
export const TypeIcon = ({
  icon: Icon,
  tone,
  pulse,
  title,
  className,
  small,
}: {
  icon: LucideIcon
  tone: Tone
  pulse?: boolean
  title: string
  className?: string
  small?: boolean
}) => (
  <span title={title} className={clsx('t-' + tone, 'tone inline-flex', pulse && 'animate-pulse', className)}>
    <Icon className={small ? 'size-3.5' : 'size-4'} aria-label={title} />
  </span>
)

export const Dot = ({ tone, pulse, title }: { tone: Tone; pulse?: boolean; title?: string }) => (
  <span title={title} className={clsx('dot', 't-' + tone, pulse && 'pulse')} />
)

// An age as `now`, `5m`, `3h` or `2d`, counted on the page clock, its full local date in the title.
export function Age({ epoch, className }: { epoch: number; className?: string }) {
  const now = usePageClock()
  const date = new Date(epoch * 1000)
  return (
    <time dateTime={date.toISOString()} title={fullDate(epoch)} className={className}>
      {ageOf(epoch, now)}
    </time>
  )
}

// The time left to a future epoch as `now`, `5m`, `3h` or `2d`, a past one reading `now`; its full local date in the title.
export function Until({ epoch, className }: { epoch: number; className?: string }) {
  const now = usePageClock()
  const date = new Date(epoch * 1000)
  return (
    <time dateTime={date.toISOString()} title={fullDate(epoch)} className={className}>
      {untilOf(epoch, now)}
    </time>
  )
}

// The age of a server row: `Age` from its epoch, else the server's own text.
export function RowAge({ ts, text, className }: { ts?: number; text?: string; className?: string }) {
  if (ts) return <Age epoch={ts} className={className} />
  return text ? <span className={className}>{text}</span> : null
}

// Above this epoch (year 2100) a time is the "bound to nothing yet" sentinel, past what a Date can hold.
const UNBOUND = 4102444800

export const isUnbound = (epoch: number) => epoch > UNBOUND

export const fullDate = (epoch: number) => new Date(epoch * 1000).toLocaleString([], { hourCycle: 'h23' })

export const clockTime = (epoch: number) => new Date(epoch * 1000).toLocaleTimeString([], { hourCycle: 'h23' })

function unitOf(minutes: number) {
  const m = Math.max(0, minutes)
  if (m < 1) return 'now'
  if (m < 60) return m + 'm'
  return m < 1440 ? Math.floor(m / 60) + 'h' : Math.floor(m / 1440) + 'd'
}

export const spanText = (secs: number) => unitOf(Math.floor(secs / 60))
export const ageOf = (epoch: number, now = Date.now() / 1000) => unitOf(Math.floor((now - epoch) / 60))
const untilOf = (epoch: number, now = Date.now() / 1000) => unitOf(Math.floor((epoch - now) / 60))

const CTX_LIMIT = 80

// Warns of a session's context: an hourglass for a planner nearing its clear, a triangle for any session nearing the limit.
export function CtxMark({ ctx, planner, className }: { ctx?: number; planner?: boolean; className?: string }) {
  const save = useBoard()?.context_save ?? 0
  if (!ctx) return null
  if (ctx >= CTX_LIMIT)
    return (
      <span
        className={clsx('inline-block size-3 flex-none align-[-1px]', className)}
        title={`context ${ctx}%, near the limit`}
      >
        <TriangleAlert className="size-3 text-fail" aria-label="context near the limit" role="img" />
      </span>
    )
  if (planner && save > 0 && ctx >= save - 10) {
    return (
      <span
        className={clsx('inline-block size-3 flex-none align-[-1px]', className)}
        title={`context ${ctx}%, patrol asks the planner to clear at ${save}%`}
      >
        <Hourglass className="size-3 text-you" aria-label="context near the clear" role="img" />
      </span>
    )
  }
  return null
}

export function Tag({
  children,
  tone,
  mono,
  title,
  className,
}: {
  children: ReactNode
  tone?: Tone
  mono?: boolean
  title?: string
  className?: string
}) {
  return (
    <span
      title={title}
      className={clsx(
        'inline-flex h-5 items-center gap-1 rounded-md px-1.5 text-[11px] whitespace-nowrap',
        className,
        tone ? ['t-' + tone, 'chip-t'] : 'bg-hover text-mute',
        mono && 'font-mono',
      )}
    >
      {children}
    </span>
  )
}

const ACT_TONE: Record<CommandAct['state'], Tone> = { failed: 'fail', done: 'done', running: 'work', queued: 'work' }

export function ActLine({ act, keepDone }: { act?: CommandAct; keepDone?: boolean }) {
  if (!act || (act.state === 'done' && !keepDone)) return null
  const tone = ACT_TONE[act.state]
  return (
    <div className={clsx('t-' + tone, 'tone mt-0.5 flex items-center gap-1.5 text-[12px]')}>
      {(act.state === 'running' || act.state === 'queued') && <Loader2 className="size-3 animate-spin" />}
      <span className="min-w-0 break-words whitespace-pre-line">
        {act.cmd} {act.state}
        {act.error && ': ' + act.error}
      </span>
    </div>
  )
}

// Marks what opens in the wide tab.
export const WideMark = ({ className }: { className?: string }) => (
  <ArrowUpRight
    role="img"
    aria-label="opens in the wide tab"
    className={clsx('size-3 flex-none text-faint', className)}
  />
)

export const Kbd = ({ children }: { children: ReactNode }) => (
  <kbd className="inline-flex h-5 items-center rounded border border-line bg-raised px-1.5 font-mono text-[10.5px] text-mute">
    {children}
  </kbd>
)
