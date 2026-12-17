import clsx from 'clsx'
import { Ban, Check, CircleHelp, X } from 'lucide-react'
import { type CSSProperties, type ReactNode } from 'react'

import { onUser } from '../../lib/board'
import { agentName } from '../../lib/names'
import { Peek } from '../../ui/peek'
import { StuckMark } from '../steward/shared'

import type { ApprovalView } from '../../lib/board'

// The ref column: as wide as the longest ref of the page (`--ref`, set by the Board), so titles start at one x.
export const REF = 'min-w-[var(--ref,5ch)] font-mono text-accent'

export type DotTone = 'work' | 'you' | 'fail' | 'idle'

export type Track = {
  steps: string[]
  at: number // the current step's index, -1 for none
  tone?: DotTone
  label?: string // the current step's word, `steps[at]` by default
  round?: number
  asks?: boolean // a question is open at the current step
  stuck?: boolean
  skipped?: (n: number) => boolean
  failed?: (n: number) => boolean
  done?: (n: number) => boolean // a checked step, in place of every step before the current one
  peek?: (n: number) => ReactNode // the hover card of a step: what it did, why it was skipped, or that it has not run
  marks?: (ApprovalMark & { at: number })[] // `at` is the gap before step `at`, `steps.length` the last line
}

type ApprovalMark = Pick<ApprovalView, 'bind' | 'by' | 'state' | 'handed'>

const OPEN_USER = 'border-you bg-you ring-2 ring-you/25'
const OPEN_AGENT = 'border-work bg-work ring-2 ring-work/25'
const DIAMOND: Record<Exclude<ApprovalMark['state'], 'open'>, string> = {
  'not asked': 'border-mute',
  approved: 'border-done bg-done',
  reworked: 'border-faint bg-faint',
  answered: 'border-faint bg-faint',
  wontfix: 'border-fail bg-fail',
}

function diamondTone(a: ApprovalMark) {
  if (a.state !== 'open') return DIAMOND[a.state]
  return onUser(a) ? OPEN_USER : OPEN_AGENT
}

export const ApprovalDiamond = ({ a, className }: { a: ApprovalMark; className?: string }) => (
  <span aria-hidden className={clsx('block flex-none rotate-45 border', diamondTone(a), className ?? 'size-1.5')} />
)

// An approval on a track: its bind, approver and state in its name and tip.
function TrackApproval({ a, mini }: { a: ApprovalMark; mini: boolean }) {
  const who = a.by === 'user' ? 'You' : agentName(a.by)
  const name = `${a.bind.replace(':', ' ')} · ${who} · ${a.state}`
  return (
    <span role="img" aria-label={name} title={name} data-approval className="flex h-3 flex-none items-center px-px">
      <ApprovalDiamond a={a} className={mini ? 'size-[4.5px]' : 'size-1.5'} />
    </span>
  )
}

const WORD: Record<DotTone, string> = {
  work: 'text-work',
  you: 'text-you',
  fail: 'text-fail',
  idle: 'text-mute',
}
const RING: Record<DotTone, string> = {
  work: 'bg-work ring-work/25',
  you: 'bg-you ring-you/25',
  fail: 'bg-fail ring-fail/25',
  idle: 'bg-faint ring-transparent',
}

// One step's mark in a 12px box, so a check, a question, a cross and a dot sit on one centre line.
function Mark({ t, n }: { t: Track; n: number }) {
  const cur = n === t.at
  const tone = t.tone ?? 'work'
  let mark: ReactNode
  if (cur && t.stuck) mark = <StuckMark />
  else if (cur && t.asks) mark = <CircleHelp className="t-you tone size-3 stroke-[2.6]" aria-label="asks you" />
  else if (t.failed?.(n)) mark = <X className="t-fail tone size-2.5 stroke-[3]" />
  else if (cur) mark = <span className={clsx('size-1.5 rounded-full ring-[3px]', RING[tone])} />
  else if (t.skipped?.(n)) mark = <Ban className="size-2.5 text-faint" />
  else if (t.done ? t.done(n) : n < t.at) mark = <Check className="size-2.5 stroke-[3] text-done" />
  else mark = <span className="size-1.5 rounded-full bg-faint" />
  return <span className="flex size-3 flex-none items-center justify-center">{mark}</span>
}

function wordTone(t: Track, n: number) {
  if (n === t.at) return WORD[t.tone ?? 'work']
  return t.skipped?.(n) ? 'text-faint line-through' : 'text-mute'
}

// The `--ref` property of a group: its ref column is as wide as `n` characters.
export const refVar = (n: number): CSSProperties =>
  Object.assign<CSSProperties, Record<'--ref', string>>({}, { '--ref': `${n}ch` })

