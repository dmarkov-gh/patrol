import clsx from 'clsx'
import { Loader2, MessageSquare } from 'lucide-react'
import { motion, useReducedMotion } from 'motion/react'
import { useEffect, useRef, useState, type ReactNode } from 'react'

import { useAnchorFlash } from '../app/hooks'
import { deliveryTo } from '../features/bus'
import { HEAD_SLOT, MemberHead } from '../scene/critter'
import { lineOf, refsOf } from '../lib/events'
import { actorOf, FAMILIES, familyOf } from '../pages/task/actors'
import { usePanel, useAnchor } from '../lib/route'
import { usePersistent } from '../lib/store'
import { Age } from '../ui/marks'
import { PICKED, useInListDetail, useListDesk, usePick, usePickHref, usePickRow } from '../ui/list-detail'
import { Peek } from '../ui/peek'
import { RecordLink, recordHref } from '../ui/record-link'
import { Empty } from '../ui/section'
import { shownRows } from '../lib/rows'
import { foldRuns, type More } from './fold'
import { matches, oldestSeq, useJournal, type Filter } from './journal'
import { useActive, usePlayed } from './use'

import type { Event } from '../api/journal'
import type { Field } from '../ui/fields'

const FOLD =
  'block w-full cursor-pointer border-t border-line py-1.5 text-left text-12 text-mute hover:bg-hover hover:text-fg'

const ref = (kind: string, id: number | string | undefined) =>
  id ? { kind, id, href: recordHref(kind, id) } : undefined

// Everything an event holds as fields; a reference carries the record link of its table.
function eventFields(e: Event): Field[] {
  return [
    { key: 'seq', value: e.seq },
    { key: 'at', value: e.at, time: true },
    { key: 'kind', value: e.kind },
    { key: 'actor', value: e.actor },
    { key: 'text', value: e.text },
    { key: 'item', value: e.item, ref: ref('item', e.item) },
    { key: 'step', value: e.step, ref: ref('item_step', e.step) },
    { key: 'task', value: e.task, ref: ref('task', e.task) },
    { key: 'session', value: e.session },
    { key: 'payload', value: e.payload },
  ]
}

const PEEK_KEYS = ['item', 'step', 'task', 'session']

// The payload as the pretty text of an object, else as the string it is; nothing for an empty one.
function payloadText(p: unknown): string {
  if (p === null || p === undefined || p === '') return ''
  if (typeof p === 'object') return Object.keys(p).length ? JSON.stringify(p, null, 2) : ''
  return String(p)
}

// What a row has no room for: the whole line, actor, kind, age, the entities, the payload and each delivery.
function EventPeek({ e }: { e: Event }) {
  const a = actorOf(e.actor, e.kind, e.task ?? '')
  const fields = eventFields(e).filter(f => PEEK_KEYS.includes(f.key) && f.value)
  const payload = payloadText(e.payload)
  return (
    <span className="flex flex-col gap-2 text-left">
      <span className="text-title leading-snug font-medium break-words text-fg">{lineOf(e)}</span>
      <span className="flex flex-wrap gap-x-1 text-mute">
        <span>{a.label}</span>
        <span>· {e.kind} ·</span>
        <Age epoch={e.at} />
      </span>
      {fields.map(f => (
        <span key={f.key} className="flex items-baseline gap-2">
          <span className="w-14 flex-none font-mono text-mute">{f.key}</span>
          {f.ref ? <RecordLink {...f.ref} bare /> : <span className="font-mono break-all">{String(f.value)}</span>}
        </span>
      ))}
      {payload && (
        <pre className="max-h-40 overflow-hidden border-t border-line pt-2 font-mono text-meta break-all whitespace-pre-wrap">
          {payload}
        </pre>
      )}
      {e.deliveries?.map(d => (
        <RecordLink
          key={d.id}
          kind="delivery"
          id={d.id}
          href={deliveryTo(d.id)}
          note={`${d.recipient} · ${d.transport}`}
        />
      ))}
    </span>
  )
}

