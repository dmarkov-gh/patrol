import clsx from 'clsx'
import { Search } from 'lucide-react'
import { AnimatePresence, MotionConfig, motion } from 'motion/react'
import { useEffect, useRef, useState, type ReactNode } from 'react'

import { useAnchorFlash } from '../../app/hooks'
import { useBefore } from '../../lib/before'
import { REF, refVar } from './compact'
import { useAnchor, usePanel } from '../../lib/route'
import { usePersistent } from '../../lib/store'
import { PageHead } from '../../ui/page-head'
import { Peek } from '../../ui/peek'
import { Empty, Section, titleClass } from '../../ui/section'
import { FLASH, OpenLink } from '../../ui/widget'
import { shownRows } from '../../lib/rows'

import type { Tone } from '../../lib/types'

export type StepperGroup = {
  id: 'yours' | 'work' | 'queued' | 'landed' | 'closed'
  title: string
  tone?: Tone
  count?: ReactNode // replaces `n`, as `2/4` against a limit
  note?: string // under the head, why the group holds what it does
  fold?: string // the FoldRows id of the body: its search opens in the head
  ticker?: string[] // lines under the head, one at a time, the next every 30 seconds
  speaker?: ReactNode // the head of who says the ticker's lines
  refs?: string[] // the group's refs: its ref column is as wide as the longest
  n: number
  body: ReactNode
}

export type QueuedRow = {
  key: string
  id?: string // the row's anchor
  refText: string
  to: string
  title: string
  end?: ReactNode
  note?: ReactNode
  tip?: string
  peek?: ReactNode // the hover card on the ref, in place of the row's tip
  run?: ReactNode // a control beside the row's link, not inside it
}

// A FoldRows search in a group's head: ⌕ after the count, the field in place of the note while open or holding a query.
function HeadSearch({ id }: { id: string }) {
  const [query, setQuery] = usePersistent('rows:' + id + ':query', '')
  const [open, setOpen] = useState(false)
  const field = useRef<HTMLInputElement>(null)
  useEffect(() => {
    if (open) field.current?.focus()
  }, [open])
  if (open || query)
    return (
      <input
        ref={field}
        type="search"
        data-page-search
        value={query}
        onChange={e => setQuery(e.target.value)}
        onBlur={() => setOpen(false)}
        onKeyDown={e => {
          if (e.key === 'Escape') {
            setQuery('')
            setOpen(false)
          }
        }}
        placeholder="#ID or title"
        aria-label="Search by #ID or title"
        className="ml-1 h-6 min-w-0 flex-1 rounded-md border border-line bg-bg px-2 text-12 font-normal tracking-normal normal-case outline-none focus:border-accent/60"
      />
    )
  return (
    <button
      type="button"
      data-page-search
      title="Search by #ID or title"
      aria-label="Search by #ID or title"
      onClick={() => setOpen(true)}
      className="inline-flex size-6 flex-none cursor-pointer items-center justify-center rounded-md text-faint hover:bg-hover hover:text-fg"
    >
      <Search className="size-3.5" />
    </button>
  )
}

const TICK = 30_000

// One line at a time under a group's head, the next every 30 seconds, rolling in from below like a departures board.
function Ticker({ lines, speaker }: { lines: string[]; speaker?: ReactNode }) {
  const [n, setN] = useState(0)
  useEffect(() => {
    if (lines.length < 2) return
    const t = setInterval(() => setN(x => x + 1), TICK)
    return () => clearInterval(t)
  }, [lines.length])
  const line = lines[n % lines.length]
  return (
    <div className="-mt-1 flex h-6 min-w-0 items-center gap-1.5 px-3 text-meta text-mute">
      {speaker && <span className="flex flex-none">{speaker}</span>}
      <span className="relative h-5 min-w-0 flex-1 overflow-hidden">
        <AnimatePresence initial={false} mode="popLayout">
          <motion.span
            key={(n % lines.length) + ':' + line}
            initial={{ y: 14, opacity: 0 }}
            animate={{ y: 0, opacity: 1 }}
            exit={{ y: -14, opacity: 0 }}
            transition={{ duration: 0.35, ease: 'easeOut' }}
            title={line}
            className="absolute inset-0 truncate leading-5"
          >
            {line}
          </motion.span>
        </AnimatePresence>
      </span>
    </div>
  )
}

