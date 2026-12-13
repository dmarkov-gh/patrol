import { type ComponentType } from 'react'
import { localPages } from 'virtual:local-pages'

import { RowFrame } from '../../rows/parts'
import { Dot } from '../../ui/marks'
import { Section } from '../../ui/section'

import type { FeatureRow, Tone } from '../../api/web'
import type { Board } from '../../lib/types'

export type PageRow = { tone: string; text: string; link?: string; detail?: string }

export type LocalUi = { default: ComponentType<{ f: FeatureRow; b: Board; rows: PageRow[] }> }

const TONES: Tone[] = ['idle', 'work', 'you', 'fail', 'done']

const isRows = (v: unknown): v is PageRow[] => Array.isArray(v)

// A local feature's page: its own ui/index.tsx when it has one, else the rows of its board section.
export function LocalPage({ f, b, uis = localPages }: { f: FeatureRow; b: Board; uis?: Record<string, LocalUi> }) {
  const key = 'local_' + f.name
  const found = Object.entries(b).find(([k]) => k === key)?.[1]
  const rows = isRows(found) ? found : []
  const Own = uis[f.name]?.default
  if (Own) return <Own f={f} b={b} rows={rows} />
  if (!rows.length && !f.page_why) return null
  return (
    <Section id={'local-' + f.name} title="Status" count={rows.length} fixed flush>
      {f.page_why && <p className="px-3 py-2 font-mono text-[11.5px] whitespace-pre-wrap text-mute">{f.page_why}</p>}
      {rows.map((row, i) => (
        <RowFrame
          key={i}
          lead={<Dot tone={TONES.find(t => t === row.tone) ?? 'idle'} />}
          title={row.text}
          to={row.link}
        >
          {row.detail && <span className="block truncate text-[11.5px] text-mute">{row.detail}</span>}
        </RowFrame>
      ))}
    </Section>
  )
}
