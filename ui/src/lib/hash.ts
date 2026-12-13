import { onTailnet } from './entry'

const POCKET = 'pocket'

// A fresh load may hand the second `#` over as `%23`; both start the anchor.
export function splitHash(hash: string): [string, string] {
  const m = /#|%23/i.exec(hash.replace(/^#/, ''))
  const rest = hash.replace(/^#/, '')
  return m ? [rest.slice(0, m.index), rest.slice(m.index + m[0].length)] : [rest, '']
}

export function routeOf(hash: string): string[] {
  return splitHash(hash)[0].replace(/^\//, '').split('/').filter(Boolean).map(decodeURIComponent)
}

// The routes of the board's sections a page route reads: the task page and the empty route read `tasks`, a feature page
// its own page and Patrol's; the pocket page, and any route on the tailnet entry, `pocket` alone.
export function streamRoutes(route: string[]): string[] {
  const [section = '', view, , page] = route
  if (onTailnet() || (section === 'patrol' && view === 'feature' && page === POCKET)) return [POCKET]
  if (section === '' || section === 'task' || section === 'tasks') return ['tasks']
  if (section === 'team' || section === 'critters') return ['patrol']
  if (section === 'patrol' && view === 'feature' && page) return ['patrol', page]
  return [section]
}