function Head({ g }: { g: StepperGroup }) {
  const n = g.count ?? g.n
  const before = useBefore()
  const count = g.tone && g.n > 0 ? <span className={'t-' + g.tone + ' tone'}>{n}</span> : n
  if (!before)
    return (
      <h2 className="flex h-9 items-center gap-1.5 px-3">
        <span className={clsx('flex-none', titleClass(true))}>{g.title}</span>
        <span aria-hidden className="text-faint">
          ·
        </span>
        <span className="text-12 whitespace-nowrap text-faint">{count}</span>
        {g.fold && g.n > FOLD_MIN && <HeadSearch id={g.fold} />}
      </h2>
    )
  return (
    <h2 className="flex h-9 items-center gap-2 px-3">
      <span className={clsx('min-w-0 truncate', titleClass(true))}>{g.title}</span>
      <span className="text-12 whitespace-nowrap text-faint">{count}</span>
    </h2>
  )
}

const FOLD_MIN = 5

export function QueuedItem({ r }: { r: QueuedRow }) {
  const before = useBefore()
  const card = !before && r.peek
  const row = (
    <a
      data-list-row
      href={r.to}
      title={card ? undefined : (r.tip ?? r.title)}
      className={clsx(
        'block min-w-0 text-12',
        r.run && 'flex-1',
        before ? 'hover:bg-hover/60' : clsx('rounded-lg px-3 hover:bg-hover/50', r.run ? '-ml-3' : '-mx-3'),
      )}
    >
      <div className="flex h-7 min-w-0 items-center gap-2">
        <span className={clsx('flex-none font-mono text-accent', !before && REF)}>{r.refText}</span>
        <span className="min-w-0 flex-1 truncate">{r.title}</span>
        {r.end && <span className="flex flex-none items-center gap-1.5 text-time">{r.end}</span>}
      </div>
      {r.note && <span className="block truncate pb-1 text-time text-mute">{r.note}</span>}
    </a>
  )
  const link = card ? (
    <Peek card={card} block>
      {row}
    </Peek>
  ) : (
    row
  )
  return (
    <li id={r.id} className={clsx('min-w-0', r.id && ['-mx-3 rounded-lg px-3', FLASH])}>
      {r.run ? (
        <div className="flex min-w-0 items-start gap-2">
          <div className="min-w-0 flex-1">{link}</div>
          <span className="flex h-7 flex-none items-center">{r.run}</span>
        </div>
      ) : (
        link
      )}
    </li>
  )
}

// One row per queued item: ref, title, end mark and an optional note line; no stage track.
export function QueuedRows({ rows }: { rows: QueuedRow[] }) {
  return (
    <ul className="flex flex-col">
      {rows.map(r => (
        <QueuedItem key={r.key} r={r} />
      ))}
    </ul>
  )
}

// The first `n` rows of a long group, a Show all footer and a search by `match(row, trimmed lowercase query)`; the query persists under `id`, the expansion resets on leaving.
export function FoldRows<T>({
  id,
  rows,
  n: cap,
  match,
  render,
  empty = 'No match',
  holds,
}: {
  id: string
  rows: T[]
  n: number
  match: (r: T, q: string) => boolean
  render: (r: T) => ReactNode // an `li` with its key
  empty?: string
  holds?: (r: T, anchor: string) => boolean // the URL's anchor names this row, which opens the fold
}) {
  const before = useBefore()
  const n = before ? cap : Math.min(cap, FOLD_MIN)
  const [all, setAll] = useState(false)
  const [query, setQuery] = usePersistent('rows:' + id + ':query', '')
  const anchor = useAnchor()
  const held = !!holds && rows.some(r => holds(r, anchor))
  if (held && !all) setAll(true)
  useEffect(() => {
    if (held) setQuery('')
  }, [held, setQuery])
  const q = !held && rows.length > n ? query.trim().toLowerCase() : ''
  const found = q ? rows.filter(r => match(r, q)) : rows
  const shown = all ? found : found.slice(0, n)
  return (
    <div className="flex min-w-0 flex-col">
      {rows.length > n && before && (
        <label className="relative mb-1 flex h-7 min-w-0 items-center">
          <Search aria-hidden className="pointer-events-none absolute left-2 size-3.5 text-faint" />
          <input
            type="search"
            data-page-search
            value={query}
            onChange={e => setQuery(e.target.value)}
            placeholder="#ID or title"
            aria-label="Search by #ID or title"
            className="h-7 min-w-0 flex-1 rounded-lg border border-line bg-bg pr-2 pl-7 text-12 outline-none focus:border-accent/60"
          />
        </label>
      )}
      {shown.length > 0 ? <ul className="flex flex-col">{shown.map(render)}</ul> : <Empty compact>{empty}</Empty>}
      {found.length > n && (
        <div className={clsx('mt-1 flex items-center gap-1', !before && '-ml-2')}>
          <button
            type="button"
            onClick={() => setAll(!all)}
            className={clsx(
              'h-7 cursor-pointer rounded-lg px-2 text-12 hover:bg-hover hover:text-fg',
              before ? 'text-mute' : 'text-accent',
            )}
          >
            {all ? 'Fewer' : `Show all ${found.length}`}
          </button>
        </div>
      )}
    </div>
  )
}

