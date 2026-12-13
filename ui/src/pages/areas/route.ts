import { KIT_PAGE, kitRoute } from '../../features/page'
import {
  CRITTERS_ROUTE,
  ENGINE_ROUTE,
  FEATURE_PAGES,
  INLINE_PAGES,
  isBlockView,
  pageRoute,
} from '../patrol/feature-pages'
import { teamRoute } from '../team-route'

// A page of the feature `name` with a route of its own: not the kit, its own tab, nor an inline block of the feature page.
export const ownPage = (name: string, page?: string): page is string =>
  !!page && FEATURE_PAGES[page] === name && page !== KIT_PAGE && !INLINE_PAGES.has(page)

// The route of a feature page: its own page, else the feature itself; the old team feature's members and gallery go to Critters.
function featureRoute(route: string[]): string[] {
  const [, , sent, page, ...rest] = route
  // A sidebar row names a sub-feature NAME:SUB.
  const name = sent.replace(':', '/')
  if (page === 'record' && rest[0] && rest[1]) return ['patrol', 'feature', name, 'record', rest[0], rest[1]]
  if (name === 'team' && page) return page === 'gallery' ? CRITTERS_ROUTE : teamRoute(['team', page, ...rest])
  if (page === KIT_PAGE && FEATURE_PAGES[page] === name) return kitRoute(rest[0], rest[1])
  if (name === 'repositories' && page === 'repos') return pageRoute('list', ...rest)
  if (!ownPage(name, page)) return ['patrol', 'feature', name]
  return page === 'list' || page === 'deliveries' ? pageRoute(page, ...rest) : pageRoute(page)
}

// The route Patrol shows for `route`: an unknown sub-route is Patrol itself; the old pages and area routes go to their features.
export function patrolRoute(route: string[]): string[] {
  const [, view, sub, part, group] = route
  if (view === 'instructions' || view === 'config') return pageRoute(view)
  if (view === 'repos') return pageRoute('list', ...route.slice(2))
  if (view === 'record' && sub && part) return ['patrol', 'record', sub, part]
  if (view === 'feature' && sub) return featureRoute(route)
  if (view === 'critters') return teamRoute(route)
  if (view === 'areas') return CRITTERS_ROUTE
  if (view === 'features') return ENGINE_ROUTE
  if (isBlockView(view)) return ['patrol', view]
  if (view !== 'area') return ['patrol']
  if (!sub) return CRITTERS_ROUTE
  return teamRoute(['team', sub, part, group].filter((x): x is string => x !== undefined))
}
