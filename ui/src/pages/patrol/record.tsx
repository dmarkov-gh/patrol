import { useEffect, useMemo, useState, type ReactNode } from 'react'
import clsx from 'clsx'

import { getRecord } from '../../lib/api'
import { replaceRoute, usePanel } from '../../lib/route'
import { Fields } from '../../ui/fields'
import { useRecordDrawn } from '../../ui/list-detail'
import { Age, Tag } from '../../ui/marks'
import { HeadChips, PageHead } from '../../ui/page-head'
import { recordFields } from '../../ui/record-link'
import { RecordLinks } from '../../ui/record-links'
import { Empty, Section } from '../../ui/section'
import { Skeleton } from '../../ui/skeleton'
import { TabStrip, type TabItem } from '../../ui/tab-strip'
import { deliveryView, Timeline } from './record-delivery'

import type { RecordView } from '../../api/web'

type Loaded = { key: string; rec?: RecordView; err?: string; last?: RecordView }

const keyOf = (table: string, id: string) => table + '/' + id

// The text of a record's column, if it holds a non-empty string.
const word = (rec: RecordView, name: string): string | undefined => {
  const v = rec.fields.find(f => f.name === name)?.value
  return typeof v === 'string' && v ? v : undefined
}

// The route that shows `rec` better than this one: an item opens the page of its kind, a table its owner's route.
function redirectOf(rec: RecordView, table: string, id: string, owner?: string): string[] | undefined {
  if (table === 'item') {
    const kind = word(rec, 'kind')
    const task = word(rec, 'task')
    if (kind === 'issue') return ['issues', 'issue', id]
    if (kind === 'part' && task) return ['task', task, 'part', id]
    if (kind === 'review') return ['reviews', id]
    return undefined
  }
  if (rec.owner && rec.owner !== owner) return ['patrol', 'feature', rec.owner, 'record', table, id]
  return undefined
}

// The time columns that hold a value, oldest first.
function History({ rec }: { rec: RecordView }) {
  const times = recordFields(rec)
    .flatMap(f => (f.time && typeof f.value === 'number' && f.value > 0 ? [{ key: f.key, at: f.value }] : []))
    .sort((a, b) => a.at - b.at)
  if (!times.length) return null
  return (
    <Section id="record:history" title="History" count={times.length}>
      {times.map(t => (
        <div key={t.key} className="flex min-w-0 items-baseline gap-3 px-4 py-1.5 text-12">
          <span className="w-36 flex-none font-mono break-all text-mute">{t.key}</span>
          <Age epoch={t.at} />
        </div>
      ))}
    </Section>
  )
}

const VIEWED = new Set(['delivery', 'subscription'])

function Plain({ rec }: { rec: RecordView }) {
  return (
    <>
      <Fields id="record:fields" fields={recordFields(rec)} />
      <History rec={rec} />
    </>
  )
}

const TABS: TabItem[] = [
  { id: 'view', label: 'View' },
  { id: 'raw', label: 'Raw' },
]

// A delivery or a subscription as its view, its raw columns one tab away; the timeline stays under both.
function Viewed({ rec }: { rec: RecordView }) {
  const [tab, setTab] = useState('view')
  return (
    <>
      <div data-sub-block="Details" className="card overflow-hidden">
        <TabStrip tabs={TABS} value={tab} onChange={setTab} label="Record" />
        {tab === 'raw' ? <Fields id="record:fields" fields={recordFields(rec)} /> : deliveryView(rec)}
      </div>
      <Timeline rec={rec} />
    </>
  )
}

function Head({ table, id, chips }: { table: string; id: string; chips: ReactNode[] }) {
  return <PageHead title={`${table} ${id}`} wrap meta={<HeadChips items={chips} />} />
}

// A record in full: its head (`head` replaces the page head), links out and in, every column and its times.
export function RecordBody({ rec, head }: { rec: RecordView; head?: ReactNode }) {
  const panel = usePanel()
  return (
    <div className={clsx('flex min-w-0 flex-col gap-3', panel && 'pb-3')}>
      <div>
        {head !== undefined ? (
          head
        ) : (
          <Head table={rec.table} id={rec.id} chips={[rec.table, word(rec, 'kind'), word(rec, 'state')]} />
        )}
      </div>
      <RecordLinks id="record:links" rec={rec} />
      {VIEWED.has(rec.table) ? <Viewed rec={rec} /> : <Plain rec={rec} />}
    </div>
  )
}

