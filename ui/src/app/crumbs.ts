import { Cat, FolderGit2, ListChecks, PawPrint, Ticket } from 'lucide-react'

import { memberOf } from '../lib/roster'
import { featureIcon } from '../pages/patrol/feature-map'
import {
  CRITTERS_ROUTE,
  ENGINE_ID,
  FEATURE_PAGES,
  featureLabel,
  isBlockView,
  memberRoute,
  PAGE_LABELS,
  pageRoute,
  PLANS_ROUTE,
} from '../pages/patrol/feature-pages'
import { NAV, navIcon, navLabel } from './nav'

import type { Board } from '../lib/types'
import type { Crumb } from '../ui/page-head'

// A member's nick, else its title.
export const memberLabel = (role: string): string | undefined => memberOf(role)?.nick || memberOf(role)?.title

const section = (id: string, board: Board | null): Crumb => {
  const item = NAV.find(n => n.id === id)
  return { label: item ? navLabel(item) : id, to: [id], icon: item && navIcon(item, board) }
}

const featureCrumb = (name: string, board: Board | null): Crumb => ({
  label: featureLabel(name),
  to: ['patrol', 'feature', name],
  icon: featureIcon(board?.features?.find(f => f.name === name)),
})

function patrolCrumbs(route: string[], board: Board | null): Crumb[] {
  const [, view, name, page, ...rest] = route
  const patrol = section('patrol', board)
  if (isBlockView(view)) return [patrol]
  if (view === 'critters') {
    if (!name) return [patrol]
    const critters = { label: 'Critters', to: CRITTERS_ROUTE, icon: PawPrint }
    if (page !== 'security') return [patrol, critters]
    return [patrol, critters, { label: memberLabel(name) ?? name, to: memberRoute(name), icon: Cat }]
  }
  if (view === 'plans') return name ? [patrol, { label: 'Plans', to: PLANS_ROUTE, icon: ListChecks }] : [patrol]
  if (view === 'record') return [patrol]
  if (view !== 'feature' || !name) return []
  if (page === 'record') return [patrol, featureCrumb(name, board)]
  if (!page || FEATURE_PAGES[page] !== name) return [{ ...patrol, anchor: ENGINE_ID }]
  const feature = featureCrumb(name, board)
  if (page === 'list' && rest.length) {
    return [patrol, feature, { label: PAGE_LABELS.list, to: pageRoute('list'), icon: FolderGit2 }]
  }
  return [patrol, feature]
}

// The feature of a section, item or Board page, whose crumbs never lead to it.
export function pageFeature(route: string[], board: Board | null): Crumb | undefined {
  const [s = ''] = route
  if (s === 'patrol' && route.length > 1) return undefined
  const section = s === '' || s === 'task' ? 'tasks' : s
  const f = board?.features?.find(x => x.route === section)
  return f && featureCrumb(f.name, board)
}

// The ancestors of the route's page, outermost first.
export function crumbs(route: string[], board: Board | null): Crumb[] {
  const [s = '', id] = route
  switch (s) {
    case 'patrol':
      return patrolCrumbs(route, board)
    case 'task':
      if (!id) return []
      return route[2] === 'part'
        ? [section('tasks', board), { label: id, to: ['task', id], icon: Ticket }]
        : [section('tasks', board)]
    case 'tasks':
    case 'issues':
    case 'reviews':
      return id ? [section(s, board)] : []
    default:
      return []
  }
}
