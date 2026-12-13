import type { ReactNode } from 'react'

import { Peek } from '../../ui/peek'
import { recordHref } from '../../ui/record-link'

import type { Tick } from '../../api/jobrun'

const TONE: Record<string, string> = {
  ok: 'var(--color-done)',
  fail: 'var(--color-fail)',
  timeout: 'var(--color-gold)',
  lost: 'var(--color-faint)',
}
const BAR_W = 4
const GAP = 2
const H = 16
const MIN_H = 2

const took = (ms: number) => (ms < 1000 ? ms + 'ms' : (ms / 1000).toFixed(1) + 's')
const label = (t: Tick) => `run ${t.id}: ${t.status}, ${took(t.took)}`

// A job's last finished runs as bars, oldest to newest: height the time taken, tone the exit; a bar opens its record.
export function JobStrip({ ticks }: { ticks?: Tick[] }): ReactNode {
  if (!ticks?.length) return null
  const runs = [...ticks].reverse()
  const longest = Math.max(...runs.map(t => t.took), 1)
  const ok = runs.filter(t => t.status === 'ok').length
  const width = runs.length * (BAR_W + GAP) - GAP
  const card = (
    <ul className="space-y-0.5 font-mono text-[11.5px]">
      {ticks.map(t => (
        <li key={t.id} className="flex justify-between gap-3">
          <span>run {t.id}</span>
          <span style={{ color: TONE[t.status] }}>{t.status}</span>
          <span className="text-mute tabular-nums">{took(t.took)}</span>
        </li>
      ))}
    </ul>
  )
  return (
    <Peek card={card} align="right">
      <span className="flex items-center gap-1.5">
        <svg width={width} height={H} role="img" aria-label={`last ${runs.length} runs`} className="flex-none">
          {runs.map((t, i) => {
            const h = Math.max(MIN_H, Math.round((t.took / longest) * H))
            return (
              <a key={t.id} href={recordHref('job_run', t.id)} aria-label={label(t)}>
                <rect x={i * (BAR_W + GAP)} y={H - h} width={BAR_W} height={h} rx={1} fill={TONE[t.status]} />
              </a>
            )
          })}
        </svg>
        <span className="text-[11.5px] text-faint tabular-nums">
          {ok}/{runs.length} ok
        </span>
      </span>
    </Peek>
  )
}
