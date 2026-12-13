import type { ReactNode } from 'react'

import clsx from 'clsx'

import { Empty, Meta, PatrolRow, Section, ShowMore, ToneText, usePanel, useShown } from '../../sdk'
import { Ring } from '../../sdk/patrol'

import type { DiskClass } from '../../sdk'

const UNITS = ['B', 'KB', 'MB', 'GB', 'TB']
const NO_SAMPLES = 'No samples yet. The first comes with the Disk job.'
const LABEL = 'text-[11px] font-semibold tracking-wide text-mute uppercase'
const GROWTH_COL = 'w-16 text-right'
const USED_COL = 'w-28 text-right'

export function size(n: number): string {
  let v = Math.abs(n)
  let i = 0
  while (v >= 1024 && i < UNITS.length - 1) {
    v /= 1024
    i++
  }
  return (i >= 3 ? v.toFixed(1) : String(Math.round(v))) + ' ' + UNITS[i]
}

export const growthText = (g?: number) => {
  if (g === undefined) return '—'
  if (g === 0) return '0'
  return (g > 0 ? '+' : '−') + size(g)
}

export const pastBudget = (c: DiskClass) => !c.report_only && c.bytes > c.budget

const diskOrder = (rows: DiskClass[]) => [...rows].sort((a, b) => +pastBudget(b) - +pastBudget(a) || b.bytes - a.bytes)

function diskCount(rows: DiskClass[]): ReactNode {
  const over = rows.filter(pastBudget).length
  const total = ` · ${size(rows.reduce((a, c) => a + c.bytes, 0))}`
  if (!over) return `${rows.length} ok${total}`
  return (
    <>
      <ToneText tone="fail">{over} past budget</ToneText>
      {total}
    </>
  )
}

const ringOf = (c: DiskClass) => {
  if (c.report_only) return 'mute' as const
  return pastBudget(c) ? ('fail' as const) : ('accent' as const)
}

const ring = (c: DiskClass) => <Ring fraction={c.budget ? c.bytes / c.budget : 0} tone={ringOf(c)} />

const facts = (c: DiskClass) => [`${c.files} files`, c.retention && `keeps ${c.retention}`]

function Figures({ c }: { c: DiskClass }) {
  return (
    <span className="inline-flex gap-2">
      <span className={clsx(GROWTH_COL, 'text-mute tabular-nums')} title="Growth over 24 h">
        {growthText(c.growth)}
      </span>
      <span className={clsx(USED_COL, 'text-mute tabular-nums')}>
        {pastBudget(c) ? (
          <ToneText tone="fail">{size(c.bytes)}</ToneText>
        ) : (
          <span className="text-fg">{size(c.bytes)}</span>
        )}
        {' / ' + size(c.budget)}
      </span>
    </span>
  )
}

function DiskLine({ c }: { c: DiskClass }) {
  return (
    <PatrolRow lead={ring(c)} title={c.name} titleClass="font-mono" right={<Figures c={c} />}>
      <Meta
        items={[
          pastBudget(c) && (
            <ToneText key="o" tone="fail">
              past budget
            </ToneText>
          ),
          c.report_only && 'report only',
          c.owner,
          ...facts(c),
        ]}
      />
    </PatrolRow>
  )
}

function DiskHead() {
  const panel = usePanel()
  return (
    <div className={clsx('flex items-center py-1.5', LABEL, panel ? 'gap-x-2 px-3' : 'gap-x-3 px-4')}>
      <span className={clsx('flex-1', panel ? 'pl-6' : 'pl-7')}>Class</span>
      <span className="inline-flex gap-2 whitespace-nowrap">
        <span className={GROWTH_COL}>24 h</span>
        <span className={USED_COL}>Size / budget</span>
      </span>
    </div>
  )
}

export function Disk({ rows }: { rows: DiskClass[] }) {
  const { shown, hidden, more } = useShown(diskOrder(rows))
  return (
    <Section id="patrol-disk" title="Disk" count={rows.length ? diskCount(rows) : undefined} fixed>
      {rows.length ? (
        <>
          <DiskHead />
          {shown.map(c => (
            <DiskLine key={c.name} c={c} />
          ))}
          <ShowMore hidden={hidden} onShow={more} />
        </>
      ) : (
        <Empty>{NO_SAMPLES}</Empty>
      )}
    </Section>
  )
}
