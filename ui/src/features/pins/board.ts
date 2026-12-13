import {
  href,
  PartCount,
  PartCritter,
  PartLine,
  PartMark,
  PartRecord,
  phoneWhy,
  PinFeature,
  PinPageKind,
  PinRecord,
} from '../../sdk'

import type { Board, PinAction, PinBody, PinPart, PinsView, PinView as Served } from '../../sdk'

// A widget's size in square cells: columns x rows.
export type PinSpan = { cols: 1 | 2 | 3 | 4; rows: 1 | 2 }

// The pages that show a Pins block, each pin showing on the page it was made for only.
export const PIN_PAGES = [
  { id: 'patrol', label: 'Patrol' },
  { id: 'issues', label: 'Issues' },
  { id: 'tasks', label: 'Tasks' },
  { id: 'reviews', label: 'Reviews' },
  { id: 'task', label: 'Task' },
] as const

export type PinPage = (typeof PIN_PAGES)[number]['id']
export type PinPlace = 'top' | 'bottom'
// The page of a pin that is a row of the sidebar's Features block; no Pins block shows it.
const SIDEBAR = 'sidebar'
type PinOn = PinPage | typeof SIDEBAR
type PinEntry = NonNullable<Served['entry']>
// A row the Sidebar tab offers; `id` is its pin once added.
export type SidebarPin = { route: string; widget: string; size: string; id?: number; entry: PinEntry }
export type PinFold = 'folds' | 'static'

export type PinView = {
  id: number
  route: string
  kind: string
  size: 's' | 'l'
  widget: string
  feature?: string // the feature an own pin is of
  cols?: PinSpan['cols']
  rows?: PinSpan['rows']
  sizes: PinSpan[]
  pinned?: boolean // a catalog entry already pinned on Patrol
  pinnedOn?: PinOn[] // a catalog entry's pages it is pinned on
  page?: PinOn
  name?: string // a catalog entry's name in its bar
  label: string
  body: PinBody
  actions?: PinAction[]
}

const COLS: PinSpan['cols'][] = [1, 2, 3, 4]
const ROWS: PinSpan['rows'][] = [1, 2]

// 'COLSxROWS' with cols 1..4 and rows 1..2, else null.
export function parseSize(s: string): PinSpan | null {
  const m = /^(\d)x(\d)$/.exec(s)
  const cols = COLS.find(c => String(c) === m?.[1])
  const rows = ROWS.find(r => String(r) === m?.[2])
  return cols && rows ? { cols, rows } : null
}

export const sizeName = (s: PinSpan) => `${s.cols}x${s.rows}` as const

// The parts of a pin at a size, most important first; a critter and a record stand in the head instead.
export const partsAt = (p: PinView, s: PinSpan): PinPart[] =>
  (p.body.parts ?? []).filter(
    x => x.kind !== PartCritter && x.kind !== PartRecord && (!x.at?.length || x.at.includes(sizeName(s))),
  )

const ROOM = { 1: [0, 1], 2: [2, 4] }

// The parts a widget of this size draws under its head.
export const faceParts = (p: PinView, s: PinSpan): PinPart[] =>
  partsAt(p, s)
    .filter(x => !x.peek)
    .slice(0, ROOM[s.rows][s.cols === 1 ? 0 : 1])

const lined = (x: PinPart) => x.kind === PartLine || x.kind === PartCount || x.kind === PartMark

// Why the first inert button drawn at a size may not run, and the face's first line, whose place the reason takes.
export function heldAt(p: PinView, s: PinSpan): { why: string; line?: PinPart } | undefined {
  const why = p.actions?.slice(0, buttonsOf(s)).map(offOf).find(Boolean)
  return why ? { why, line: faceParts(p, s).find(lined) } : undefined
}

// The parts the face does not draw.
export const restParts = (p: PinView, s: PinSpan): PinPart[] => {
  const line = heldAt(p, s)?.line
  const face = faceParts(p, s).filter(x => x !== line)
  return partsAt(p, s).filter(x => !face.includes(x))
}

export const critterOf = (p: PinView) => p.body.parts?.find(x => x.kind === PartCritter)?.critter
export const recordOf = (p: PinView) => p.body.parts?.find(x => x.kind === PartRecord)?.record

// How many of a widget's actions draw as buttons: none on one or two columns, one on three, two on four.
export const buttonsOf = (s: PinSpan): number => ({ 1: 0, 2: 0, 3: 1, 4: 2 })[s.cols]

// Why an action may not run: the server's reason, else this phone's.
export const offOf = (a: PinAction) => a.off || phoneWhy(a.cmd)

// What a pin draws at a size: its parts, its action buttons and a critter's big face.
export function drawnOf(p: PinView, s: PinSpan): number {
  const face = critterOf(p) && s.rows === 2 && s.cols > 1 ? 1 : 0
  return faceParts(p, s).length + Math.min(p.actions?.length ?? 0, buttonsOf(s)) + face
}

