import { href } from '../../lib/route'
import { FEATURE_PAGES, INLINE_PAGES, PAGE_LABELS, PAGE_META } from '../../sdk/registry'

// Page id → owning feature, label and inline flag come from the features' `index.ts`; the Go ownership test compares them with the features' Go rows.
export { FEATURE_PAGES, INLINE_PAGES, PAGE_LABELS, PAGE_META }

export const featureLabel = (name: string): string => name.charAt(0).toUpperCase() + name.slice(1)

// The page's own level: its head, the last crumb.
export const pageLabel = (page: string): string => PAGE_LABELS[page] ?? page

// The tab title of a page: its feature and the page, `Repositories · List`.
export function pageTitle(page: string): string {
  return featureLabel(FEATURE_PAGES[page] ?? '') + ' · ' + pageLabel(page)
}

export const pageRoute = (page: string, ...rest: string[]): string[] => [
  'patrol',
  'feature',
  FEATURE_PAGES[page],
  page,
  ...rest,
]

// The Critters page inside Patrol, outside any feature: the members as a gallery or a list; a member is CRITTERS_ROUTE/ROLE.
export const CRITTERS_ROUTE: string[] = ['patrol', 'critters']

// The address of one expanded Patrol block; the paired panel's Garage, Engine and Runtime rows open them in the wide tab.
export const GARAGE_ROUTE: string[] = ['patrol', 'garage']
export const ENGINE_ROUTE: string[] = ['patrol', 'engine']
export const ENGINE_ID = 'patrol-engine'

export const RUNTIME_ROUTE: string[] = ['patrol', 'runtime']

export type BlockView = 'garage' | 'engine' | 'runtime' | 'pins'
export const isBlockView = (view?: string): view is BlockView =>
  view === 'garage' || view === 'engine' || view === 'runtime' || view === 'pins'

export const memberRoute = (role: string, ...rest: string[]): string[] => [...CRITTERS_ROUTE, role, ...rest]
export const memberHref = (role: string, ...rest: string[]): string => href(...memberRoute(role, ...rest))
