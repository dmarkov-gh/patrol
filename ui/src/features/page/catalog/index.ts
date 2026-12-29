import {
  Activity,
  Bot,
  CircleDot,
  Clapperboard,
  ClipboardList,
  Columns3,
  Contact,
  LayoutPanelTop,
  Palette,
  RectangleEllipsis,
  Rows3,
  Type,
  Users,
  type LucideIcon,
} from 'lucide-react'

import { pageRoute } from '../../../sdk'
import { KIT_PAGE, LEGACY } from '../kit-route'
import { BLOCKS } from './blocks'
import { CONTROLS } from './controls'
import { SURFACES, TONES, TYPES } from './foundations'
import { CREW_NAMES, HERO_ITEMS, HERO_PAGES } from './hero'
import { KEYFRAMES } from './motion'
import { ROW_ITEMS } from './rows'

import type { MotionFilter, ThemeFilter } from '../../../sdk'
import type { Named, Section } from './types'

export type GroupId = string

export { kitRoute, KIT_ROUTE } from '../kit-route'
export { SURFACES, TONES, TYPES, type ToneItem } from './foundations'
export { CREW_NAMES, HERO_ITEMS, HERO_PAGES } from './hero'
export { KEYFRAMES, type Keyframe } from './motion'
export { ROW_ITEMS } from './rows'

export const CONTROL_SECTIONS: Section[] = [...CONTROLS, ...BLOCKS]

export const FIXTURES = ['default', 'long', 'failing', 'waiting', 'empty', 'loading'] as const
export type Fixture = (typeof FIXTURES)[number]

// `wide` is one column; the others draw the 430px column alone or after a wide one.
const MODES = ['wide', 'sidebar', 'wide+sidebar'] as const
export type Mode = (typeof MODES)[number]

const THEME_VALUES: ThemeFilter[] = ['dark', 'light']
const MOTION_VALUES: MotionFilter[] = ['on', 'off']

type KitState = { item?: string; mode: Mode; fixture: Fixture; theme: ThemeFilter; motion: MotionFilter }

export const SECTIONS = [
  ['foundations', 'Foundations'],
  ['components', 'Components'],
] as const
type SectionId = (typeof SECTIONS)[number][0]

type Filter = 'motion' | 'fixture'

export type GroupInfo = {
  id: GroupId
  section: SectionId
  slug: string
  title: string
  icon: LucideIcon
  names: () => Named[]
  filters: Filter[]
  // Drawn only in the sidebar: a wide tab has none of it.
  sidebar?: boolean
  // The tree's heading the group nests under.
  parent?: string
}

const sectionItems =
  (...ids: string[]) =>
  () =>
    CONTROL_SECTIONS.filter(s => ids.includes(s.id)).flatMap(s => s.items)
const heroItems =
  (...names: string[]) =>
  () =>
    names.flatMap(n => HERO_ITEMS.filter(i => i.name === n))

type SplitPage = { id: string; title: string; names: () => Named[] }

const sectionPage = (parent: string, id: string): SplitPage => ({
  id: parent + '-' + id,
  title: CONTROL_SECTIONS.find(s => s.id === id)?.title ?? id,
  names: sectionItems(id),
})

// The long groups, each split into pages nested under its heading; the old one-page slug names `slug`.
export const SPLIT_PAGES: {
  slug: string
  title: string
  icon: LucideIcon
  filters: Filter[]
  pages: SplitPage[]
}[] = [
  {
    slug: 'controls',
    title: 'Controls',
    icon: RectangleEllipsis,
    filters: ['motion', 'fixture'],
    pages: [sectionPage('controls', 'actions'), sectionPage('controls', 'hints')],
  },
  {
    slug: 'blocks',
    title: 'Blocks',
    icon: LayoutPanelTop,
    filters: ['motion', 'fixture'],
    pages: [sectionPage('blocks', 'containers'), sectionPage('blocks', 'documents')],
  },
  {
    slug: 'patrol',
    title: 'Patrol blocks',
    icon: Bot,
    filters: ['motion', 'fixture'],
    pages: ['widgets', 'bodies', 'areas', 'repos', 'instructions-blocks', 'pins'].map(id => sectionPage('patrol', id)),
  },
  {
    slug: 'leaders',
    title: 'Leader blocks',
    icon: Columns3,
    filters: ['motion', 'fixture'],
    pages: ['shared', 'issues', 'foreman', 'reviews'].map(id => sectionPage('leaders', id)),
  },
  {
    slug: 'task',
    title: 'Task blocks',
    icon: ClipboardList,
    filters: ['motion', 'fixture'],
    pages: ['scene', 'parts', 'lists'].map(id => sectionPage('task', id)),
  },
]

