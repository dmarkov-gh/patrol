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
  planCounts,
  SENIOR,
  TONE,
  viewRows,
} from '../../sdk'
import {
  cardOrder,
  causeKey,
  causeLine,
  featureMatches,
  featureWord,
  holderOf,
  markTone,
  pinsOf,
  pinsPlace,
  settingGroups,
  settingWords,
  turnedOff,
  waitCount,
} from '../../sdk/patrol'
import { linkParts, type Links } from './activity'
import { noticesOf } from './alerts'
import { problemGroups } from './engine'
import { runtimeParts, type RuntimePart } from './runtime'

import type {
  AgentPlan,
  Board,
  Cause,
  ConfigView,
  DeskGroup,
  DeskItem,
  DeskLanding,
  DeskViewRows,
  FeatureRow,
  ListPage,
  Tone,
} from '../../sdk'

export type PatrolView = 'home' | 'engine' | 'activity'

export type PatrolItem = DeskItem<'section' | 'notice' | 'cause' | 'feature' | 'runtime' | 'link'>

type Group = DeskGroup<PatrolItem>
export type PatrolViews = Record<PatrolView, DeskViewRows<PatrolItem>>

export const causesOf = (b: Board): Cause[] => [...(b.causes ?? []), ...(b.errors ?? [])]

const causeRow = (c: Cause) => 'cause:' + causeKey(c)
const featureRow = (name: string) => 'feature:' + name

// The pages the desk draws whole on its right.
export const SECTIONS = ['pins', 'instructions', 'critters', 'settings', 'plans'] as const
export type DeskSection = (typeof SECTIONS)[number]

export const sectionTitle = (section: DeskSection) =>
  ({
    pins: 'Pins',
    instructions: pageLabel('instructions'),
    critters: 'Critters',
    settings: pageLabel('settings'),
    plans: 'Plans',
  })[section]

export const LINKS: ListPage[] = ['deliveries', 'subscriptions', 'events', 'calls']

const GROUPS: { id: string; view: PatrolView }[] = [
  { id: 'pins', view: 'home' },
  { id: 'notices', view: 'home' },
  { id: 'garage', view: 'home' },
  { id: 'unready', view: 'engine' },
  { id: 'features', view: 'engine' },
  { id: 'server', view: 'engine' },
  { id: 'page', view: 'engine' },
  { id: 'history', view: 'engine' },
  { id: 'activity', view: 'activity' },
]

// The halves of the engine view.
export type Half = 'features' | 'runtime'

const RUNTIME_GROUPS: { id: RuntimePart['group']; title: string }[] = [
  { id: 'server', title: 'Server' },
  { id: 'page', title: 'Page' },
  { id: 'history', title: 'History' },
]

// The half of the engine view a group stands in.
export const halfOf = (group: string): Half => (RUNTIME_GROUPS.some(g => g.id === group) ? 'runtime' : 'features')

// The anchors other pages link a group by; Engine's is on the groups of its features, Runtime's on its three.
export function groupId(group: string): string {
  if (halfOf(group) === 'runtime') return 'patrol-runtime'
  return group === 'features' || group === 'unready' ? ENGINE_ID : 'patrol-' + group
}

// How many instructions wait for the user, and how many agents are over their limit.
export const instructionCounts = (b: Board) => ({
  wait: b.instructions.filter(instructionWaiting).length,
  over: (b.instruction_use ?? []).filter(u => u.over).length,
})

type SectionState = { state: string; tone: Tone; yours: boolean }

// What the desk reads beside the board, null until read.
export type DeskReads = { plans?: AgentPlan[] | null; config?: ConfigView | null }

// How many keys changed in config.yml wait for a reload.
export const waitingKeys = (config?: ConfigView | null) =>
  config ? settingGroups(config).reduce((n, g) => n + waitCount(g), 0) : 0