// Reads `table/id`, again when `again` changes; the last answer for this key.
function useRecord(table: string, id: string, again?: unknown): Loaded | undefined {
  const [loaded, setLoaded] = useState<Loaded>()
  const key = keyOf(table, id)
  useEffect(() => {
    const ac = new AbortController()
    getRecord(table, id, ac.signal).then(
      rec => setLoaded({ key, rec }),
      (e: unknown) => {
        if (ac.signal.aborted) return
        const err = e instanceof Error ? e.message : String(e)
        setLoaded(prev => ({ key, err, last: prev?.key === key ? (prev.rec ?? prev.last) : undefined }))
      },
    )
    return () => ac.abort()
  }, [table, id, key, again])
  return loaded?.key === key ? loaded : undefined
}

const noSuch = (err?: string) => /no such record/i.test(err ?? '')

// The one-line head of a record beside its list: `table id`, its kind, a note on the right.
export function PaneHead({
  table,
  id,
  kind,
  chip,
  aside,
}: {
  table: string
  id: string
  kind?: string
  chip?: ReactNode
  aside?: ReactNode
}) {
  return (
    <div className="flex min-w-0 items-baseline gap-2 border-b border-line px-4 py-2 text-12">
      <span className="font-mono break-all text-fg">
        {table} {id}
      </span>
      {kind && <span className="text-mute">· {kind}</span>}
      {chip}
      {aside && <span className="ml-auto flex-none">{aside}</span>}
    </div>
  )
}

// A record that is not there: one read before has a `deleted` chip over what was last read, dimmed.
export function RecordDeleted({
  table,
  id,
  rec,
  aside,
}: {
  table: string
  id: string
  rec?: RecordView
  aside?: ReactNode
}) {
  const head = (
    <PaneHead
      table={table}
      id={id}
      kind={rec && word(rec, 'kind')}
      chip={rec && <Tag tone="fail">deleted</Tag>}
      aside={aside}
    />
  )
  if (!rec)
    return (
      <div className="flex min-w-0 flex-col">
        {head}
        <Empty>No such record.</Empty>
      </div>
    )
  return (
    <div className="flex min-w-0 flex-col">
      {head}
      <div className="opacity-60">
        <RecordBody rec={rec} head={null} />
      </div>
    </div>
  )
}

// A record in place beside its list, with no crumbs or redirect; `gone` reads it again.
export function RecordPane({
  table,
  id,
  gone,
  aside,
}: {
  table: string
  id: string
  gone?: boolean
  aside?: ReactNode
}) {
  const mine = useRecord(table, id, !!gone)
  useRecordDrawn(!!mine)
  if (!mine) return <Skeleton />
  if (mine.rec)
    return (
      <RecordBody
        rec={mine.rec}
        head={<PaneHead table={table} id={id} kind={word(mine.rec, 'kind')} aside={aside} />}
      />
    )
  if (noSuch(mine.err)) return <RecordDeleted table={table} id={id} rec={mine.last} aside={aside} />
  return (
    <div className="flex min-w-0 flex-col">
      <PaneHead table={table} id={id} aside={aside} />
      <div className="px-4 py-6 text-center text-body text-fail">{mine.err}</div>
    </div>
  )
}

// The record the route names, read from the API; `owner` is the feature the route names, if any.
export function RecordRoute({ table, id, owner }: { table: string; id: string; owner?: string }) {
  const mine = useRecord(table, id)
  const to = useMemo(() => (mine?.rec ? redirectOf(mine.rec, table, id, owner) : undefined), [mine, table, id, owner])
  useEffect(() => {
    if (to) replaceRoute(...to)
  }, [to])
  if (!mine || to) return <Skeleton />
  if (mine.rec) return <RecordBody rec={mine.rec} />
  return (
    <div className="flex min-w-0 flex-col">
      <Head table={table} id={id} chips={[table]} />
      {noSuch(mine.err) ? (
        <Empty>No such record.</Empty>
      ) : (
        <div className="px-4 py-6 text-center text-body text-fail">{mine.err}</div>
      )}
    </div>
  )
}
