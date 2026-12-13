import { KIT_ROUTE, isGroup, kitRoute } from '../features/page'
import { CRITTERS_ROUTE, memberRoute } from './patrol/feature-pages'

// The route of ['team'|'critters'|'patrol','critters', ROLE, PART, GROUP]: a member, a panel page or a prompt file.
export function teamRoute(route: string[]): string[] {
  const [role, part, group] = route[0] === 'patrol' ? route.slice(2) : route.slice(1)
  if (!role) return CRITTERS_ROUTE
  if (part === 'kit') return isGroup(group) ? kitRoute(group) : KIT_ROUTE
  if (part === 'security') return memberRoute(role, 'security')
  if (part !== undefined && /^\d+$/.test(part)) return memberRoute(role, part)
  return memberRoute(role)
}
