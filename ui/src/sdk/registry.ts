import { type LucideIcon } from 'lucide-react'

import { type FeatureNav, type FeatureUi } from './feature'

export type Registry = {
  NAV: FeatureNav[]
  FEATURE_PAGES: Record<string, string>
  PAGE_LABELS: Record<string, string>
  INLINE_PAGES: ReadonlySet<string>
  PAGE_META: Record<string, { meta: string; icon: LucideIcon }>
}

export function buildRegistry(list: FeatureUi[]): Registry {
  const nav: FeatureNav[] = []
  const FEATURE_PAGES: Record<string, string> = {}
  const PAGE_LABELS: Record<string, string> = {}
  const INLINE_PAGES = new Set<string>()
  const PAGE_META: Registry['PAGE_META'] = {}
  for (const f of list) {
    if (f.nav) {
      if (nav.some(n => n.id === f.nav?.id)) throw new Error(`duplicate nav id ${f.nav.id}`)
      nav.push(f.nav)
    }
    for (const p of f.pages ?? []) {
      if (p.id in FEATURE_PAGES) throw new Error(`duplicate page id ${p.id}`)
      FEATURE_PAGES[p.id] = f.name
      if (p.label) PAGE_LABELS[p.id] = p.label
      if (p.inline) INLINE_PAGES.add(p.id)
      else PAGE_META[p.id] = { meta: p.meta, icon: p.icon }
    }
  }
  nav.sort((a, b) => a.order - b.order)
  return { NAV: nav, FEATURE_PAGES, PAGE_LABELS, INLINE_PAGES, PAGE_META }
}

const modules = import.meta.glob<{ feature: FeatureUi }>('../features/*/feature.ts', { eager: true })

export const { NAV, FEATURE_PAGES, PAGE_LABELS, INLINE_PAGES, PAGE_META } = buildRegistry(
  Object.values(modules).map(m => m.feature),
)