// The line of a row: a link to the event's record page, inside a ListDetail to the pick of its row.
function EventLink({ e, children }: { e: Event; children: ReactNode }) {
  const to = usePickHref('event-' + e.seq, recordHref('event', e.seq))
  if (e.seq <= 0) return <span className="relative z-10 text-fg">{children}</span>
  return (
    <a data-list-row href={to} className="relative z-10 text-fg hover:underline">
      {children}
    </a>
  )
}

// The deliveries an event caused, one line each.
function Recipients({ e }: { e: Event }) {
  return (
    <>
      {e.deliveries?.map(d => (
        <div key={d.id} className="text-meta text-mute">
          → <RecordLink kind="delivery" id={d.id} href={deliveryTo(d.id)} bare /> {d.recipient} · {d.transport}
          {d.conversation && ` · ${d.conversation}`}
          {d.attempts > 0 && ` · ${d.attempts} attempts`}
        </div>
      ))}
    </>
  )
}

// One row of a feed: ts orders it, seq breaks ties, `run` names the neighbours it folds with.
export type FeedRow = {
  key: string
  ts: number
  seq: number
  run: string
  fresh?: boolean
  family: string
  node: ReactNode
}

const isMore = (x: FeedRow | More): x is More => 'n' in x

// A feed row: a journal one (seq > 0) is a row to pick inside a ListDetail.
function FeedItem({ r, calm, fresh, played }: { r: FeedRow; calm: boolean; fresh: boolean; played: number }) {
  const journal = r.seq > 0
  const anchor = 'event-' + r.seq
  const inList = useInListDetail()
  const picked = usePick(anchor) && journal
  const row = usePickRow(journal ? anchor : undefined)
  return (
    <motion.div
      {...row}
      layout={calm ? false : 'position'}
      // Rows slide only for a played event, never when the block around them moves.
      layoutDependency={played}
      initial={fresh ? { opacity: 0 } : false}
      animate={{ opacity: 1 }}
      transition={{ duration: 0.15 }}
      id={journal ? anchor : undefined}
      className={clsx(
        'border-t border-line transition-colors first:border-t-0 data-[flash]:bg-accent/10 motion-reduce:transition-none',
        journal && inList && 'cursor-pointer',
        picked && PICKED,
      )}
    >
      {r.node}
    </motion.div>
  )
}

// An event as one wrapping line, as the issue Banter draws it: critter, actor, line, refs, age and its deliveries; its
// Peek card holds the rest. In a desk's list only the text is cut, at two lines, the refs and the age after it; a ref
// ends in an ellipsis only when it is wider than the list.
function EventBanter({ e, omit = [], playing }: { e: Event; omit?: string[]; playing?: boolean }) {
  const panel = usePanel()
  const desk = useListDesk()
  const a = actorOf(e.actor, e.kind, e.task ?? '')
  const refs = refsOf(e).filter(r => !omit.includes(r.kind))
  const line = (
    <EventLink e={e}>
      <span className="font-medium">{a.label}</span> {lineOf(e)}
    </EventLink>
  )
  const tail = (
    <>
      {refs.map(r => (
        <span key={r.text} className={clsx('font-mono text-faint', desk ? 'max-w-full truncate' : 'ml-1')}>
          {r.text}
        </span>
      ))}
      <Age epoch={e.at} className={clsx('text-time text-faint', desk ? 'flex-none whitespace-nowrap' : 'ml-2')} />
    </>
  )
  return (
    <Peek card={<EventPeek e={e} />} block>
      <div
        title={e.kind}
        className={clsx(
          'relative flex items-start py-1.5',
          panel ? 'gap-2 px-3' : 'gap-x-3 px-4',
          playing && 'bg-accent/10',
        )}
      >
        <span title={a.label} style={HEAD_SLOT} className="flex flex-none items-center justify-center">
          <MemberHead kind={a.kind} name={a.name} />
        </span>
        <div className="min-w-0 flex-1 text-12 leading-5 break-words">
          {desk ? (
            <div className="flex min-w-0 flex-wrap items-baseline gap-x-2">
              <div className="line-clamp-2 max-w-full min-w-0">{line}</div>
              <div className="flex max-w-full flex-none flex-wrap items-baseline gap-x-2">{tail}</div>
            </div>
          ) : (
            <>
              {line}
              {tail}
            </>
          )}
          <Recipients e={e} />
        </div>
      </div>
    </Peek>
  )
}

