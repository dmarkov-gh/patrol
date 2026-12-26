import { fullPhone } from '../../lib/entry'
import { href } from '../../lib/route'
import { LEADERS } from '../leader/leader'

import type { FeatureRow } from '../../api/web'
import type { Theme } from '../../lib/theme'
import type { Board } from '../../lib/types'
import type { SettingsSection } from './feature-pages'

export const THEMES: [Theme, string][] = [
  ['system', 'System'],
  ['dark', 'Dark'],
  ['light', 'Light'],
]

export const TEXT_SIZES: ['default' | 'large' | 'larger', string][] = [
  ['default', 'Default'],
  ['large', 'Large'],
  ['larger', 'Larger'],
]

// The records the user edits on pages of their own.
export const SETTINGS_LINKS: { id: string; label: string; to: string; meta: string }[] = [
  { id: 'rules', label: 'Review rules', to: href('reviews') + '#sq-rules', meta: "On the inspector's page" },
  {
    id: 'devices',
    label: 'Paired devices',
    to: href('patrol', 'feature', 'remote') + '#page-tailnet',
    meta: 'On the remote feature',
  },
]

// What is off leads, each turned-off feature before the ones it holds.
export function switchRows(features: FeatureRow[]): FeatureRow[] {
  const rank = (f: FeatureRow) => (f.off_by ? `0 ${f.off_by} ${f.off_by === f.name ? 0 : 1}` : '1')
  return features.filter(f => f.switch || f.off_by).sort((a, b) => rank(a).localeCompare(rank(b)))
}

// How many features the user turned off, those they hold apart.
export const turnedOff = (b: Board): number => (b.features ?? []).filter(f => f.off_by === f.name).length

export type Setting = { key: string; name: string }

const named = (names: string[]): Setting[] => names.map(name => ({ key: name, name }))

// The sections this board has, in the page's order.
export function settingSections(b: Board): { id: SettingsSection; title: string; settings: Setting[] }[] {
  const units = b.power?.units ?? []
  return [
    { id: 'theme', title: 'Theme', settings: named(['Theme']) },
    ...(fullPhone() ? [] : [{ id: 'text-size' as const, title: 'Text size', settings: named(['Text size']) }]),
    { id: 'intake', title: 'Intake', settings: named(LEADERS) },
    ...(units.length ? [{ id: 'power' as const, title: 'Power', settings: named(units.map(u => u.name)) }] : []),
    ...(b.pins ? [{ id: 'pins' as const, title: 'Pins', settings: named(['Place', 'Fold']) }] : []),
    { id: 'features', title: 'Features', settings: named(switchRows(b.features ?? []).map(f => f.name)) },
  ]
}