function sectionState(b: Board, section: DeskSection, { plans, config }: DeskReads): SectionState {
  if (section === 'plans') return { state: plans ? String(planCounts(plans).open) : '', tone: 'idle', yours: false }
  if (section === 'settings') {
    const off = turnedOff(b)
    const wait = waitingKeys(config)
    const state = [wait && wait + ' waits', off && off + ' off'].filter(Boolean).join(' · ')
    return { state, tone: 'idle', yours: false }
  }
  if (section === 'instructions') {
    const { wait, over } = instructionCounts(b)
    const state = [b.instructions.length, wait && wait + ' waiting', over && over + ' over'].filter(Boolean).join(' · ')
    const late: Tone = over ? 'fail' : 'idle'
    return { state, tone: wait ? 'you' : late, yours: wait > 0 }
  }
  const pins = b.pins ? String(pinsOf(b.pins).length) : 'loading'
  return { state: section === 'pins' ? pins : String(members().length), tone: 'idle', yours: false }
}

const sectionRows = (b: Board, reads: DeskReads): PatrolItem[] =>
  SECTIONS.filter(section => section !== 'pins' || !b.pins || pinsOf(b.pins).length > 0).map(section => ({
    key: 'section:' + section,
    kind: 'section',
    of: section,
    ref: 'page',
    typeRef: true,
    title: sectionTitle(section),
    ...sectionState(b, section, reads),
  }))

const noticeRows = (b: Board): PatrolItem[] =>
  noticesOf(b).map((a, i) => ({
    key: 'notice:' + (a.id ?? `${i}:${a.text}`),
    kind: 'notice',
    of: String(i),
    ref: 'notice',
    typeRef: true,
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
    typeRef: true,
    title: c.what,
    at: c.since,
    ...causeLine(c, b.mechanic_run),
  }))

// The features that are not ready, asleep and turned-off ones apart.
const unreadyOf = (b: Board) => new Set((problemGroups(b).find(([word]) => word === 'off')?.[1] ?? []).map(x => x.key))

// A ready feature has no state word; one not ready reads what holds it.
function stateOf(f: FeatureRow, b: Board, unready: boolean) {
  const checks = b.checks ?? []
  if (unready) return holderOf(f, checks) || featureWord(f, checks)
  return f.asleep || f.off_by ? featureWord(f, checks) : ''
}

function featureGroups(b: Board, q: string): Group[] {
  const unready = unreadyOf(b)
  const found = cardOrder(b.features ?? []).filter(f => featureMatches(f, b, q))
  const rows = (not: boolean): PatrolItem[] =>
    found
      .filter(f => unready.has(f.name) === not)
      .map(f => ({
        key: featureRow(f.name),
        kind: 'feature',
        of: f.name,
        ref: 'feature',
        typeRef: true,
        title: f.name,
        state: stateOf(f, b, not),
        tone: markTone(f),
        at: f.ready ? undefined : f.since,
        yours: false,
      }))
  return [
    { id: 'unready', title: 'Not ready', rows: rows(true) },
    { id: 'features', title: 'Features', rows: rows(false) },
  ]
}

// The state words of a link's page, red by its worst count; none of Events and Calls.
function linkState(links: Links, page: ListPage): { state: string; tone: Tone } {
  const list = page === 'events' || page === 'calls' ? [] : linkParts(links)[page]
  const state = list.map(([n, word]) => `${n} ${word}`).join(' · ')
  return { state, tone: list.some(([, , fail]) => fail) ? 'fail' : 'idle' }
}

const linkRows = (links: Links): PatrolItem[] =>
  LINKS.map(page => ({
    key: 'link:' + page,
    kind: 'link',
    of: page,
    ref: 'page',
    typeRef: true,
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
    typeRef: true,
    title: p.title,
    state: p.line,
    live: p.live,
    tone: 'idle',
    yours: false,
  }))

// The views with each Runtime part's number in its row and the uptime in the Server head.
export function withRuntime(views: PatrolViews, parts: RuntimePart[], up?: string): PatrolViews {
  const lineOf = (r: PatrolItem) => parts.find(p => p.id === r.of)?.line ?? ''
  const groups = views.engine.groups.map(g =>
    halfOf(g.id) === 'runtime'
      ? {
          ...g,
          title: g.id === 'server' && up ? g.title + ' · up ' + up : g.title,
          rows: g.rows.map(r => ({ ...r, state: lineOf(r) })),
        }
      : g,
  )
  return { ...views, engine: { ...views.engine, groups } }
}