// Which of an event's entities a filter already states.
const impliedBy = (f: Filter) =>
  [f.item && 'item', f.task && 'task', f.session && 'session'].filter((x): x is string => typeof x === 'string')

// With `end`, its last control, the bar wraps and leaves the line under it to what it stands above.
function Bar({ end, children }: { end?: ReactNode; children: ReactNode }) {
  if (end)
    return (
      <div data-desk-body className="flex min-w-0 flex-none items-start gap-2 px-3 pb-2">
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-0.5">{children}</div>
        {end}
      </div>
    )
  return (
    <div className="flex min-w-0 flex-nowrap items-center gap-0.5 border-b border-line px-3 py-1.5">{children}</div>
  )
}

const chip = (on: boolean) =>
  clsx(
    'inline-flex h-6 flex-none cursor-pointer items-center gap-1 rounded-md px-1.5 text-12',
    on ? 'bg-hover text-fg' : 'text-mute hover:text-fg',
  )

type TimelineProps = {
  filter: Filter
  // Rows from elsewhere merged by time with the journal's.
  extra?: FeedRow[]
  hide?: (e: Event) => boolean
  // Shows the family chips; their choice is kept under this key.
  families?: string
  empty?: ReactNode
  // Events to show as they are, with no loading and no live ones; the UI kit's.
  fixed?: Event[]
  // With `fixed`: draws the spinner of a feed that is loading.
  loading?: boolean
  // Controls placed in the bar before Chatter.
  filters?: ReactNode
  // Reloads the newest page every this many ms.
  refresh?: number
  // The last control of the bar, after Chatter.
  end?: ReactNode
  // Draws the rows and Show more, under the bar, in a list of its own; a missed anchor is then that list's.
  frame?: (list: ReactNode) => ReactNode
}

