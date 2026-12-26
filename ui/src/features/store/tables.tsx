import { useEffect, useState } from 'react'
import clsx from 'clsx'
import { ChevronRight } from 'lucide-react'

import {
  Empty,
  getTableRows,
  getTables,
  href,
  ListDetail,
  Meta,
  PatrolRow,
  PICKED,
  PickHint,
  Reason,
  RecordLink,
  recordHref,
  RecordPane,
  Section,
  ShowMore,
  Skeleton,
  useAnchor,
  useInListDetail,
  usePanel,
  usePick,
  usePickHref,
  useShown,
} from '../../sdk'
import { size } from './disk'

import type { TableInfo, TableRow } from '../../sdk'

const LABEL = 'text-label font-semibold tracking-wide text-mute uppercase'
const FIGURES_COL = 'w-32 text-right'
const MORE =
  'block w-full cursor-pointer border-t border-line px-4 py-1.5 text-left text-12 text-mute hover:bg-hover hover:text-fg disabled:cursor-default disabled:opacity-60'

const errText = (e: unknown) => (e instanceof Error ? e.message : String(e))

// A count with its thousands apart.
const count = (n: number) => String(n).replace(/\B(?=(\d{3})+$)/g, ' ')

const rowAnchor = (table: string, id: string) => `row-${table}-${id}`

// One row of an open table: its id, which picks the row inside a ListDetail, and the rows it references.
function TableRowLine({ table, r }: { table: string; r: TableRow }) {
  const anchor = rowAnchor(table, r.id)
  const inList = useInListDetail()
  const picked = usePick(anchor)
  const to = usePickHref(anchor, recordHref(table, r.id))
  return (
    <div
      id={anchor}
      data-pick={inList ? anchor : undefined}
      className={clsx(
        'flex min-w-0 flex-wrap items-baseline gap-x-3 gap-y-0.5 border-t border-line px-4 py-1.5 pl-11 text-12 first:border-t-0',
        inList && 'cursor-pointer',
        picked && PICKED,
      )}
    >
      <RecordLink kind={table} id={r.id} href={to} bare row />
      {r.refs.map(ref => (
        <RecordLink key={ref.table + '.' + ref.id} kind={ref.table} id={ref.id} href={recordHref(ref.table, ref.id)} />
      ))}
    </div>
  )
}

// A table's newest rows, each its key and the rows it references; `Show more N` reads the next page.
function Rows({ table }: { table: string }) {
  const [rows, setRows] = useState<TableRow[]>([])
  const [total, setTotal] = useState(0)
  const [loaded, setLoaded] = useState(false)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  useEffect(() => {
    const ac = new AbortController()
    getTableRows(table, '', ac.signal).then(
      page => {
        if (ac.signal.aborted) return
        setRows(page.rows)
        setTotal(page.total)
        setLoaded(true)
      },
      (e: unknown) => {
        if (ac.signal.aborted) return
        setErr(errText(e))
        setLoaded(true)
      },
    )
    return () => ac.abort()
  }, [table])
  const more = () => {
    setBusy(true)
    setErr('')
    getTableRows(table, rows[rows.length - 1]?.id ?? '').then(
      page => {
        setRows(r => [...r, ...page.rows])
        setTotal(page.rows.length ? page.total : rows.length)
        setBusy(false)
      },
      (e: unknown) => {
        setErr(errText(e))
        setBusy(false)
      },
    )
  }
  const hidden = total - rows.length
  return (
    <div className="border-t border-line bg-hover/30">
      {!loaded && <Skeleton />}
      {loaded && !rows.length && !err && <Empty compact>No rows.</Empty>}
      {rows.map(r => (
        <TableRowLine key={r.id} table={table} r={r} />
      ))}
      {err && (
        <div className="px-4 py-1.5 pl-11">
          <Reason>{err}</Reason>
        </div>
      )}
      {hidden > 0 && (
        <button type="button" data-select-row disabled={busy} onClick={more} className={clsx(MORE, 'pl-11')}>
          Show more {hidden}
        </button>
      )}
    </div>
  )
}

