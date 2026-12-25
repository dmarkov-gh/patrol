import { LayoutGrid, Network, Search } from 'lucide-react'
import { useState, type ReactNode } from 'react'

import { usePersistent } from '../../lib/store'
import { ModeToggle } from '../../ui/mode-toggle'
import { FeatureCards, featureMatches, FeatureScheme } from './feature-map'

import type { FeatureRow } from '../../api/web'
import type { Board } from '../../lib/types'

// The features depth first, each under the first of its needs; a feature whose need is absent is a root.
export function featureTree(rows: FeatureRow[]): { f: FeatureRow; depth: number }[] {
  const names = new Set(rows.map(f => f.name))
  const under = new Map<string, FeatureRow[]>()
  for (const f of rows) {
    const parent = f.needs?.[0]
    if (parent && names.has(parent)) under.set(parent, [...(under.get(parent) ?? []), f])
  }
  const out: { f: FeatureRow; depth: number }[] = []
  const seen = new Set<string>()
  const walk = (f: FeatureRow, depth: number) => {
    if (seen.has(f.name)) return
    seen.add(f.name)
    out.push({ f, depth })
    for (const child of under.get(f.name) ?? []) walk(child, depth + 1)
  }
  for (const f of rows) if (!f.needs?.[0] || !names.has(f.needs[0])) walk(f, 0)
  for (const f of rows) walk(f, 0)
  return out
}

export type FeaturesMode = 'cards' | 'scheme'

// The features as cards, narrowed by `q`, or as a scheme of the cascade; each opens its own page.
export function FeaturesBody({
  b,
  mode = 'cards',
  q,
  icons,
}: {
  b: Board
  mode?: FeaturesMode
  q?: string
  icons?: boolean
}) {
  return mode === 'scheme' ? <FeatureScheme b={b} icons={icons} q={q} /> : <FeatureCards b={b} q={q} />
}

// The persisted choice of cards or scheme, and the toggle that sets it.
export function useFeaturesMode(): { view: FeaturesMode; toggle: ReactNode } {
  const [stored, setMode] = usePersistent<FeaturesMode>('features:mode', 'cards')
  const view = stored === 'scheme' ? 'scheme' : 'cards'
  const toggle = (
    <ModeToggle<FeaturesMode>
      value={view}
      onChange={setMode}
      options={[
        ['cards', <LayoutGrid key="cards" className="size-3.5" />, 'Cards'],
        ['scheme', <Network key="scheme" className="size-3.5" />, 'Scheme'],
      ]}
    />
  )
  return { view, toggle }
}

// Every feature as cards or as the scheme, under a search that works on both.
export function FeaturesView({ b, view }: { b: Board; view: FeaturesMode }) {
  const [q, setQ] = useState('')
  const all = b.features ?? []
  const shown = all.filter(f => featureMatches(f, b, q)).length
  return (
    <>
      <div className="flex items-center gap-2 border-b border-line px-3 py-1.5">
        <Search className="size-3.5 text-faint" />
        <input
          value={q}
          onChange={e => setQ(e.target.value)}
          aria-label="Search features"
          data-page-search
          placeholder="Name, state, lead or expert"
          className="h-7 flex-1 bg-transparent text-12h outline-none"
        />
        {q && <span className="text-meta text-faint tabular-nums">{shown + '/' + all.length}</span>}
      </div>
      {view === 'cards' && all.length > 0 && shown === 0 ? (
        <div className="px-3 py-3 text-12h text-faint">Nothing matches.</div>
      ) : (
        <FeaturesBody b={b} mode={view} q={q} />
      )}
    </>
  )
}
