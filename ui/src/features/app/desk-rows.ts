import {
  CREW_ANCHOR,
  DEVKUBE_PREFIX,
  ENGINE_ID,
  featureHref,
  garageAnchor,
  instructionWaiting,
  match,
  members,
  pageLabel,
  SENIOR,
  TONE,
  viewRows,
} from '../../sdk'
import { cardOrder, causeKey, causeLine, featureWord, markTone, pinsOf, pinsPlace } from '../../sdk/patrol'
import { linkParts, type Links } from './activity'
import { noticesOf } from './alerts'
import { ALL_READY, problemGroups } from './engine'
import { runtimeParts, type RuntimePart } from './runtime'

import type { Board, Cause, DeskGroup, DeskItem, DeskLanding, DeskViewRows, Tone } from '../../sdk'

export type PatrolView = 'home' | 'engine' | 'activity'

export type PatrolItem = DeskItem<
  'section' | 'notice' | 'cause' | 'feature' | 'check' | 'job' | 'ready' | 'runtime' | 'link'
>

type Group = DeskGroup<PatrolItem>
export type PatrolViews = Record<PatrolView, DeskViewRows<PatrolItem>>

export const causesOf = (b: Board): Cause[] => [...(b.causes ?? []), ...(b.errors ?? [])]

const causeRow = (c: Cause) => 'cause:' + causeKey(c)
const featureRow = (name: string) => 'feature:' + name

// The pages the desk draws whole on its right.
export const SECTIONS = ['pins', 'instructions', 'critters'] as const
export type DeskSection = (typeof SECTIONS)[number]

export const sectionTitle = (section: DeskSection) =>
  ({ pins: 'Pins', instructions: pageLabel('instructions'), critters: 'Critters' })[section]

export const LINKS = ['deliveries', 'subscriptions', 'events'] as const
export type LinkPage = (typeof LINKS)[number]

const GROUPS: { id: string; view: PatrolView }[] = [
  { id: 'pins', view: 'home' },
  { id: 'notices', view: 'home' },
  { id: 'garage', view: 'home' },
  { id: 'engine', view: 'home' },
  { id: 'features', view: 'engine' },
  { id: 'runtime', view: 'engine' },
  { id: 'activity', view: 'activity' },
]

// The anchors other pages link a group by; Engine's is on its features.
export function groupId(group: string): string {
  if (group === 'features') return ENGINE_ID
  return group === 'engine' ? 'patrol-problems' : 'patrol-' + group
}

// How many instructions wait for the user, and how many agents are over their limit.
export const instructionCounts = (b: Board) => ({
  wait: b.instructions.filter(instructionWaiting).length,
  over: (b.instruction_use ?? []).filter(u => u.over).length,
})

function sectionState(b: Board, section: DeskSection): { state: string; tone: Tone; yours: boolean } {
  if (section === 'instructions') {
    const { wait, over } = instructionCounts(b)
    const state = [b.instructions.length, wait && wait + ' waiting', over && over + ' over'].filter(Boolean).join(' · ')
    const late: Tone = over ? 'fail' : 'idle'
    return { state, tone: wait ? 'you' : late, yours: wait > 0 }
  }
  const pins = b.pins ? String(pinsOf(b.pins).length || 'none') : 'loading'
  return { state: section === 'pins' ? pins : members().length + ' roles', tone: 'idle', yours: false }
}

const sectionRows = (b: Board): PatrolItem[] =>
  SECTIONS.map(section => ({
    key: 'section:' + section,
    kind: 'section',
    of: section,
    ref: 'page',
    title: sectionTitle(section),
    ...sectionState(b, section),
  }))

const noticeRows = (b: Board): PatrolItem[] =>
  noticesOf(b).map((a, i) => ({
    key: 'notice:' + (a.id ?? `${i}:${a.text}`),
    kind: 'notice',
    of: String(i),
    ref: 'notice',
    title: a.text,
    state: '',
    tone: 'idle',
    at: a.ts,
    yours: false,
  }))

const causeRows = (b: Board): PatrolItem[] =>
  causesOf(b).map(c => ({
    key: causeRow(c),
    kind: 'cause',
    of: causeKey(c),
    ref: c.feature ? c.feature + ':' : 'cause',
    title: c.what,
    at: c.since,
    ...causeLine(c, b.mechanic_run),
  }))

const problemRows = (b: Board): PatrolItem[] =>
  problemGroups(b).flatMap(([word, list]) =>
    list.map(x => ({
      key: `${x.kind}:${x.key}`,
      kind: x.kind,
      of: x.key,
      ref: x.kind,
      title: x.text,
      state: word,
      tone: 'fail',
      yours: false,
    })),
  )

const READY: PatrolItem = {
  key: 'ready',
  kind: 'ready',
  of: 'ready',
  ref: 'engine',
  title: ALL_READY,
  state: '',
  tone: 'done',
  yours: false,
}

const featureRows = (b: Board): PatrolItem[] =>
  cardOrder(b.features ?? []).map(f => ({
    key: featureRow(f.name),
    kind: 'feature',
    of: f.name,
    ref: 'feature',
    title: f.name,
    state: featureWord(f, b.checks ?? []),
    tone: markTone(f),
    at: f.ready ? undefined : f.since,
    yours: false,
  }))