// The tones of what needs attention, the most senior first.
const SENIOR_TONES = SENIOR.map(k => TONE[k])

const seniorTone = (rows: PatrolItem[]) => SENIOR_TONES.find(t => rows.some(r => r.tone === t))

// The desk's left views; home's badge counts the rows that need attention, never a page or a done row.
export function patrolViews(b: Board, links: Links, q: string, reads: DeskReads = {}): PatrolViews {
  const held: Partial<Record<string, string[]>> = {
    pins: b.pins ? pinsOf(b.pins).map(p => p.label) : [],
    settings: ['config', ...(reads.config ? settingGroups(reads.config).flatMap(settingWords) : [])],
  }
  const wordsOf = (r: PatrolItem) => {
    if (r.kind === 'cause') return [r.ref]
    return (r.kind === 'section' && held[r.of]) || []
  }
  const found = (rows: PatrolItem[]) => rows.filter(r => match(q, ...wordsOf(r), r.title, r.state))
  // Its id is the `patrol-pins` anchor other pages link.
  const pages: Group = { id: 'pins', title: 'Pages', rows: found(sectionRows(b, reads)) }
  const garage: Group = { id: 'garage', title: 'Garage', empty: 'Garage is empty.', rows: found(causeRows(b)) }
  const notices: Group = { id: 'notices', title: 'Notices', rows: found(noticeRows(b)) }
  const top = !b.pins || pinsPlace(b.pins) === 'top'
  const due = [garage, notices].flatMap(g => g.rows).filter(r => r.tone !== 'done')
  return {
    home: {
      ...viewRows(top ? [garage, pages, notices] : [garage, notices, pages]),
      badge: { count: due.length, tone: seniorTone(due) },
    },
    engine: {
      ...viewRows([
        ...featureGroups(b, q),
        ...RUNTIME_GROUPS.map(g => ({
          ...g,
          rows: found(runtimeRows(runtimeParts(null, null).filter(p => p.group === g.id))),
        })),
      ]),
      badge: { count: unreadyOf(b).size, tone: 'fail' },
    },
    activity: viewRows([{ id: 'activity', title: 'Activity', rows: found(linkRows(links)) }]),
  }
}

// The rows as the list draws them: only a cause's feature stands before its title.
export const listed = (groups: Group[]): Group[] =>
  groups.map(g => ({ ...g, rows: g.rows.map(r => (r.ref.endsWith(':') ? r : { ...r, ref: '' })) }))

// The row the desk opens on: the first listed home row.
export const firstPick = (views: PatrolViews): string | undefined => views.home.groups.flatMap(g => g.rows).at(0)?.key

// Where a `#/patrol#ANCHOR` link lands on the desk; the hero keeps its crew's.
export function landingOf(b: Board, views: PatrolViews, anchor: string): DeskLanding<PatrolView> | undefined {
  if (anchor === CREW_ANCHOR) return undefined
  if (anchor.startsWith(DEVKUBE_PREFIX)) return { href: featureHref('kind') + '#' + anchor }
  const cause = causesOf(b).find(c => garageAnchor(c) === anchor)
  if (cause) return { view: 'home', key: causeRow(cause), flash: anchor }
  // Engine's problems had an anchor of their own; its links land on the features.
  const flash = anchor === 'patrol-problems' ? ENGINE_ID : anchor
  const at = GROUPS.find(g => groupId(g.id) === flash)
  if (!at) return undefined
  const engine = at.view === 'engine'
  const listedWith = (id: string) => (engine ? halfOf(id) === halfOf(at.id) : id === at.id)
  const key = views[at.view].groups.filter(g => listedWith(g.id)).flatMap(g => g.rows)[0]?.key
  return { view: at.view, ...(engine && { mode: halfOf(at.id) }), key, flash }
}
