import { KIT_ROUTE, isGroup, kitRoute } from '../features/page'
import { CRITTERS_ROUTE, memberRoute } from './patrol/feature-pages'

// The ids of a member's tabs that have an address of their own.
export const MEMBER_TABS: readonly string[] = [
  'messages',
  'banter',
  'plans',
  'usage',
  'queue',
  'history',
  'inbox',
  'jobs',
  'memory',
  'instructions',
  'access',
  'pins',
  'prompt',
  'docs',
  'security',
  'hunt',
  'classes',
]

// The route of ['team'|'critters'|'patrol','critters', ROLE, PART, FILE]: a member, its tab, a memory file or a plan's
// slug as one segment, a prompt file by its number, or a group of the UI kit.
export function teamRoute(route: string[]): string[] {
  const [role, part, file] = route[0] === 'patrol' ? route.slice(2) : route.slice(1)
  if (!role) return CRITTERS_ROUTE
  if (part === 'kit') return isGroup(file) ? kitRoute(file) : KIT_ROUTE
  if ((part === 'memory' || part === 'plans') && file) return memberRoute(role, part, file)
  if (part !== undefined && (MEMBER_TABS.includes(part) || /^\d+$/.test(part))) return memberRoute(role, part)
  return memberRoute(role)
}
