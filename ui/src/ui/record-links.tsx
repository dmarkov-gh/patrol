import { useEffect, useState, type ReactNode } from 'react'
import clsx from 'clsx'

import { getRecord, getRecordIn } from '../lib/api'
import { usePageClock } from '../lib/store'
import { Age, isUnbound, Until } from './marks'
import { RecordLink, recordHref } from './record-link'
import { Section } from './section'
import { Skeleton } from './skeleton'
import { ShowMore } from './windowed-list'

import type { RecordField, RecordIn, RecordRef, RecordView } from '../api/web'

function RefRow({ label, children }: { label: ReactNode; children: ReactNode }) {
  return (
    <div className="flex min-w-0 flex-wrap items-baseline gap-x-3 gap-y-0.5 px-4 py-1.5 text-12">
      <span className="w-[10.5rem] max-w-full flex-none font-mono break-words text-mute">{label}</span>
      <span className="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-3 gap-y-1 font-mono">{children}</span>
    </div>
  )
}

const refLink = (r: RecordRef) => <RecordLink key={r.id} kind={r.table} id={r.id} href={recordHref(r.table, r.id)} />

const groupLabel = (table: string, column: string, total: number): ReactNode => (
  <>
    {table}.<wbr />
    {column}
    <wbr />
    <span className="whitespace-nowrap"> · {total}</span>
  </>
)

// The rows of one table that reference the record through one column; `Show more M` reads the rest, page by page.
function InGroup({ table, id, group }: { table: string; id: string; group: RecordIn }) {
  const [refs, setRefs] = useState(group.refs)
  const [total, setTotal] = useState(group.total)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const hidden = total - refs.length
  const more = () => {
    setBusy(true)
    setErr('')
    getRecordIn(table, id, group.table, group.column, refs[refs.length - 1]?.id ?? '').then(
      page => {
        setRefs(r => [...r, ...page.refs])
        setTotal(page.refs.length ? page.total : refs.length)
        setBusy(false)
      },
      (e: unknown) => {
        setErr(e instanceof Error ? e.message : String(e))
        setBusy(false)
      },
    )
  }
  return (
    <div className="border-t border-line first:border-t-0">
      <RefRow label={groupLabel(group.table, group.column, total)}>{refs.map(refLink)}</RefRow>
      {err && <div className="px-4 pb-1.5 text-12 text-fail">{err}</div>}
      <ShowMore hidden={hidden} busy={busy} onShow={more} />
    </div>
  )
}

// A group of rows that reference another record than `rec`, drawn with the links of `rec`.
type Extra = { table: string; id: string; group: RecordIn }

// The references a record holds and the rows that reference it, grouped by table and column.
export function RecordLinks({ id, rec, extra }: { id: string; rec: RecordView; extra?: Extra }) {
  const out = rec.fields.filter(f => f.ref)
  const groups = rec.in.filter(g => g.total > 0)
  const more = extra && extra.group.total > 0 ? extra : undefined
  const links = rec.links ?? []
  const count = out.length + links.length + groups.length + (more ? 1 : 0)
  if (!count) return null
  return (
    <Section id={id} title="Links" count={count} fixed>
      {out.map(f => (
        <div key={f.name} className="border-t border-line first:border-t-0">
          <RefRow label={f.name}>{f.ref && refLink(f.ref)}</RefRow>
        </div>
      ))}
      {links.map(r => (
        <div key={r.table} className="border-t border-line first:border-t-0">
          <RefRow label={r.table}>{refLink(r)}</RefRow>
        </div>
      ))}
      {groups.map(g => (
        <InGroup key={g.table + '.' + g.column} table={rec.table} id={rec.id} group={g} />
      ))}
      {more && <InGroup table={more.table} id={more.id} group={more.group} />}
    </Section>
  )
}