export const matchRow = (r: { refText: string; title: string }, q: string) =>
  (r.refText + ' ' + r.title).toLowerCase().includes(q)

// A queued group's body: the rows folded to 5 (10 in the Compare look), with the head's search.
export function QueuedFold({ id, rows }: { id: string; rows: QueuedRow[] }) {
  return (
    <FoldRows
      id={id}
      rows={rows}
      n={shownRows()}
      match={matchRow}
      render={r => <QueuedItem key={r.key} r={r} />}
      holds={(r, anchor) => r.id === anchor}
    />
  )
}

// The groups of the items in work: Your move, In work, Queued. The lanes in work carry the run control; no bulk actions.
export function ExpandedStepper({ prefix, groups }: { prefix: string; groups: StepperGroup[] }) {
  const panel = usePanel()
  const before = useBefore()
  return (
    <MotionConfig reducedMotion="user">
      <div className="flex min-w-0 flex-col divide-y divide-line">
        {groups.map(g => (
          <section
            key={g.id}
            id={prefix + '-' + g.id}
            className={clsx('min-w-0', FLASH)}
            style={g.refs?.length ? refVar(Math.max(...g.refs.map(r => r.length))) : undefined}
          >
            <Head g={g} />
            {!before && (g.ticker ?? (g.note ? [g.note] : [])).length > 0 && (
              <Ticker lines={g.ticker ?? [g.note ?? '']} speaker={g.speaker} />
            )}
            {before && g.note && (
              <p
                title={g.note}
                className={clsx(
                  'px-3 pb-1 text-meta leading-snug text-mute',
                  panel ? 'truncate' : 'line-clamp-3 break-words',
                )}
              >
                {g.note}
              </p>
            )}
            {g.n > 0 ? <div className="min-w-0 px-3 pb-2">{g.body}</div> : <Empty compact>Nothing here</Empty>}
          </section>
        ))}
      </div>
    </MotionConfig>
  )
}

const total = (groups: StepperGroup[]) => groups.reduce((n, g) => n + g.n, 0)

// A Bridge leader page's Board block: the groups, its head opening the Board page.
export function StepperCard({
  prefix,
  groups,
  open,
  right,
}: {
  prefix: string
  groups: StepperGroup[]
  open: string[]
  right?: ReactNode
}) {
  return (
    <Section
      id={prefix}
      title="Board"
      count={total(groups) || 'empty'}
      right={
        <>
          {right}
          <OpenLink to={open} label="Board" />
        </>
      }
    >
      <ExpandedStepper prefix={prefix} groups={groups} />
    </Section>
  )
}

// The Board page: the groups in the panel's flat list, one card at wide; `right` is the page's filter, in the head.
export function StepperPage({ prefix, groups, right }: { prefix: string; groups: StepperGroup[]; right?: ReactNode }) {
  const panel = usePanel()
  const anchor = useAnchor()
  const row = prefix + '-row-'
  // A row anchor waits for the board to bring the row, or the flash would drop it first.
  const ahead = anchor.startsWith(row) && !groups.some(g => g.refs?.includes('#' + anchor.slice(row.length)))
  useAnchorFlash(undefined, !ahead)
  return (
    <div className="flex min-w-0 flex-col">
      <PageHead title="Board" right={right} />
      <div data-sub-block="Board" className={clsx(!panel && 'card overflow-hidden')}>
        <ExpandedStepper prefix={prefix} groups={groups} />
      </div>
    </div>
  )
}
