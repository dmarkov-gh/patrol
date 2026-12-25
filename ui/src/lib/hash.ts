// A fresh load may hand the second `#` over as `%23`; both start the anchor.
export function splitHash(hash: string): [string, string] {
  const m = /#|%23/i.exec(hash.replace(/^#/, ''))
  const rest = hash.replace(/^#/, '')
  return m ? [rest.slice(0, m.index), rest.slice(m.index + m[0].length)] : [rest, '']
}

export function routeOf(hash: string): string[] {
  return splitHash(hash)[0].replace(/^\//, '').split('/').filter(Boolean).map(decodeURIComponent)
}

// A feature itself, one of its tabs, or one of its jobs with a run: what Bridge draws as columns. A record and a page
// the feature owns are none.
export const isFeaturePath = ([section, view, name, part]: string[]): boolean =>
  section === 'patrol' && view === 'feature' && !!name && (part === undefined || part === 'tab' || part === 'job')

// The routes of the board's sections a page route reads: the task page and the empty route read `tasks`, a page of a
// feature its own and Patrol's.
export function streamRoutes(route: string[]): string[] {
  const [section = '', view, , page] = route
  if (section === '' || section === 'task' || section === 'tasks') return ['tasks']
  if (section === 'team' || section === 'critters' || isFeaturePath(route)) return ['patrol']
  if (section === 'patrol' && view === 'feature' && page) return ['patrol', page]
  return [section]
}