// The widget's sizes that draw more than the last one kept.
export function sizesOf(p: PinView): PinSpan[] {
  const kept: PinSpan[] = []
  let last = -1
  for (const s of p.sizes) {
    const n = drawnOf(p, s)
    if (kept.length && n <= last) continue
    kept.push(s)
    last = n
  }
  return kept
}

// A pin's own cols and rows when its widget offers them, else the default for its kind and its s or l; a size not offered draws at the largest offered.
export function spanOf(p: PinView): PinSpan {
  let s: PinSpan = p.size === 'l' ? { cols: 2, rows: 2 } : { cols: 1, rows: 1 }
  if (p.cols && p.rows) s = { cols: p.cols, rows: p.rows }
  else if (p.kind === PinPageKind || p.kind === PinRecord) s = { cols: 4, rows: 1 }
  const sizes = sizesOf(p)
  if (!sizes.length || sizes.some(z => z.cols === s.cols && z.rows === s.rows)) return s
  return sizes[sizes.length - 1]
}

const pageOf = (s: Served): PinOn =>
  s.page === SIDEBAR ? SIDEBAR : (PIN_PAGES.find(p => p.id === s.page)?.id ?? 'patrol')

function viewOf(s: Served): PinView {
  let route = s.route.split('/')
  if (s.kind === PinFeature && route.length > 3) route = [...route.slice(0, 2), route.slice(2).join('/')]
  const last = route[route.length - 1] ?? ''
  const pin: PinView = {
    id: s.id,
    route: href(...route),
    kind: s.kind,
    page: pageOf(s),
    size: s.size === 'l' ? 'l' : 's',
    widget: s.widget,
    sizes: s.sizes.flatMap(z => parseSize(z) ?? []),
    label: s.label || last,
    body: s.body ?? { head: {} },
  }
  if (s.kind === PinFeature && s.widget !== PinFeature) pin.feature = last
  const own = parseSize(`${s.cols}x${s.rows}`)
  if (own) {
    pin.cols = own.cols
    pin.rows = own.rows
  }
  if (s.actions?.length) pin.actions = s.actions
  return pin
}

// The pins a page's block draws, in the board's order; a broken pin stays in the store and is not drawn.
export const pinsOf = (v: PinsView, page: PinPage = 'patrol'): PinView[] =>
  v.items.filter(s => !s.broken && pageOf(s) === page).map(viewOf)

type CatalogBoard = Pick<Board, 'pins' | 'pin_catalog'>

// The widgets the page at route offers to pin, the default one first.
const catalogOf = (route: string, b: CatalogBoard): PinView[] =>
  (b.pin_catalog ?? [])
    .filter(s => s.route === route && !s.broken)
    .map(s => {
      const pin = viewOf(s)
      const on = (b.pins?.items ?? []).filter(p => p.route === route && p.widget === s.widget).map(pageOf)
      const name = pin.feature ? s.name : route.split('/').slice(2).join('/')
      return { ...pin, name, pinned: on.includes('patrol'), pinnedOn: on }
    })

export const featureCatalog = (name: string, b: CatalogBoard) => catalogOf(`patrol/feature/${name}`, b)

// Each catalog pin of the feature with an entry, then the added pins with none now, which can only be removed.
export function sidebarPins(name: string, b: CatalogBoard): SidebarPin[] {
  const route = `patrol/feature/${name}`
  const added = (b.pins?.items ?? []).filter(s => s.route === route && s.page === SIDEBAR)
  const offered = (b.pin_catalog ?? []).flatMap(s => {
    if (s.route !== route || s.broken || !s.entry) return []
    const id = added.find(a => a.widget === s.widget)?.id
    return [{ route, widget: s.widget, size: s.sizes[0] ?? '', id, entry: s.entry }]
  })
  const rest = added
    .filter(a => !offered.some(o => o.widget === a.widget))
    .map(a => ({
      route,
      widget: a.widget,
      size: a.sizes[0] ?? '',
      id: a.id,
      entry: { tone: a.broken ? 'fail' : 'idle', text: a.name, sub: a.broken ?? 'nothing to show now' },
    }))
  return [...offered, ...rest]
}

export const memberCatalog = (role: string, b: CatalogBoard) => catalogOf(`patrol/critters/${role}`, b)

// Every pinned id of a page in the board's order, broken ones too: `pin-order` refuses a list that misses one.
export const pinsOrder = (v: PinsView, page: PinPage = 'patrol'): number[] =>
  v.items.filter(s => pageOf(s) === page).map(s => s.id)

export const pinsPlace = (v: PinsView): PinPlace => (v.place === 'bottom' ? 'bottom' : 'top')

export const pinsFold = (v: PinsView): PinFold => (v.fold === 'static' ? 'static' : 'folds')