const DENSITY = {
  mini: 'w-36', // the hero's lanes: dots only
  row: 'w-72', // a Board row and every item page: the current step named
}

// The steps as marks joined by lines in a track of fixed width: the lines give way to the words, so every row ends at one x.
export function StageTrack({
  t,
  head,
  density = 'row',
}: {
  t: Track
  head?: ReactNode
  density?: keyof typeof DENSITY
}) {
  const last = t.steps.length - 1
  const mini = density === 'mini'
  const marksAt = (gap: number) => (t.marks ?? []).filter(m => Math.min(m.at, last) === gap)
  const margin = (mini && t.marks?.length) || t.steps.length > 8 ? 'mx-px' : 'mx-1'
  const approvals = (gap: number, line: (key: string) => ReactNode) =>
    marksAt(gap).flatMap(m => [<TrackApproval key={m.bind} a={m} mini={mini} />, line(m.bind + '-line')])
  return (
    <span
      data-track
      className={clsx(
        'relative flex h-5 max-w-full min-w-0 flex-none items-center text-[12px]',
        head && 'mt-6',
        DENSITY[density],
      )}
    >
      {t.steps.flatMap((st, n) => {
        const cur = n === t.at
        const named = density === 'row' && cur
        const cell = (
          <span
            key={st}
            className="relative flex flex-none items-center rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-accent"
            title={t.peek ? undefined : st}
            role={t.peek ? 'button' : undefined}
            aria-label={t.peek ? st : undefined}
            tabIndex={t.peek ? 0 : undefined}
          >
            {cur && head && (
              <span className="absolute bottom-full left-1.5 mb-0.5 flex -translate-x-1/2 items-end gap-0.5">
                {head}
              </span>
            )}
            <Mark t={t} n={n} />
            {named && (
              <span className={clsx('ml-1 whitespace-nowrap', wordTone(t, n))}>
                {cur ? (t.label ?? st) : st}
                {cur && (t.round ?? 1) > 1 && <span className="ml-0.5 text-[10.5px] text-mute">×{t.round}</span>}
              </span>
            )}
          </span>
        )
        const shown = t.peek ? (
          <Peek key={st} card={t.peek(n)} pinned>
            {cell}
          </Peek>
        ) : (
          cell
        )
        // The stub ahead of the first step holds the marks of gap 0.
        const stub = (key: string) => <span key={key} aria-hidden className="mx-px h-px w-1.5 flex-none bg-line" />
        const before = n === 0 && marksAt(0).length ? [stub('stub'), ...approvals(0, stub)] : []
        if (n === last) return [...before, shown]
        const line = (key: string) => (
          <span
            key={key}
            aria-hidden
            className={clsx('h-px min-w-0 flex-1', margin, n < t.at ? 'bg-done/60' : 'bg-line')}
          />
        )
        return [...before, shown, line(st + '-line'), ...approvals(n + 1, line)]
      })}
    </span>
  )
}

// A Board row in two lines: ref, title and `end`; then the run toggle, the track and one wait word.
export function CompactLane({
  refText,
  to,
  title,
  tip,
  peek,
  end,
  track,
  head,
  meta,
  run,
  below,
  quiet,
}: {
  refText: string
  to: string
  title: string
  tip?: string
  peek?: ReactNode // the hover card on the ref
  end?: ReactNode
  track: Track
  head?: ReactNode
  meta?: ReactNode
  run?: ReactNode
  below?: ReactNode
  quiet?: boolean // a stopped or idle item: its title muted
}) {
  return (
    <div
      className={clsx(
        '-mx-3 grid min-w-0 grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-x-2 gap-y-1 rounded-lg px-3 py-1.5 text-[12.5px] hover:bg-hover/50',
      )}
    >
      <Peek card={peek}>
        <a href={to} className={clsx(REF, 'text-[12px] hover:underline')}>
          {refText}
        </a>
      </Peek>
      <a href={to} title={tip ?? title} className={clsx('min-w-0 truncate hover:text-fg', quiet && 'text-mute')}>
        {title}
      </a>
      <span className="flex flex-none items-center gap-1.5 text-[11.5px] whitespace-nowrap text-mute">{end}</span>
      <div className="col-span-full flex min-h-6 min-w-0 flex-wrap items-end gap-x-2 gap-y-0.5">
        {run && <span className="-mb-0.5 flex size-6 flex-none items-center justify-center">{run}</span>}
        <StageTrack t={track} head={head} />
        {meta && (
          <span
            title={typeof meta === 'string' ? meta : undefined}
            className="min-w-0 flex-1 basis-32 text-right text-[11.5px] leading-5 break-words text-mute"
          >
            {meta}
          </span>
        )}
      </div>
      {below && <div className="col-span-full min-w-0">{below}</div>}
    </div>
  )
}
