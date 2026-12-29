import { Fragment, useCallback, useEffect, useRef, useState, type ReactNode } from 'react'
import clsx from 'clsx'

import {
  Age,
  clockTime,
  Empty,
  errorText,
  featureHref,
  isDry,
  OpenLink,
  pageFetch,
  RUNTIME_ROUTE,
  Section,
  spanText,
  Spark,
  useBoard,
  useFold,
  Widget,
  type CardMode,
} from '../../sdk'
import { bytesText, CommitsTile, heading, mib, readTab, SectionRows, StorageLine, Tile } from './runtime-page'

import type { TabReading } from './runtime-page'
import type { Entry, Opened, Pool, VitalsDay, VitalsPoint, VitalsQuery as Query, Reading } from '../../sdk'

const RUNTIME_ID = 'patrol-runtime'
export const RUNTIME_POLL_MS = 5000

const TOP = 5

// The latest reading and when it came: polled while `on`, else read once for the header's uptime. The tab's numbers
// are set with the reading, so they add no commit.
export function useRuntime(on: boolean) {
  const [got, setGot] = useState<{ reading: Reading; seen: number; tab: TabReading | null } | null>(null)
  const [err, setErr] = useState('')
  const have = useRef(false)
  useEffect(() => {
    const ac = new AbortController()
    const read = () => {
      if (document.visibilityState !== 'visible' || isDry() || (!on && have.current)) return
      pageFetch('/patrol/api/runtime', { signal: ac.signal, headers: { Accept: 'application/json' } })
        .then(r => (r.ok ? r.json() : Promise.reject(new Error(r.status + ' ' + r.statusText))))
        .then(async (v: Reading) => [v, on ? await readTab() : null] as const)
        .then(
          ([v, tab]) => {
            if (ac.signal.aborted) return
            have.current = true
            setGot({ reading: v, seen: Date.now(), tab })
            setErr('')
          },
          (e: unknown) => ac.signal.aborted || setErr(errorText(e)),
        )
    }
    read()
    const timer = on ? setInterval(read, RUNTIME_POLL_MS) : undefined
    const onVisible = () => read()
    document.addEventListener('visibilitychange', onVisible)
    return () => {
      clearInterval(timer)
      document.removeEventListener('visibilitychange', onVisible)
      ac.abort()
    }
  }, [on])
  return { reading: got?.reading ?? null, seen: got?.seen ?? 0, tab: got?.tab ?? null, err }
}

export function upText(s: number): string {
  return s < 60 ? s + 's' : spanText(s)
}

// The uptime as of now: the reading's, plus the time since it came.
export const upNow = (r: Reading, seen: number) =>
  upText(r.uptime_s + Math.max(0, Math.floor((Date.now() - seen) / 1000)))

export type RuntimePart = {
  id: 'overview' | 'database' | 'jobs' | 'goroutines' | 'tabs' | 'tab' | 'day' | 'captures'
  group: 'server' | 'page' | 'history'
  title: string
  line: string
  live?: boolean // `line` depends on when the page is read
}