// The state words of a link's page, red by its worst count.
function linkState(links: Links, page: LinkPage): { state: string; tone: Tone } {
  const list = page === 'events' ? [] : linkParts(links)[page]
  const state = list.map(([n, word]) => `${n} ${word}`).join(' · ')
  return { state, tone: list.some(([, , fail]) => fail) ? 'fail' : 'idle' }
}

const linkRows = (links: Links): PatrolItem[] =>
  LINKS.map(page => ({
    key: 'link:' + page,
    kind: 'link',
    of: page,
    ref: 'page',
    title: pageLabel(page),
    ...linkState(links, page),
    yours: false,
  }))

const runtimeRows = (parts: RuntimePart[]): PatrolItem[] =>
  parts.map(p => ({
    key: 'runtime:' + p.id,
    kind: 'runtime',
    of: p.id,
    ref: 'runtime',
    title: p.title,
    state: p.line,
    tone: 'idle',
    yours: false,
  }))

// The views with a Runtime reading's gauges in their rows and its uptime in the group's head.
export function withRuntime(views: PatrolViews, parts: RuntimePart[], up?: string): PatrolViews {
  const lineOf = (r: PatrolItem) => parts.find(p => p.id === r.of)?.line ?? ''
  const groups = views.engine.groups.map(g =>
    g.id === 'runtime'
      ? { ...g, title: up ? 'Runtime · up ' + up : g.title, rows: g.rows.map(r => ({ ...r, state: lineOf(r) })) }
      : g,
  )
  return { ...views, engine: { ...views.engine, groups } }
}

// The tones of what needs attention, the most senior first.
const SENIOR_TONES = SENIOR.map(k => TONE[k])

const seniorTone = (rows: PatrolItem[]) => SENIOR_TONES.find(t => rows.some(r => r.tone === t))

// The desk's left views; home's badge counts the rows that need attention, never a page or a done row.
export function patrolViews(b: Board, links: Links, q: string): PatrolViews {
  const labels = b.pins ? pinsOf(b.pins).map(p => p.label) : []
  const wordsOf = (r: PatrolItem) => {
    if (r.kind === 'cause') return [r.ref]
    return r.kind === 'section' && r.of === 'pins' ? labels : []
  }
  const found = (rows: PatrolItem[]) => rows.filter(r => match(q, ...wordsOf(r), r.title, r.state))
  // Its id is the `patrol-pins` anchor other pages link.
  const pages: Group = { id: 'pins', title: 'Pages', rows: found(sectionRows(b)) }
  const broken = problemRows(b)
  const blocks: Group[] = [
    { id: 'notices', title: 'Notices', rows: found(noticeRows(b)) },
    { id: 'garage', title: 'Garage', empty: 'Garage is empty.', rows: found(causeRows(b)) },
    { id: 'engine', title: 'Engine', rows: found(broken.length ? broken : [READY]) },
  ]
  const top = !b.pins || pinsPlace(b.pins) === 'top'
  const due = blocks.flatMap(g => g.rows).filter(r => r.tone !== 'done')
  return {
    home: {
      ...viewRows(top ? [pages, ...blocks] : [...blocks, pages]),
      badge: { count: due.length, tone: seniorTone(due) },
    },
    engine: viewRows([
      { id: 'features', title: 'Features', rows: found(featureRows(b)) },
      { id: 'runtime', title: 'Runtime', rows: found(runtimeRows(runtimeParts(null, null))) },
    ]),
    activity: viewRows([{ id: 'activity', title: 'Activity', rows: found(linkRows(links)) }]),
  }
}

// The rows as the list draws them: only a cause's feature stands before its title.
export const listed = (groups: Group[]): Group[] =>
  groups.map(g => ({ ...g, rows: g.rows.map(r => (r.ref.endsWith(':') ? r : { ...r, ref: '' })) }))

// The row the desk opens on: the most senior cause not fine, else an Engine problem, a notice, the ready row.
export const firstPick = (views: PatrolViews): string | undefined => {
  const rows = views.home.groups.flatMap(g => g.rows)
  const of = (...kinds: PatrolItem['kind'][]) => rows.find(r => kinds.includes(r.kind))?.key
  const causes = rows.filter(r => r.kind === 'cause')
  const tone = seniorTone(causes)
  return causes.find(r => r.tone === tone)?.key ?? of('feature', 'check', 'job') ?? of('notice') ?? of('ready')
}

// Where a `#/patrol#ANCHOR` link lands on the desk; the hero keeps its crew's.
export function landingOf(b: Board, views: PatrolViews, anchor: string): DeskLanding<PatrolView> | undefined {
  if (anchor === CREW_ANCHOR) return undefined
  if (anchor.startsWith(DEVKUBE_PREFIX)) {
    if (!b.features?.some(f => f.name === 'kind')) return { href: featureHref('kind') + '#' + anchor }
    return { view: 'engine', key: featureRow('kind'), flash: anchor }
  }
  const cause = causesOf(b).find(c => garageAnchor(c) === anchor)
  if (cause) return { view: 'home', key: causeRow(cause), flash: anchor }
  const at = GROUPS.find(g => groupId(g.id) === anchor)
  if (!at) return undefined
  const key = views[at.view].groups.find(g => g.id === at.id)?.rows.at(0)?.key
  return { view: at.view, key, flash: anchor }
}
