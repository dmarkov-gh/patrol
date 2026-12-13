import { Bot, type LucideIcon } from 'lucide-react'

import { featureIcon } from '../pages/patrol/feature-map'
import { NAV } from '../sdk/registry'

import type { Board } from '../lib/types'

// `leader` names the leader whose intake the item's dot shows.
export type NavItem = { id: string; label: string; leader?: string }

export { NAV }

export const HOME = 'tasks'

// Patrol keeps the app's robot; the others draw the icon of the feature whose route they are.
export function navIcon(n: NavItem, b: Board | null): LucideIcon {
  if (n.id === 'patrol') return Bot
  return featureIcon(b?.features?.find(f => f.route === n.id))
}

// What the item reads: its feature label.
export function navLabel(n: NavItem): string {
  return n.label
}

const NAV_IDS = new Set(NAV.map(n => n.id))

export function navActive(route: string[]): string {
  const [section = ''] = route
  if (section === 'task') return HOME
  if (section === 'team' || section === 'gallery' || section === 'critters') return 'patrol'
  return NAV_IDS.has(section) ? section : HOME
}
