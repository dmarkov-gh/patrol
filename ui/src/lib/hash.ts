// A fresh load may hand the second `#` over as `%23`; both start the anchor.
export function splitHash(hash: string): [string, string] {
  const m = /#|%23/i.exec(hash.replace(/^#/, ''))
  const rest = hash.replace(/^#/, '')
  return m ? [rest.slice(0, m.index), rest.slice(m.index + m[0].length)] : [rest, '']
}

export function routeOf(hash: string): string[] {
  return splitHash(hash)[0].replace(/^\//, '').split('/').filter(Boolean).map(decodeURIComponent)
}

// A feature itself, one of its tabs, one of its jobs with a run, or the repo list and a card: what Bridge draws as
// columns. A record and any other page the feature owns are none.
export const isFeaturePath = ([section, view, name, part]: string[]): boolean =>
  section === 'patrol' &&
  view === 'feature' &&
  !!name &&
  (part === undefined || part === 'tab' || part === 'job' || (name === 'repositories' && part === 'list'))

// The Instructions page, which Bridge draws as Patrol's desk with the list widened.
export const isInstructionsPath = (route: string[]): boolean =>
  route.join('/') === 'patrol/feature/prompts/instructions'

// The Settings page, which Bridge draws as Patrol's desk on its Settings row.
export const isSettingsPage = (route: string[]): boolean => route.join('/') === 'patrol/feature/app/settings'

// The Config page, which Bridge draws as Patrol's desk on its Config row, or with an anchor as the columns of Config.
export const isConfigPage = (route: string[]): boolean => route.join('/') === 'patrol/feature/app/config'

// The lists Bridge draws on the right of Patrol's desk, each under its feature.
export type ListPage = 'deliveries' | 'subscriptions' | 'events' | 'calls'

const LIST_PAGES: Record<ListPage, { feature: string; rest: number }> = {
  deliveries: { feature: 'bus', rest: 1 },
  subscriptions: { feature: 'bus', rest: 0 },
  events: { feature: 'events', rest: 0 },
  calls: { feature: 'events', rest: 1 },
}

const isListPage = (page: string): page is ListPage => Object.hasOwn(LIST_PAGES, page)

// The list a route names, with its member or filter; none for any other page.
export function listPage([section, view, name, page = '', ...rest]: string[]): ListPage | undefined {
  if (section !== 'patrol' || view !== 'feature' || !isListPage(page)) return
  const list = LIST_PAGES[page]
  return list.feature === name && rest.length <= list.rest ? page : undefined
}

// An issue or one of its columns.
export const isIssuePath = ([section, view, id]: string[]): boolean => section === 'issues' && view === 'issue' && !!id

// The inspector's views; any other second part of a reviews route is a review id.
export const INSPECTOR_VIEWS = ['board', 'auto', 'banter']

// A review or one of its columns.
export const isReviewPath = ([section, id]: string[]): boolean =>
  section === 'reviews' && !!id && !INSPECTOR_VIEWS.includes(id)

// The routes of the board's sections a page route reads: the task page and the empty route read `tasks`, a page of a
// feature its own and Patrol's, one that Bridge draws as Patrol's desk Patrol's alone, which hold its own.
export function streamRoutes(route: string[]): string[] {
  const [section = '', view, , page] = route
  if (section === '' || section === 'task' || section === 'tasks') return ['tasks']
  if (section === 'team' || section === 'critters') return ['patrol']
  // The repo list column also previews at the feature's own address.
  if (route[2] === 'repositories' && isFeaturePath(route)) return ['patrol', 'list']
  if (isFeaturePath(route) || isInstructionsPath(route) || listPage(route)) return ['patrol']
  if (isSettingsPage(route) || isConfigPage(route)) return ['patrol']
  if (section === 'patrol' && view === 'feature' && page) return ['patrol', page]
  return [section]
}