// The columns a record's Peek shows, in order.
export const PEEK_FIELDS: Record<string, string[]> = {
  area_run: ['area', 'kind', 'result', 'started', 'tokens', 'session'],
  item_step: ['item', 'step', 'role', 'round', 'result', 'started'],
  job_run: ['status', 'exit', 'started', 'ended', 'took', 'error'],
  delivery: [
    'kind',
    'transport',
    'blocks',
    'cause_event',
    'cause_subscription',
    'cause_command',
    'about_run',
    'taken_by_run',
    'reply_to',
    'last_error',
    'not_before',
    'timeout_at',
  ],
  event: ['kind', 'actor', 'at', 'text', 'item', 'task'],
}

const PEEK_CAP = 8

const TIME = /^(at|created|updated|started|ended|deadline|due)$|_at$|^not_before$/

const text = (v: unknown) => (typeof v === 'string' ? v : JSON.stringify(v))

// A delivery column of 0 is unset (no reply, no run); in other tables 0 is a value (`exit 0`).
const empty = (table: string, v: unknown) =>
  v === null || v === undefined || v === '' || (table === 'delivery' && v === 0)

function EpochMark({ epoch }: { epoch: number }) {
  const now = usePageClock()
  if (isUnbound(epoch)) return <span className="font-mono">unbound</span>
  return epoch > now ? <Until epoch={epoch} /> : <Age epoch={epoch} />
}

function PeekValue({ f }: { f: RecordField }) {
  const r = f.ref
  if (r) {
    return (
      <RecordLink
        kind={r.table}
        id={r.id}
        bare
        href={recordHref(r.table, r.id)}
        card={PEEK_FIELDS[r.table] ? <RecordPeek table={r.table} id={r.id} /> : undefined}
      />
    )
  }
  if (f.type === 'INTEGER' && TIME.test(f.name) && typeof f.value === 'number') return <EpochMark epoch={f.value} />
  return (
    <span
      className={clsx(f.name === 'blocks' ? 'line-clamp-1' : 'line-clamp-2', 'min-w-0 flex-1 font-mono break-words')}
    >
      {text(f.value)}
    </span>
  )
}

// The key fields of a record and its link counts, drawn without scrolling.
export function RecordPeekCard({ rec }: { rec: RecordView }) {
  const want = PEEK_FIELDS[rec.table] ?? []
  const shown = want
    .map(n => rec.fields.find(f => f.name === n))
    .filter(f => f && !empty(rec.table, f.value))
    .slice(0, PEEK_CAP)
  const out = rec.fields.filter(f => f.ref).length + (rec.links?.length ?? 0)
  const groups = rec.in.filter(g => g.total > 0)
  return (
    <span className="grid min-w-0 gap-1">
      <span className="font-mono">
        {rec.table} {rec.id}
      </span>
      {shown.map(f =>
        f ? (
          <span key={f.name} className="flex min-w-0 gap-2">
            <span className="w-24 flex-none break-words text-mute">{f.name}</span>
            <PeekValue f={f} />
          </span>
        ) : null,
      )}
      <span className="flex flex-wrap gap-x-2 gap-y-0.5 border-t border-line pt-1 font-mono text-meta text-mute">
        <span>
          {out} {out === 1 ? 'link' : 'links'} out
        </span>
        {groups.map(g => (
          <span key={g.table + '.' + g.column}>
            {g.table}.{g.column} · {g.total}
          </span>
        ))}
      </span>
    </span>
  )
}

type Loaded = { key: string; rec?: RecordView; err?: string }

// A record read on mount, drawn as its Peek card.
export function RecordPeek({ table, id }: { table: string; id: string }) {
  const [loaded, setLoaded] = useState<Loaded>()
  const key = table + '/' + id
  useEffect(() => {
    const ac = new AbortController()
    getRecord(table, id, ac.signal).then(
      rec => setLoaded({ key, rec }),
      (e: unknown) => {
        if (!ac.signal.aborted) setLoaded({ key, err: e instanceof Error ? e.message : String(e) })
      },
    )
    return () => ac.abort()
  }, [table, id, key])
  const mine = loaded?.key === key ? loaded : undefined
  if (!mine) return <Skeleton />
  if (mine.err || !mine.rec) return <span className="text-fail">{mine.err}</span>
  return <RecordPeekCard rec={mine.rec} />
}
