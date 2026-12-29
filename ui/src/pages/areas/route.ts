import { KIT_PAGE, kitRoute } from '../../features/page'
import {
  CRITTERS_ROUTE,
  ENGINE_ROUTE,
  FEATURE_PAGES,
  INLINE_PAGES,
  isBlockView,
  pageRoute,
  PLANS_ROUTE,
  SETTINGS_ROUTE,
  settingsFeature,
} from '../patrol/feature-pages'
import { teamRoute } from '../team-route'

import type { ListPage } from '../../lib/hash'

// A page of the feature `name` with a route of its own: not the kit, its own tab, nor an inline block of the feature page.
export const ownPage = (name: string, page?: string): page is string =>
  !!page && FEATURE_PAGES[page] === name && page !== KIT_PAGE && !INLINE_PAGES.has(page)

const RUN_ID = /^[1-9]\d*$/

// A tab of the feature, or a job of it with a run; without an id the feature itself.
function featurePath(name: string, part: string, [id, run]: string[]): string[] {
  if (!id) return ['patrol', 'feature', name]
  const path = ['patrol', 'feature', name, part, id]
  return part === 'job' && run && RUN_ID.test(run) ? [...path, run] : path
}

// The route of a feature page: its own page, its tab or job, else the feature itself; the old team feature's members and
// gallery go to Critters.
function featureRoute(route: string[]): string[] {
  const [, , sent, page, ...rest] = route
  // A sidebar row names a sub-feature NAME:SUB.
  const name = sent.replace(':', '/')
  if (page === 'record' && rest[0] && rest[1]) return ['patrol', 'feature', name, 'record', rest[0], rest[1]]
  if (page === 'tab' || page === 'job') return featurePath(name, page, rest)
  if (name === 'team' && page) return page === 'gallery' ? CRITTERS_ROUTE : teamRoute(['team', page, ...rest])
  if (page === KIT_PAGE && FEATURE_PAGES[page] === name) return kitRoute(rest[0], rest[1])
  if (name === 'app' && page === 'config') return pageRoute('settings')
  if (name === 'repositories' && page === 'repos') return pageRoute('list', ...rest)
  if (!ownPage(name, page)) return ['patrol', 'feature', name]
  if (page === 'calls') return pageRoute(page, ...rest.slice(0, 1))
  return page === 'list' || page === 'deliveries' ? pageRoute(page, ...rest) : pageRoute(page)
}

const LIST_OF: Partial<Record<string, ListPage>> = {
  delivery: 'deliveries',
  subscription: 'subscriptions',
  event: 'events',
  call: 'calls',
  mr: 'events',
}

// Where Patrol's desk shows the record a route names: its list with the record's anchor; none for one of another table.
export function listEntry(route: string[]): { to: string[]; anchor: string } | undefined {
  const [section, view, ...rest] = route
  const [table = '', id = '', ...more] = view === 'feature' && rest[1] === 'record' ? rest.slice(2) : rest
  const record = view === 'record' || (view === 'feature' && rest[1] === 'record')
  const page = LIST_OF[table]
  const url = table === 'mr'
  if (section !== 'patrol' || !record || !page || more.length || !(url ? id : RUN_ID.test(id))) return undefined
  return { to: pageRoute(page), anchor: `${table}-${url ? encodeURIComponent(id) : id}` }
}

// The route Patrol shows for `route`: an unknown sub-route is Patrol itself; the old pages and area routes go to their features.
export function patrolRoute(route: string[]): string[] {
  const [, view, sub, part, group] = route
  if (view === 'instructions') return pageRoute(view)
  if (view === 'repos') return pageRoute('list', ...route.slice(2))
  if (view === 'record' && sub && part) return ['patrol', 'record', sub, part]
  if (view === 'feature' && sub) return featureRoute(route)
  if (view === 'critters') return teamRoute(route)
  if (view === 'plans') return sub && part ? [...PLANS_ROUTE, sub, part] : PLANS_ROUTE
  if (view === 'settings' || view === 'config') {
    const feature = settingsFeature(sub)
    return feature ? [...SETTINGS_ROUTE, feature] : SETTINGS_ROUTE
  }
  if (view === 'areas') return CRITTERS_ROUTE
  if (view === 'features') return ENGINE_ROUTE
  if (isBlockView(view)) return ['patrol', view]
  if (view !== 'area') return ['patrol']
  if (!sub) return CRITTERS_ROUTE
  return teamRoute(['team', sub, part, group].filter((x): x is string => x !== undefined))
}