const group = (
  section: SectionId,
  slug: string,
  title: string,
  icon: LucideIcon,
  names: () => Named[],
  filters: Filter[] = [],
): GroupInfo => ({ id: slug, section, slug, title, icon, names, filters })

const splitGroups = (slug: string): GroupInfo[] =>
  SPLIT_PAGES.filter(s => s.slug === slug).flatMap(s =>
    s.pages.map(p => ({ ...group('components', p.id, p.title, s.icon, p.names, s.filters), parent: s.title })),
  )

export const GROUPS: GroupInfo[] = [
  group('foundations', 'colours', 'Colours', Palette, () => [...SURFACES, ...TONES]),
  group('foundations', 'type', 'Type', Type, () => TYPES),
  group('foundations', 'motion', 'Motion', Activity, () => KEYFRAMES, ['motion']),
  ...splitGroups('controls'),
  group('components', 'marks', 'Marks', CircleDot, sectionItems('marks'), ['motion', 'fixture']),
  group('components', 'rows', 'Rows', Rows3, () => ROW_ITEMS, ['motion', 'fixture']),
  ...splitGroups('blocks'),
  ...splitGroups('leaders'),
  ...splitGroups('task'),
  ...HERO_PAGES.map(([slug, title, names]) => ({
    ...group('components', 'hero-' + slug, title, Clapperboard, heroItems(...names), ['motion']),
    parent: 'Hero',
    sidebar: true,
  })),

  group('components', 'crew', 'Crew', Users, heroItems(...CREW_NAMES), ['motion', 'fixture']),
  ...splitGroups('patrol'),
  group('components', 'team', 'Team blocks', Contact, sectionItems('team-blocks'), ['motion', 'fixture']),
]

export const KIT_ITEMS = GROUPS.reduce((n, g) => n + g.names().length, 0)

// The page of a split group holding `item`, else its first.
function splitAt(slug?: string, item?: string): GroupInfo | undefined {
  const s = SPLIT_PAGES.find(p => p.slug === slug)
  const page = s?.pages.find(p => item && p.names().some(n => n.name === item)) ?? s?.pages[0]
  return GROUPS.find(g => g.id === page?.id)
}

// The group a kit route names: `[section, slug]`, a section alone (its first group) or an old one-part group id; a split group's old name gives the page with `item`.
function groupAt(section?: string, slug?: string, item?: string): GroupInfo | undefined {
  if (slug === undefined && section && !(section in LEGACY)) return GROUPS.find(g => g.section === section)
  const old = slug === undefined && section ? LEGACY[section] : undefined
  const moved = slug === 'scene' || slug === 'hero' ? 'hero-states' : slug
  const split = splitAt(old ?? (section === 'components' ? moved : undefined), item)
  if (split) return split
  const id = old ?? moved
  return GROUPS.find(g => g.id === id && (old !== undefined || g.section === section))
}

export const groupOf = (section?: string, slug?: string, item?: string): GroupInfo =>
  groupAt(section, slug, item) ?? GROUPS[0]

export const groupRoute = (g: GroupInfo) => pageRoute(KIT_PAGE, g.section, g.slug)

export const itemNames = (id: GroupId): string[] => (GROUPS.find(g => g.id === id)?.names() ?? []).map(i => i.name)

const slug = (s: string) =>
  s
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-|-$/g, '')

export const itemId = (group: GroupId, name: string) => `kit-${group}-${slug(name)}`

const oneOf = <T extends string>(list: readonly T[], v: string | null, fallback: T): T =>
  list.find(x => x === v) ?? fallback

// The kit's view from the URL's query; a missing or unknown value falls back. A hand-written `+` in a mode decodes as a space.
export function kitState(q: URLSearchParams, group: GroupId): KitState {
  const item = q.get('item') ?? ''
  return {
    item: itemNames(group).includes(item) ? item : undefined,
    mode: oneOf(MODES, q.get('mode')?.replace(' ', '+') ?? null, 'wide'),
    fixture: oneOf(FIXTURES, q.get('fixture'), 'default'),
    theme: oneOf(THEME_VALUES, q.get('theme'), 'dark'),
    motion: oneOf(MOTION_VALUES, q.get('motion'), 'on'),
  }
}
