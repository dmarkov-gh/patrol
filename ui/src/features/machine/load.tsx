import type { ReactNode } from 'react'

import {
  clockTime,
  Cmd,
  Empty,
  Meta,
  Peek,
  RecordLink,
  recordHref,
  Section,
  ShowMore,
  Spark,
  useShown,
} from '../../sdk'

import type { LoadPoint, LoadProc, MachineView } from '../../sdk'

const NO_SAMPLES = 'No samples yet. The first comes with the Machine job.'
const NO_DATA = 'This board holds no load data.'
const GIB = 1 << 30
const MIB = 1 << 20
const TASK_KEY = /^[A-Z][A-Z0-9]*-\d+$/

type Series = { key: string; label: string; points: (number | undefined)[]; max: number; value: string }

const pct = (r: number) => Math.round(r * 100) + '%'
const gib = (n: number) => (n / GIB).toFixed(1) + ' GiB'
const last = <T,>(xs: (T | undefined)[]) => xs.findLast(x => x !== undefined)

const of = (samples: LoadPoint[], read: (p: LoadPoint) => number) => samples.map(p => (p.host ? read(p) : undefined))

// One series per CPU tier label found in the samples, then memory, swap, temperature and power.
export function loadSeries(samples: LoadPoint[]): Series[] {
  const labels = [...new Set(samples.flatMap(p => (p.tiers ?? []).map(t => t.label)))]
  const tier = labels.map(l => {
    const points = of(samples, p => p.tiers?.find(t => t.label === l)?.active ?? 0)
    return { key: 'cpu-' + l, label: l + ' CPU', points, max: 1, value: pct(last(points) ?? 0) }
  })
  const total = (read: (p: LoadPoint) => number) => Math.max(...samples.map(read), 0)
  const ram = of(samples, p => p.ram_used ?? 0)
  const swap = of(samples, p => p.swap_used ?? 0)
  const temp = of(samples, p => p.cpu_temp ?? 0)
  const power = of(samples, p => p.sys_power ?? 0)
  const now = (xs: (number | undefined)[]) => last(xs) ?? 0
  return [
    ...tier,
    { key: 'ram', label: 'Memory', points: ram, max: total(p => p.ram_total ?? 0), value: gib(now(ram)) },
    { key: 'swap', label: 'Swap', points: swap, max: total(p => p.swap_total ?? 0), value: gib(now(swap)) },
    {
      key: 'temp',
      label: 'CPU temp',
      points: temp,
      max: Math.max(100, ...temp.map(v => v ?? 0)),
      value: Math.round(now(temp)) + '°C',
    },
    {
      key: 'power',
      label: 'Power',
      points: power,
      max: Math.max(...power.map(v => v ?? 0), 1),
      value: now(power).toFixed(1) + ' W',
    },
  ]
}

function SeriesRow({ s }: { s: Series }) {
  return (
    <div data-series={s.key} className="flex items-center gap-3 px-4 py-1.5 text-[12px]">
      <span className="w-20 flex-none text-mute">{s.label}</span>
      <Spark points={s.points} max={s.max} label={s.label} />
      <span className="w-20 flex-none text-right text-fg tabular-nums">{s.value}</span>
    </div>
  )
}

function owner(p: LoadProc): ReactNode {
  if (p.item) {
    return (
      <span className="inline-flex gap-1.5">
        <RecordLink kind="item" id={p.item} href={recordHref('item', p.item)} />
        {p.step && p.session ? (
          <a href={recordHref('session', p.session)} className="text-accent hover:underline">
            {p.step}
          </a>
        ) : (
          p.step
        )}
      </span>
    )
  }
  if (p.owner && TASK_KEY.test(p.owner)) {
    return (
      <a href={recordHref('task', p.owner)} className="font-mono text-accent hover:underline">
        {p.owner}
      </a>
    )
  }
  return p.owner || undefined
}

const size = (n: number) => (n < GIB ? Math.round(n / MIB) + ' MiB' : gib(n))

function ProcRow({ p }: { p: LoadProc }) {
  return (
    <div data-proc={p.pid} data-over={p.over || undefined} className="px-4 py-1.5 text-[12px]">
      <div className="flex items-center gap-3">
        <span className="w-14 flex-none text-right text-fg tabular-nums">{p.cpu.toFixed(0)}%</span>
        <Peek card={<span className="font-mono text-[11px] break-all">{p.command}</span>} block>
          <span className="block truncate font-mono text-fg">{p.command}</span>
        </Peek>
        <span className="ml-auto flex-none text-mute">
          <Meta items={[owner(p)]} />
        </span>
      </div>
      <div className="flex gap-3 pl-[68px] tabular-nums">
        <span className={p.over ? 'text-fail' : 'text-fg'}>
          footprint {p.footprint === undefined ? 'unreadable' : size(p.footprint)}
        </span>
        <span className="text-mute">RSS {size(p.rss)}</span>
      </div>
    </div>
  )
}

function Procs({ id, title, count, procs }: { id: string; title: string; count: ReactNode; procs: LoadProc[] }) {
  const { shown, hidden, more } = useShown(procs)
  return (
    <Section id={id} title={title} count={count} fixed>
      {procs.length ? (
        <>
          {shown.map(p => (
            <ProcRow key={p.pid + p.command} p={p} />
          ))}
          <ShowMore hidden={hidden} onShow={more} />
        </>
      ) : (
        <Empty>No processes recorded.</Empty>
      )}
    </Section>
  )
}

const capture = <Cmd cmd="profile-capture" label="Profile CPU" title="Record a CPU profile of patrol" />

export function Load({ view }: { view?: MachineView }) {
  const samples = view?.samples ?? []
  if (!samples.length) {
    return (
      <Section id="patrol-load" title="Load" right={capture} fixed>
        <Empty>{view ? NO_SAMPLES : NO_DATA}</Empty>
      </Section>
    )
  }
  const worst = view?.worst
  return (
    <>
      <Section id="patrol-load" title="Load" count="last hour" right={capture} fixed>
        <div className="py-1">
          {loadSeries(samples).map(s => (
            <SeriesRow key={s.key} s={s} />
          ))}
        </div>
      </Section>
      <Procs id="patrol-load-now" title="Loading now" count={view?.now.length || undefined} procs={view?.now ?? []} />
      {worst && (
        <Procs
          id="patrol-load-worst"
          title="Worst minute"
          count={`${clockTime(worst.at)} · ${Math.round(worst.cpu)}% CPU`}
          procs={worst.procs}
        />
      )}
    </>
  )
}