function Owner({ owner }: { owner: string }) {
  if (!owner) return <span className="text-faint">unowned</span>
  return (
    <a href={href('patrol', 'feature', owner)} className="relative z-10 text-accent hover:underline">
      {owner}
    </a>
  )
}

function TableLine({ t }: { t: TableInfo }) {
  const [open, setOpen] = useState(false)
  const anchor = useAnchor()
  const [opened, setOpened] = useState('')
  if (anchor !== opened && anchor.startsWith(`row-${t.table}-`)) {
    setOpened(anchor)
    setOpen(true)
  }
  return (
    <div id={'table-' + t.table}>
      <PatrolRow
        className="hover:bg-hover/70"
        lead={
          <ChevronRight
            className={clsx('mt-0.5 size-4 flex-none text-faint transition-transform', open && 'rotate-90')}
            aria-hidden
          />
        }
        title={
          <button
            type="button"
            data-list-row
            aria-expanded={open}
            onClick={() => setOpen(!open)}
            className="block cursor-pointer text-left font-mono after:absolute after:inset-0 after:content-[''] focus-visible:outline-none focus-visible:after:ring-2 focus-visible:after:ring-accent focus-visible:after:ring-inset"
          >
            {t.table}
          </button>
        }
        right={
          <span className={clsx(FIGURES_COL, 'text-mute tabular-nums')}>
            <span className="text-fg">{count(t.rows)}</span>
            {' · ' + size(t.bytes)}
          </span>
        }
        nowrap
      >
        <Meta items={[<Owner key="owner" owner={t.owner} />]} />
      </PatrolRow>
      {open && <Rows table={t.table} />}
    </div>
  )
}

function Head() {
  const panel = usePanel()
  return (
    <div className={clsx('flex items-center py-1.5', LABEL, panel ? 'gap-x-2 px-3' : 'gap-x-3 px-4')}>
      <span className={clsx('flex-1', panel ? 'pl-6' : 'pl-7')}>Table · owner</span>
      <span className={FIGURES_COL}>Rows · size</span>
    </div>
  )
}

// Every schema table with its owner feature, row count and size; a table opens to its newest rows. Reads on mount, not the Board.
export function Tables() {
  const [tables, setTables] = useState<TableInfo[]>()
  const [err, setErr] = useState('')
  useEffect(() => {
    const ac = new AbortController()
    getTables(ac.signal).then(
      t => setTables(t),
      (e: unknown) => {
        if (!ac.signal.aborted) setErr(errText(e))
      },
    )
    return () => ac.abort()
  }, [])
  const { shown, hidden, more } = useShown(
    tables ?? [],
    (t, a) => a === 'table-' + t.table || a.startsWith(`row-${t.table}-`),
  )
  const total = tables ? ` · ${size(tables.reduce((a, t) => a + t.bytes, 0))}` : ''
  const names = (tables ?? []).map(t => t.table).sort((a, b) => b.length - a.length)
  const detail = (anchor: string, gone: boolean) => {
    const table = names.find(n => anchor.startsWith(`row-${n}-`))
    const id = table ? anchor.slice(`row-${table}-`.length) : ''
    return table && id ? <RecordPane table={table} id={id} gone={gone} aside={<PickHint />} /> : undefined
  }
  return (
    <ListDetail detail={detail}>
      <Section id="store-tables" title="Tables" count={tables ? `${tables.length}${total}` : undefined} fixed>
        {err && (
          <div className="px-4 py-2">
            <Reason>{err}</Reason>
          </div>
        )}
        {!tables && !err && <Skeleton />}
        {tables && !tables.length && <Empty>No tables.</Empty>}
        {tables && tables.length > 0 && (
          <>
            <Head />
            {shown.map(t => (
              <TableLine key={t.table} t={t} />
            ))}
            <ShowMore hidden={hidden} onShow={more} />
          </>
        )}
      </Section>
    </ListDetail>
  )
}