const counted = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`

// The parts of Runtime, each with its main number; `line` is empty until what it counts is read.
export function runtimeParts(
  r: Reading | null,
  tab: TabReading | null,
  day?: VitalsDay | null,
  captures?: Entry[] | null,
): RuntimePart[] {
  const part = (group: RuntimePart['group'], id: RuntimePart['id'], title: string, line: string) => ({
    id,
    group,
    title,
    line,
  })
  return [
    part('server', 'overview', 'Overview', r ? mib(r.heap_live) + ' heap' : ''),
    part('server', 'database', 'Database', r ? counted(r.writer.length, 'writer hold') : ''),
    part('server', 'jobs', 'Jobs', r ? r.busy.length + ' running' : ''),
    part('server', 'goroutines', 'Goroutines', r ? counted(r.goroutines, 'goroutine') : ''),
    part('page', 'tabs', 'All tabs', r ? bytesText(r.stream_per_min) + '/min changes' : ''),
    { ...part('page', 'tab', 'This tab', tab ? tab.commits.perMin + ' commits/min' : ''), live: true },
    part('history', 'day', 'Last day', day ? counted(day.starts.length, 'reload') : ''),
    part('history', 'captures', 'Captures', captures ? counted(captures.length, 'capture') : ''),
  ]
}

const ageText = (ms: number) => (ms < 1000 ? ms + 'ms' : Math.round(ms / 100) / 10 + 's')

const HISTORY_BUCKETS = 96

// The last day of minute points, read once each time `on` turns on.
export function useDay(on = true) {
  const [day, setDay] = useState<VitalsDay | null>(null)
  const [err, setErr] = useState('')
  useEffect(() => {
    if (!on || isDry()) return
    const ac = new AbortController()
    pageFetch('/patrol/api/runtime/history', { signal: ac.signal, headers: { Accept: 'application/json' } })
      .then(r => (r.ok ? r.json() : Promise.reject(new Error(r.status + ' ' + r.statusText))))
      .then(
        (v: VitalsDay) => {
          setDay(Array.isArray(v?.points) ? v : null)
          setErr('')
        },
        (e: unknown) => ac.signal.aborted || setErr(errorText(e)),
      )
    return () => ac.abort()
  }, [on])
  return { day, err }
}

const MINUTE = 60

// The series cut to at most `n` buckets by taking each bucket's largest value, so a spike stays in view; a bucket with
// no value is a gap.
function bucketed(values: (number | undefined)[], n: number): (number | undefined)[] {
  if (values.length <= n) return values
  const size = values.length / n
  return Array.from({ length: n }, (_, i) => {
    const from = Math.floor(i * size)
    const got = values.slice(from, Math.max(Math.floor((i + 1) * size), from + 1)).filter(v => v !== undefined)
    return got.length ? Math.max(...got) : undefined
  })
}

// One series of the day on the minute grid, `undefined` where no point was taken: patrol was off.
function onGrid(day: VitalsDay, first: number, size: number, pick: (p: VitalsPoint, i: number) => number | undefined) {
  const out: (number | undefined)[] = Array.from({ length: size }, () => undefined)
  day.points.forEach((p, i) => {
    out[Math.round((p.at - first) / MINUTE)] = pick(p, i)
  })
  return out
}

// One series of the day as a sparkline, with its largest value, and a mark where each reload fell on the minute grid.
function DayRow({
  label,
  values,
  first,
  starts,
  text,
  bare,
}: {
  label: string
  values: (number | undefined)[]
  first: number
  starts: number[]
  text: (v: number) => string
  bare?: boolean
}) {
  const max = Math.max(...values.filter(v => v !== undefined), 1)
  const last = values.length - 1
  return (
    <div className="flex items-center gap-2 text-12">
      <span className="w-24 flex-none text-mute">{label}</span>
      <div className="relative min-w-0 flex-1">
        <Spark points={bucketed(values, HISTORY_BUCKETS)} max={max} label={label + ' over the last day'} />
        {starts
          .map(s => (s - first) / MINUTE)
          .filter(at => at >= 0 && at <= last)
          .map(at => (
            <span
              key={at}
              data-reload
              title={'reload ' + clockTime(first + at * MINUTE)}
              className="absolute top-0 h-full w-px bg-fail/50"
              style={{ left: (last > 0 ? at / last : 0) * 100 + '%' }}
            />
          ))}
      </div>
      <span className={clsx('flex-none text-right text-faint tabular-nums', bare ? 'w-24 whitespace-nowrap' : 'w-16')}>
        max {text(max)}
      </span>
    </div>
  )
}

// A day of readings: goroutines, heap, allocation rate, pool waits per minute and the longest writer hold.
export function DayBlock({ day, bare }: { day: VitalsDay | null; bare?: boolean }): ReactNode {
  if (!day || day.points.length === 0) return null
  const first = day.points[0].at
  const size = Math.round((day.points[day.points.length - 1].at - first) / MINUTE) + 1
  const row = (label: string, pick: (p: VitalsPoint, i: number) => number | undefined, text: (v: number) => string) => (
    <DayRow
      label={label}
      values={onGrid(day, first, size, pick)}
      first={first}
      starts={day.starts}
      text={text}
      bare={bare}
    />
  )
  // A pool's waits count since the process started: a minute's waits are the rise over the minute before, none across a gap or a reload.
  const waits = (p: VitalsPoint, i: number) => {
    const before = day.points[i - 1]
    return before && p.at - before.at <= MINUTE * 1.5 ? Math.max(p.pool_waits - before.pool_waits, 0) : undefined
  }
  return (
    <div className={clsx('flex flex-col gap-1.5', !bare && 'border-t border-line px-3 py-2.5')}>
      <div className={heading}>Last 24 hours</div>
      {row(
        'goroutines',
        p => p.goroutines,
        v => String(v),
      )}
      {row(
        'heap live',
        p => p.heap_live,
        v => mib(v),
      )}
      {row(
        'alloc rate',
        p => p.alloc_rate,
        v => mib(v) + '/s',
      )}
      {row('pool waits', waits, v => String(v))}
      {row(
        'longest hold',
        p => p.longest_hold_ms,
        v => v + 'ms',
      )}
    </div>
  )
}

function PoolRow({ name, p }: { name: string; p: Pool }) {
  const used = p.max > 0 ? Math.min(100, (p.in_use / p.max) * 100) : 0
  return (
    <div>
      <div className="flex items-baseline gap-2 text-12">
        <span className="font-mono text-12h font-medium">{name}</span>
        <span className="min-w-0 flex-1 truncate text-mute">
          {p.in_use} in use · {p.idle} idle · max {p.max}
        </span>
        <span className="whitespace-nowrap text-faint">
          {p.waits} waits · {p.wait_ms}ms
        </span>
      </div>
      <div
        role="meter"
        aria-label={name + ' pool in use'}
        aria-valuemin={0}
        aria-valuemax={p.max}
        aria-valuenow={p.in_use}
        className="mt-1 h-1.5 overflow-hidden rounded-full bg-line"
      >
        <div className="h-full rounded-full bg-accent" style={{ width: used + '%' }} />
      </div>
    </div>
  )
}

type FuncRow = { key: string; name: string; count: number; mark?: boolean; stack?: string[] }

const rowClass = 'flex w-full flex-col items-stretch py-0.5 text-left text-12'
const stackRowClass =
  'flex min-h-6 w-full cursor-pointer flex-col items-stretch py-0.5 text-left text-12 hover:bg-hover/60'
const labelClass = 'min-w-0 font-mono break-all'
const extrasClass = 'flex items-center gap-2'

// Counted rows under a heading, the top few until `expanded` or Show all opens them all; a row with a stack expands to show it.
export function Funcs({ heading: title, rows, expanded }: { heading: string; rows: FuncRow[]; expanded?: boolean }) {
  const [open, setOpen] = useState(false)
  const [stacks, setStacks] = useState<string[]>([])
  const all = !!expanded || open
  const shown = all ? rows : rows.slice(0, TOP)
  const top = Math.max(1, ...rows.map(f => f.count))
  const flip = (key: string) => setStacks(s => (s.includes(key) ? s.filter(k => k !== key) : [...s, key]))
  return (
    <div>
      <div className={heading}>{title}</div>
      {shown.map(f => {
        const cells = (
          <>
            <span className={labelClass}>{f.name}</span>
            <span className={extrasClass}>
              {f.mark && (
                <span className="flex-none rounded border border-line px-1 text-10 font-medium tracking-wide text-accent uppercase">
                  db wait
                </span>
              )}
              <span aria-hidden className="h-1 w-20 flex-none overflow-hidden rounded-full bg-line">
                <span className="block h-full rounded-full bg-mute" style={{ width: (f.count / top) * 100 + '%' }} />
              </span>
              <span className="w-8 flex-none text-right text-mute tabular-nums">{f.count}</span>
            </span>
          </>
        )
        if (!f.stack)
          return (
            <div key={f.key} className={rowClass}>
              {cells}
            </div>
          )
        const shownStack = stacks.includes(f.key)
        return (
          <div key={f.key}>
            <button type="button" aria-expanded={shownStack} onClick={() => flip(f.key)} className={stackRowClass}>
              {cells}
            </button>
            {shownStack && (
              <pre className="overflow-x-auto py-1 pl-3 font-mono text-time text-mute">{f.stack.join('\n')}</pre>
            )}
          </div>
        )
      })}
      {rows.length > TOP && !expanded && (
        <button
          type="button"
          onClick={() => setOpen(!open)}
          className="inline-flex min-h-6 cursor-pointer items-center text-12 text-accent hover:underline"
        >
          {all ? 'Show less' : `Show more ${rows.length - TOP}`}
        </button>
      )}
    </div>
  )
}

export function Holds({ list, expanded }: { list: Reading['writer']; expanded?: boolean }) {
  const [open, setOpen] = useState(false)
  const all = !!expanded || open
  const shown = all ? list : list.slice(0, TOP)
  return (
    <div>
      <div className={heading}>Writer holds · {list.length}</div>
      {shown.map((h, i) => (
        <div key={i} className="flex flex-col py-0.5 text-12">
          <span className={labelClass}>{h.label}</span>
          <span className={extrasClass}>
            {h.open && (
              <span className="flex-none rounded-md border border-line bg-panel px-1.5 text-time text-fail">open</span>
            )}
            <span className="flex-none whitespace-nowrap text-mute tabular-nums">{ageText(h.age_ms)}</span>
            <span className="flex-none whitespace-nowrap text-faint tabular-nums">
              {clockTime(Date.parse(String(h.at)) / 1000)}
            </span>
          </span>
        </div>
      ))}
      {list.length === 0 && <span className="text-12 text-faint">none over 100ms</span>}
      {list.length > TOP && !expanded && (
        <button
          type="button"
          onClick={() => setOpen(!open)}
          className="inline-flex min-h-6 cursor-pointer items-center text-12 text-accent hover:underline"
        >
          {all ? 'Show less' : `Show more ${list.length - TOP}`}
        </button>
      )}
    </div>
  )
}

function usText(us: number): string {
  if (us < 1000) return us + 'µs'
  if (us < 1e6) return Math.round(us / 100) / 10 + 'ms'
  return Math.round(us / 1e5) / 10 + 's'
}

// One pool's callers by total statement time, in the given order.
export function Queries({ pool, list, expanded }: { pool: string; list: Query[]; expanded?: boolean }) {
  const [open, setOpen] = useState(false)
  const all = !!expanded || open
  const shown = all ? list : list.slice(0, TOP)
  const top = list[0]?.total_us || 1
  return (
    <div>
      <div className={heading}>Queries by caller · {pool}</div>
      {list.length === 0 && <span className="text-12 text-faint">none</span>}
      {shown.map(q => (
        <div key={q.label} className="flex flex-col py-0.5 text-12">
          <span className={labelClass}>{q.label}</span>
          <span className={extrasClass}>
            <span aria-hidden className="h-1 w-20 flex-none overflow-hidden rounded-full bg-line">
              <span className="block h-full rounded-full bg-mute" style={{ width: (q.total_us / top) * 100 + '%' }} />
            </span>
            <span className="flex-none text-mute tabular-nums" title={'longest ' + usText(q.longest_us)}>
              {usText(q.total_us)}
            </span>
            <span className="flex-none text-faint tabular-nums">{q.count}×</span>
          </span>
        </div>
      ))}
      {list.length > TOP && !expanded && (
        <button
          type="button"
          onClick={() => setOpen(!open)}
          className="inline-flex min-h-6 cursor-pointer items-center text-12 text-accent hover:underline"
        >
          {all ? 'Show less' : `Show more ${list.length - TOP}`}
        </button>
      )}
    </div>
  )
}

// The full board first, the other route sets by bytes.
export function Streams({ list, expanded }: { list: Reading['streams']; expanded?: boolean }) {
  const [open, setOpen] = useState(false)
  const all = !!expanded || open
  const full = (s: Reading['streams'][number]) => Number(s.routes.join() === '*')
  const sorted = [...list].sort((a, b) => full(b) - full(a) || b.bytes - a.bytes)
  const shown = all ? sorted : sorted.slice(0, TOP)
  return (
    <div>
      <div className={heading}>Stream · last hour</div>
      {list.length === 0 && <span className="text-12 text-faint">no stream in the last hour</span>}
      {shown.map(s => {
        const routes = s.routes.join(', ')
        const name = routes === '*' ? 'full board' : routes
        const label = s.phone ? `phone · ${name}` : name
        return (
          <div key={label} className="flex flex-col py-0.5 text-12">
            <span className={labelClass}>{label}</span>
            <span className="text-mute tabular-nums">
              {bytesText(s.per_min)}/min after the first board · {bytesText(s.bytes)} sent · {s.open} open
            </span>
            <span className="text-mute tabular-nums">
              {upText(s.open_s)} open time · {s.opens} opened · first boards {bytesText(s.first_bytes)} sent
            </span>
            {!!s.patched_opens && (
              <span className="text-mute tabular-nums">
                {s.patched_opens} opened with a patch · {bytesText(s.patched_bytes)} sent
              </span>
            )}
            {!!s.keys?.length && (
              <span className="break-words text-faint tabular-nums">
                patches raw, before gzip:{' '}
                {s.keys.map(k => (
                  <Fragment key={k.key}>
                    <span className="inline-block max-w-full">
                      {k.key} {bytesText(k.bytes)} ·
                    </span>{' '}
                  </Fragment>
                ))}
                <span className="inline-block max-w-full">all keys {bytesText(s.patch_bytes)}</span>
              </span>
            )}
            {s.wire?.map(w => (
              <span key={w.key} className="pl-3 text-faint tabular-nums">
                <span className="break-all">{w.key}</span>{' '}
                <span className="whitespace-nowrap">
                  {bytesText(w.bytes)} · sends {w.sends}
                </span>
              </span>
            ))}
          </div>
        )
      })}
      {list.length > TOP && !expanded && (
        <button
          type="button"
          onClick={() => setOpen(!open)}
          className="inline-flex min-h-6 cursor-pointer items-center text-12 text-accent hover:underline"
        >
          {all ? 'Show less' : `Show more ${list.length - TOP}`}
        </button>
      )}
    </div>
  )
}

// What the busy jobs are called on the page, else their ids.
function useJobLabels(): (id: string) => string {
  const b = useBoard()
  const labels = new Map([...(b?.jobs ?? []), ...(b?.other_jobs ?? [])].map(j => [j.name, j.label]))
  return id => labels.get(id) ?? id
}

type FeatureLine = { name: string; goroutines: number; busy: string[] }

// A row per feature: its goroutines and the busy jobs it owns, the busiest first; "-" holds the unlabelled goroutines
// and the busy jobs no feature owns. The top few until `expanded` or Show more opens them all.
export function FeatureTable({ r, expanded }: { r: Reading; expanded?: boolean }) {
  const b = useBoard()
  const label = useJobLabels()
  const [open, setOpen] = useState(false)
  const listed = r.features ?? []
  if (listed.length === 0) return null
  const known = new Set((b?.features ?? []).map(f => f.name))
  const ownerOf = (id: string) => (b?.features ?? []).find(f => f.jobs?.includes(id))?.name ?? '-'
  const lines = new Map<string, FeatureLine>(
    listed.map(f => [f.name, { name: f.name, goroutines: f.goroutines, busy: [] }]),
  )
  for (const id of r.busy) {
    const name = ownerOf(id)
    const line = lines.get(name) ?? { name, goroutines: 0, busy: [] }
    line.busy.push(label(id))
    lines.set(name, line)
  }
  const rows = [...lines.values()].sort((a, c) => c.goroutines - a.goroutines || a.name.localeCompare(c.name))
  const all = !!expanded || open
  const shown = all ? rows : rows.slice(0, TOP)
  const top = Math.max(1, ...rows.map(f => f.goroutines))
  return (
    <div>
      <div className={heading}>Goroutines by feature · {r.goroutines}</div>
      {shown.map(f => (
        <div key={f.name} className={rowClass}>
          {known.has(f.name) ? (
            <a href={featureHref(f.name)} className={clsx(labelClass, 'text-accent hover:underline')}>
              {f.name}
            </a>
          ) : (
            <span className={labelClass}>{f.name}</span>
          )}
          <span className={extrasClass}>
            <span aria-hidden className="h-1 w-20 flex-none overflow-hidden rounded-full bg-line">
              <span className="block h-full rounded-full bg-mute" style={{ width: (f.goroutines / top) * 100 + '%' }} />
            </span>
            <span className="w-8 flex-none text-right text-mute tabular-nums">{f.goroutines}</span>
            {f.busy.length > 0 && <span className="min-w-0 text-mute">busy · {f.busy.join(' · ')}</span>}
          </span>
        </div>
      ))}
      {rows.length > TOP && !expanded && (
        <button
          type="button"
          onClick={() => setOpen(!open)}
          className="inline-flex min-h-6 cursor-pointer items-center text-12 text-accent hover:underline"
        >
          {all ? 'Show less' : `Show more ${rows.length - TOP}`}
        </button>
      )}
    </div>
  )
}

export const poolsOf = (r: Reading) => Object.entries(r.pools).sort(([a], [b]) => a.localeCompare(b))

export function Tiles({ r }: { r: Reading }) {
  return (
    <div className="grid grid-cols-4 gap-1.5">
      <Tile value={String(r.goroutines)} label="goroutines" />
      <Tile value={mib(r.heap_live)} label="heap live" />
      <Tile value={mib(r.alloc_rate) + '/s'} label="alloc rate" />
      <Tile value={Math.round(r.gc_cpu * 1000) / 10 + '%'} label="GC CPU" />
    </div>
  )
}

export function Pools({ r }: { r: Reading }) {
  return (
    <div className="flex flex-col gap-2">
      {poolsOf(r).map(([name, p]) => (
        <PoolRow key={name} name={name} p={p} />
      ))}
    </div>
  )
}

function PartHead({ title, note }: { title: string; note?: string }) {
  return (
    <h3 className="text-body font-semibold">
      {title}
      {note && <span className="font-normal text-mute"> · {note}</span>}
    </h3>
  )
}

function buildLabel(name: string, at: unknown) {
  return (
    <>
      {name} · <Age epoch={Date.parse(String(at)) / 1000} />
    </>
  )
}

export function PageTiles({ r }: { r: Reading }) {
  const { last, worst } = r.builds
  return (
    <div className="grid grid-cols-3 gap-1.5">
      <Tile value={bytesText(r.stream_per_min)} label="changes/min" />
      <Tile value={last ? usText(last.took_us) : '—'} label={last ? buildLabel('last build', last.at) : 'last build'} />
      <Tile value={worst ? usText(worst.took_us) : '—'} label={worst ? buildLabel('worst', worst.at) : 'worst build'} />
    </div>
  )
}

// The sections of the last hour's worst build, longest first.
export function WorstBuild({ worst, expanded }: { worst: Reading['builds']['worst']; expanded?: boolean }) {
  const [open, setOpen] = useState(false)
  const all = !!expanded || open
  const list = worst?.sections ?? []
  const shown = all ? list : list.slice(0, TOP)
  const top = list[0]?.took_us || 1
  return (
    <div>
      <div className={heading}>Worst build · last hour</div>
      {!worst && <span className="text-12 text-faint">no build in the last hour</span>}
      {shown.map(s => (
        <div key={s.name} className="flex flex-col py-0.5 text-12">
          <span className={labelClass}>{s.name}</span>
          <span className={extrasClass}>
            <span aria-hidden className="h-1 w-20 flex-none overflow-hidden rounded-full bg-line">
              <span className="block h-full rounded-full bg-mute" style={{ width: (s.took_us / top) * 100 + '%' }} />
            </span>
            <span className="flex-none text-mute tabular-nums">{usText(s.took_us)}</span>
          </span>
        </div>
      ))}
      {list.length > TOP && !expanded && (
        <button
          type="button"
          onClick={() => setOpen(!open)}
          className="inline-flex min-h-6 cursor-pointer items-center text-12 text-accent hover:underline"
        >
          {all ? 'Show less' : `Show more ${list.length - TOP}`}
        </button>
      )}
    </div>
  )
}

// `bare` leaves out the divider and the head.
export function TabPart({ tab, expanded, bare }: { tab: TabReading; expanded?: boolean; bare?: boolean }) {
  const { commits, top } = tab.commits
  return (
    <div className={clsx('flex flex-col gap-3', !bare && 'border-t border-line pt-3')}>
      {!bare && <PartHead title="Page" note="this tab" />}
      <div className="grid grid-cols-3 gap-1.5">
        <CommitsTile tab={tab} />
      </div>
      <SectionRows tab={tab} />
      <div data-live>
        <Funcs
          heading={`Components · last ${commits} ${commits === 1 ? 'commit' : 'commits'}`}
          rows={top.map(([name, count]) => ({ key: name, name, count }))}
          expanded={expanded}
        />
      </div>
      <StorageLine tab={tab} />
    </div>
  )
}

type BodyProps = { r: Reading; tab?: TabReading | null; expanded?: boolean }

export function BusyNow({ r }: { r: Reading }) {
  const label = useJobLabels()
  return (
    <div>
      <div className={heading}>Busy now · {r.busy.length}</div>
      {r.busy.length > 0 ? (
        <div className="flex flex-wrap gap-1.5">
          {r.busy.map(id => (
            <span key={id} className="rounded-md border border-line bg-panel px-2 py-0.5 text-12">
              {label(id)}
            </span>
          ))}
        </div>
      ) : (
        <span className="text-12 text-faint">no job running</span>
      )}
    </div>
  )
}

function RuntimeBody({ r, tab, expanded }: BodyProps): ReactNode {
  const pools = poolsOf(r)
  return (
    <div className="flex flex-col gap-3 px-3 py-2.5">
      <PartHead title="Server" />
      <Tiles r={r} />
      <Pools r={r} />
      <Holds list={r.writer} expanded={expanded} />
      <BusyNow r={r} />
      <FeatureTable r={r} expanded={expanded} />
      <Funcs
        heading="Goroutines by function"
        rows={r.funcs.map(f => ({ key: f.name, name: f.name, count: f.count }))}
        expanded={expanded}
      />
      {pools.map(([name]) => (
        <Queries key={name} pool={name} list={r.queries[name] ?? []} expanded={expanded} />
      ))}
      <div className="flex flex-col gap-3 border-t border-line pt-3">
        <PartHead title="Page" note="all tabs" />
        <PageTiles r={r} />
        <Streams list={r.streams ?? []} expanded={expanded} />
        <WorstBuild worst={r.builds.worst} expanded={expanded} />
      </div>
      {tab && <TabPart tab={tab} expanded={expanded} />}
    </div>
  )
}

// The server's tiles and pools, side by side where the card is wide enough, over the page's tiles.
function Gauges({ r, tab }: { r: Reading; tab?: TabReading | null }) {
  return (
    <div className="@container">
      <div className="flex flex-col gap-3 px-3 py-2.5">
        <PartHead title="Server" />
        <div className="grid gap-x-6 gap-y-3 @2xl:grid-cols-2 @2xl:items-center">
          <Tiles r={r} />
          <Pools r={r} />
        </div>
      </div>
      <div className="grid gap-x-6 gap-y-3 border-t border-line px-3 py-2.5 @2xl:grid-cols-[3fr_1fr]">
        <div className="flex min-w-0 flex-col gap-3">
          <PartHead title="Page" note="all tabs" />
          <PageTiles r={r} />
        </div>
        {tab && (
          <div className="flex min-w-0 flex-col gap-3">
            <PartHead title="Page" note="this tab" />
            <div className="grid grid-cols-3 gap-1.5 @2xl:grid-cols-1">
              <CommitsTile tab={tab} />
            </div>
          </div>
        )}
      </div>
    </div>
  )
}

// The body of a reading, else the error of the last read, else Loading; `expanded` opens the whole goroutine and hold
// lists, `compact` draws the tiles and pools of Server and the tiles of Page alone.
export function RuntimeReply({
  reading,
  err,
  expanded,
  compact,
  tab,
}: {
  reading: Reading | null
  err: string
  expanded?: boolean
  compact?: boolean
  tab?: TabReading | null
}): ReactNode {
  if (reading)
    return compact ? <Gauges r={reading} tab={tab} /> : <RuntimeBody r={reading} tab={tab} expanded={expanded} />
  return err ? <div className="px-3 py-3 text-12h text-fail">{err}</div> : <Empty compact>Loading…</Empty>
}

const getJSON = <T,>(path: string, signal: AbortSignal): Promise<T> =>
  pageFetch(path, { signal, headers: { Accept: 'application/json' } }).then(r =>
    r.ok ? r.json().then((v: T) => v) : Promise.reject(new Error(r.status + ' ' + r.statusText)),
  )

// The capture list read once each time `on` turns on, then with `newest` its newest capture; `open` reads another and
// `close` drops it.
export function useCaptures(on = true, newest = true) {
  const [list, setList] = useState<Entry[] | null>(null)
  const [opened, setOpened] = useState<Opened | null>(null)
  const [err, setErr] = useState('')
  const pick = useRef<AbortController | null>(null)
  const open = useCallback((name: string) => {
    pick.current?.abort()
    const ac = new AbortController()
    pick.current = ac
    getJSON<Opened>('/patrol/api/profiles/' + encodeURIComponent(name), ac.signal).then(
      o => {
        setOpened({ ...o, groups: o.groups.map(g => ({ ...g, stack: g.stack ?? [] })) })
        setErr('')
      },
      (e: unknown) => ac.signal.aborted || setErr(errorText(e)),
    )
  }, [])
  const close = useCallback(() => {
    pick.current?.abort()
    setOpened(null)
  }, [])
  useEffect(() => {
    if (!on || isDry()) return
    const ac = new AbortController()
    getJSON<Entry[]>('/patrol/api/profiles', ac.signal).then(
      l => {
        setList(l)
        setErr('')
        if (newest && l[0]) open(l[0].name)
      },
      (e: unknown) => ac.signal.aborted || setErr(errorText(e)),
    )
    return () => {
      ac.abort()
      close()
    }
  }, [on, newest, open, close])
  return { list, opened, err, open, close }
}

export const when = (at: string) => at.slice(0, 16).replace('T', ' ')
const duration = (ns: number) => (ns < 0 ? '−' : '') + ageText(Math.round(Math.abs(ns) / 1e6))
const poolValue = (field: string, v: number) => (field === 'WaitDuration' ? duration(v) : String(v))

function deltaText(field: string, v: number): string {
  if (v === 0) return '0'
  return (v > 0 ? '+' : '') + (field === 'WaitDuration' ? duration(v) : v)
}

const POOL_GRID = 'grid items-baseline gap-x-3 py-0.5 pl-3 text-12'

// Pools of the capture, a row per pool and under it a row per field; the columns of the capture before it only when there is one.
function PoolTable({ opened }: { opened: Opened }) {
  const against = opened.against
  const cols = against ? 'grid-cols-[minmax(0,1fr)_4.5rem_4.5rem_4.5rem]' : 'grid-cols-[minmax(0,1fr)_4.5rem]'
  const pools = [...new Set(opened.pools.map(p => p.pool))]
  return (
    <div>
      <div className={heading + ' truncate'}>
        {against ? 'Pools · against ' + against.reason + ' · ' + when(against.at) : 'Pools'}
      </div>
      {pools.map(pool => (
        <div key={pool}>
          <div className="pt-1 font-mono text-12h font-medium">{pool}</div>
          {opened.pools
            .filter(p => p.pool === pool)
            .map(p => (
              <div key={p.field} className={POOL_GRID + ' ' + cols}>
                <span className="min-w-0 font-mono text-mute">{p.field}</span>
                <span className="text-right tabular-nums">{poolValue(p.field, p.cur)}</span>
                {against && (
                  <>
                    <span className="text-right text-mute tabular-nums">{poolValue(p.field, p.prev)}</span>
                    <span className={clsx('text-right tabular-nums', p.delta > 0 ? 'text-fail' : 'text-faint')}>
                      {deltaText(p.field, p.delta)}
                    </span>
                  </>
                )}
              </div>
            ))}
        </div>
      ))}
    </div>
  )
}

// The captures under their count, newest first, each drawn by `row`; the top few until Show more, all when `expanded`.
export function CaptureList({
  list,
  expanded,
  pad,
  row,
}: {
  list: Entry[]
  expanded?: boolean
  pad?: string
  row: (c: Entry, at: number) => ReactNode
}) {
  const [more, setMore] = useState(false)
  const shown = more || expanded ? list : list.slice(0, TOP)
  return (
    <div>
      <div className={clsx(heading, pad)}>Captures · {list.length}</div>
      {list.length === 0 && <span className={clsx('text-12 text-faint', pad)}>no captures</span>}
      {shown.map(row)}
      {list.length > TOP && !expanded && (
        <button
          type="button"
          onClick={() => setMore(!more)}
          className={clsx('inline-flex min-h-6 cursor-pointer items-center text-12 text-accent hover:underline', pad)}
        >
          {more ? 'Show less' : `Show more ${list.length - TOP}`}
        </button>
      )}
    </div>
  )
}

// A capture's pools against the capture before and its goroutine groups.
export function OpenedCapture({ opened, expanded }: { opened: Opened; expanded?: boolean }) {
  return (
    <>
      <PoolTable opened={opened} />
      <Funcs
        key={opened.name}
        heading="Goroutines in capture"
        rows={opened.groups.map((g, i) => ({
          key: i + g.wait,
          name: g.wait,
          count: g.count,
          mark: g.db_wait,
          stack: g.stack,
        }))}
        expanded={expanded}
      />
    </>
  )
}

// The captures, newest first, and the opened one.
export function Captures({
  list,
  opened,
  err,
  onOpen,
}: {
  list: Entry[] | null
  opened: Opened | null
  err: string
  onOpen: (name: string) => void
}): ReactNode {
  const fail = err && <div className="text-12h text-fail">{err}</div>
  if (!list) return <div className="border-t border-line px-3 py-2.5">{fail || <Empty compact>Loading…</Empty>}</div>
  return (
    <div className="flex flex-col gap-3 border-t border-line px-3 py-2.5">
      <CaptureList
        list={list}
        row={c => (
          <button
            key={c.name}
            type="button"
            aria-pressed={opened?.name === c.name}
            onClick={() => onOpen(c.name)}
            className={clsx(
              'flex h-8 w-full cursor-pointer items-center gap-2 text-left text-12 hover:bg-hover/60',
              opened?.name === c.name && 'font-semibold',
            )}
          >
            <span className="min-w-0 flex-1 truncate">{c.reason}</span>
            <span className="flex-none text-mute tabular-nums">{when(c.at)}</span>
          </button>
        )}
      />
      {fail}
      {opened && <OpenedCapture opened={opened} />}
    </div>
  )
}

// The reading, the last day and the captures, in two columns where the card is wide enough; one error line when the
// runtime and captures reads both fail.
function RuntimeDetails({ reading, tab, err }: { reading: Reading | null; tab: TabReading | null; err: string }) {
  const caps = useCaptures()
  const { day } = useDay()
  const runtimeFailed = !reading && !!err
  const history = (
    <>
      <DayBlock day={day} />
      {(!runtimeFailed || caps.list) && (
        <Captures list={caps.list} opened={caps.opened} err={runtimeFailed ? '' : caps.err} onOpen={caps.open} />
      )}
    </>
  )
  return (
    <div className="@container">
      <div className="grid grid-cols-[minmax(0,1fr)] @3xl:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]">
        <div className="min-w-0">
          <RuntimeReply reading={reading} err={err} tab={tab} />
        </div>
        <div className="min-w-0 border-line @3xl:border-l @3xl:[&>:first-child]:border-t-0">{history}</div>
      </div>
    </div>
  )
}

// Under Engine at panel width: polled while open; the header's uptime comes from one read at mount.
export function RuntimeSection(): ReactNode {
  const [open] = useFold(RUNTIME_ID)
  const r = useRuntime(open)
  return (
    <Section
      id={RUNTIME_ID}
      title="Runtime"
      count={r.reading ? 'up ' + upNow(r.reading, r.seen) : undefined}
      right={<OpenLink to={RUNTIME_ROUTE} label="Runtime" expand />}
    >
      <RuntimeReply reading={r.reading} tab={r.tab} err={r.err} compact />
    </Section>
  )
}

// Wide Runtime, polled while mounted: the compact reply; in full mode the whole reading, the day and the captures.
export function RuntimeWidget({ mode = 'compact', collapse }: { mode?: CardMode; collapse?: string[] }): ReactNode {
  const r = useRuntime(true)
  return (
    <Widget
      id={RUNTIME_ID}
      title="Runtime"
      count={r.reading ? 'up ' + upNow(r.reading, r.seen) : undefined}
      span={8}
      mode={mode}
      open={RUNTIME_ROUTE}
      expand
      collapse={collapse}
      seeAll={RUNTIME_ROUTE}
      short
    >
      {mode === 'full' ? (
        <RuntimeDetails reading={r.reading} tab={r.tab} err={r.err} />
      ) : (
        <RuntimeReply reading={r.reading} tab={r.tab} err={r.err} compact />
      )}
    </Widget>
  )
}