// One entity's history, newest first: the journal's pages, then each event as the director plays it.
export function Timeline({
  filter,
  extra = [],
  hide,
  families,
  empty,
  fixed,
  loading,
  filters,
  refresh,
  end,
  frame,
}: TimelineProps) {
  const panel = usePanel()
  const calm = useReducedMotion()
  const [chatter, setChatter] = usePersistent('timeline:chatter', false)
  const [family, setFamily] = usePersistent(families ?? 'timeline:family', 'all')
  const [open, setOpen] = useState<Set<number>>(new Set())
  const [shown, setShown] = useState(shownRows)
  const anchor = useAnchor()
  const inList = useInListDetail()
  const inDetail = inList || !!frame
  const [live, setLive] = useState<Set<number>>(new Set())
  const loaded = useJournal(filter, chatter, !!fixed, refresh)
  const feed = fixed ? { ...loaded, events: fixed, loading: !!loading } : loaded
  const [played, setPlayed] = useState(0) // the seq of the last event played into this feed
  usePlayed(p => {
    if (hide?.(p.event)) return
    setLive(s => new Set(s).add(p.event.seq))
    if (matches(filter, p.event, chatter)) setPlayed(p.event.seq)
  })
  const active = useActive()
  const omit = impliedBy(filter)

  const mine = feed.events.filter(e => !hide?.(e))
  const all: FeedRow[] = [
    ...extra,
    ...mine.map((e): FeedRow => ({
      key: 'j' + e.seq,
      ts: e.at,
      seq: e.seq,
      run: e.kind + '\0' + e.actor,
      family: familyOf(e.kind),
      node: <EventBanter e={e} omit={omit} playing={active.some(p => p.event.seq === e.seq)} />,
    })),
  ].sort((a, b) => b.ts - a.ts || b.seq - a.seq)
  const familyList = family === 'all' || !families ? all : all.filter(r => r.family === family)
  // While the journal has older pages, rows older than its oldest loaded event wait for them.
  const oldestAt = Math.min(...feed.events.filter(e => e.seq > 0).map(e => e.at))
  const list = feed.more && Number.isFinite(oldestAt) ? familyList.filter(r => r.ts >= oldestAt) : familyList

  // An `event-SEQ` anchor unfolds the run holding its row and lifts the family chip hiding it; one older than the window is read.
  const target = Number(/^event-(\d+)$/.exec(anchor)?.[1] ?? 0)
  const known = feed.events.some(e => e.seq === target)
  const oldest = oldestSeq(feed.events)
  const beyond = !!target && !known && feed.more && target < oldest && (!feed.floor || target < feed.floor)
  const at = target ? list.findIndex(r => r.seq === target) : -1
  let start = at
  while (start > 0 && list[start - 1].run === list[at].run) start--
  if (at >= 0 && !open.has(start)) setOpen(new Set(open).add(start))
  if (at >= shown) setShown(at + 1)

  const hidden = Math.max(0, list.length - shown)
  const rows = foldRuns(
    list.slice(0, shown),
    open,
    r => r.run,
    r => !!r.fresh,
  )
  const inShown = at >= 0 && rows.some(r => !isMore(r) && r.seq === target)
  useEffect(() => {
    if (target && known && at < 0) setFamily('all')
  }, [target, known, at, setFamily])
  const { reach } = loaded
  useEffect(() => {
    if (beyond && !feed.loading && !feed.err) reach(target)
  }, [beyond, feed.loading, feed.err, target, reach])

  const started = useRef(!!fixed)
  useEffect(() => {
    if (feed.loading) started.current = true
    else if (target && !inDetail && started.current && !feed.err && !known && !beyond)
      location.replace(recordHref('event', target))
  }, [target, known, beyond, feed.loading, feed.err, inDetail])
  useAnchorFlash(undefined, inShown, inDetail)
  const fold = clsx(FOLD, panel ? 'pr-3 pl-9' : 'pr-4 pl-11') // the row title indent
  const count = (f: string) => (f === 'all' ? all.length : all.filter(r => r.family === f).length)
  const body = (
    <>
      {/* A new subject mounts fresh rows; the clip keeps a moving row off the Bar. */}
      <div key={JSON.stringify(filter)} className="relative overflow-clip">
        {rows.map((r, n) =>
          isMore(r) ? (
            <button
              key={'m' + n}
              type="button"
              data-select-row
              onClick={() => setOpen(new Set(open).add(r.at))}
              className={fold}
            >
              +{r.n} more like these
            </button>
          ) : (
            <FeedItem key={r.key} r={r} calm={!!calm} fresh={live.has(r.seq)} played={played} />
          ),
        )}
        {!rows.length && !feed.loading && !feed.err && <Empty compact>{empty ?? 'Nothing happened here yet.'}</Empty>}
        {!rows.length && feed.loading && (
          <div className="flex justify-center py-3 text-faint">
            <Loader2 className="size-4 animate-spin" aria-label="Loading" />
          </div>
        )}
        {feed.err && !rows.length && <div className="px-3 py-2 text-12 text-fail">{feed.err}</div>}
      </div>
      {hidden > 0 ? (
        <button type="button" data-select-row onClick={() => setShown(shown + shownRows())} className={fold}>
          {feed.more ? 'Show more' : `Show more ${hidden}`}
        </button>
      ) : (
        feed.more && (
          <button
            type="button"
            data-select-row
            disabled={feed.loading}
            onClick={() => {
              setShown(shown + shownRows())
              feed.older()
            }}
            className={fold}
          >
            {feed.loading ? <Loader2 className="size-3.5 animate-spin" aria-label="Loading" /> : 'Show more'}
          </button>
        )
      )}
    </>
  )
  return (
    <>
      <Bar end={end}>
        {families &&
          FAMILIES.map(([f, label]) => {
            const n = count(f)
            if (!n && f !== 'all') return null
            return (
              <button
                key={f}
                type="button"
                aria-pressed={family === f}
                onClick={() => setFamily(f)}
                className={chip(family === f)}
              >
                {label}
                <span className="text-faint">{n}</span>
              </button>
            )
          })}
        {filters}
        <button
          type="button"
          aria-pressed={chatter}
          title="Every-turn events: sessions busy and idle, calls patrol allowed"
          onClick={() => setChatter(!chatter)}
          aria-label="Chatter"
          className={clsx(chip(chatter), 'ml-auto px-1.5')}
        >
          <MessageSquare className="size-3.5" />
        </button>
      </Bar>
      {frame ? frame(body) : body}
    </>
  )
}
