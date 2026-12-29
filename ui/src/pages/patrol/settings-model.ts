import { match } from '../../lib/board'
import { fullPhone } from '../../lib/entry'
import { textSize } from '../../lib/text-size'
import { intakeOn } from '../leader/leader'

import type { ConfigGrant, ConfigRow, ConfigSection, ConfigView, LinkRow, ProfileRoute, SwitchRow } from '../../api/web'
import type { Theme } from '../../lib/theme'
import type { Board } from '../../lib/types'

export const THEMES: [Theme, string][] = [
  ['system', 'System'],
  ['dark', 'Dark'],
  ['light', 'Light'],
]

export const THEME_NAME = 'theme'
export const THEME_DOC = 'Colours of the page, kept by this browser'
export const THEME_DEFAULT: Theme = 'system'

// The key of the switch that turns a feature on.
export const ENABLE = 'enable'
const PAGE = 'page'
const CLAUDE = 'claude'
const TEXT_SIZE = 'text-size'
const ON = 'on'
const OFF = 'off'

// What a row whose key waits in config.yml says.
export const WAITS = 'waits for reload'

// How many features the user turned off, those they hold and the new ones apart.
export const turnedOff = (b: Board): number => (b.features ?? []).filter(f => f.off_by === f.name && !f.new).length

// A key of config.yml, or with `line` a piece of the file: its value is the YAML from that line, `own` the file's own
// lines, and `holds` are the rows it stands for.
export type SettingKey = ConfigRow & { line?: number; own?: boolean; holds?: ConfigRow[] }

const under = (piece: string, key: string) =>
  key === piece || key.startsWith(piece + '.') || key.startsWith(piece + '[')

// The rows of a section with each piece in place of the set rows without a form it holds.
function withPieces({ rows, pieces = [] }: ConfigSection): SettingKey[] {
  const keys: SettingKey[] = [...rows]
  for (const { key, text, doc, line, own, pending } of pieces) {
    const holds = rows.filter(r => r.set && !r.edit && under(key, r.key))
    const itself = holds.find(r => r.key === key)
    const at = keys.findIndex(k => holds.includes(k))
    const piece: SettingKey = {
      key,
      value: text,
      builtin: itself?.builtin ?? '',
      doc,
      store: 'config.yml',
      set: true,
      pending,
      line,
      own,
      holds,
    }
    keys.splice(at < 0 ? keys.length : at, 0, piece)
    for (const r of holds) keys.splice(keys.indexOf(r), 1)
  }
  return keys
}

// Everything one feature is set by; `theme` marks the feature the browser's own theme is listed under.
export type SettingGroup = {
  feature: string
  switches: SwitchRow[]
  keys: SettingKey[]
  links: LinkRow[]
  routes: ProfileRoute[]
  grants: ConfigGrant[]
  theme?: boolean
}

// The features with their settings by name; a paired phone has no text size of its own.
export function settingGroups(view: ConfigView): SettingGroup[] {
  const switches = (view.switches ?? []).filter(s => s.key !== TEXT_SIZE || !fullPhone())
  const names = new Set([
    ...view.sections.map(s => s.name),
    ...switches.map(s => s.feature),
    ...(view.links ?? []).map(l => l.feature),
    ...(view.allowed ?? []).map(g => g.feature),
    PAGE,
    ...(view.routes.length ? [CLAUDE] : []),
  ])
  return [...names]
    .sort((a, b) => a.localeCompare(b))
    .map(feature => ({
      feature,
      switches: switches.filter(s => s.feature === feature),
      keys: view.sections.filter(s => s.name === feature).flatMap(withPieces),
      links: (view.links ?? []).filter(l => l.feature === feature),
      routes: feature === CLAUDE ? view.routes : [],
      grants: (view.allowed ?? []).filter(g => g.feature === feature),
      ...(feature === PAGE && { theme: true }),
    }))
}

export const settingCount = (g: SettingGroup): number => g.switches.length + g.keys.length + (g.theme ? 1 : 0)

export const setCount = (g: SettingGroup, themed = false): number =>
  [...g.switches, ...g.keys].filter(r => r.set).length + (g.theme && themed ? 1 : 0)

export const waitCount = (g: SettingGroup): number => g.keys.filter(r => r.pending).length

// The words of a link's row: its name and where it leads.
export function linkWords({ key, feature }: LinkRow): { name: string; where: string } {
  if (key === 'review-rules') return { name: 'Review rules', where: "On the inspector's page" }
  if (key === 'remote-devices') return { name: 'Paired devices', where: 'On the remote feature' }
  return { name: key, where: `On the ${feature} feature` }
}

export type SettingAt = { section: string; key?: string }

// Whether the row is that of `key`, itself or in the piece it is.
export const standsFor = (r: SettingKey, key: string | undefined): boolean =>
  key !== undefined && (r.key === key || !!r.holds?.some(h => h.key === key))

// What the search finds a key by.
const keyWords = (r: SettingKey): (string | undefined)[] => [
  r.key,
  r.doc,
  ...(r.line === undefined ? [] : [r.value]),
  ...(r.holds ?? []).flatMap(h => [h.key, h.doc]),
]

// `themed` says whether this browser has a theme of its own.
type Find = { q?: string; onlySet?: boolean; themed?: boolean; at?: SettingAt }

// The groups the search and the filter leave, each with what they leave of it; the feature and key an address names stay.
export function findSettings(groups: SettingGroup[], { q = '', onlySet, themed, at }: Find): SettingGroup[] {
  if (!q && !onlySet) return groups
  return groups.flatMap(g => {
    const named = match(q, g.feature)
    const has = (...words: (string | undefined)[]) => named || match(q, ...words)
    const left: SettingGroup = {
      ...g,
      switches: g.switches.filter(s => (!onlySet || s.set) && has(s.key, s.doc)),
      keys: g.keys.filter(
        r => (at?.section === g.feature && standsFor(r, at.key)) || ((!onlySet || r.set) && has(...keyWords(r))),
      ),
      links: onlySet ? [] : g.links.filter(l => has(linkWords(l).name, l.doc)),
      routes: onlySet ? [] : g.routes.filter(r => has(r.sessions, r.profile, 'profiles by session')),
      grants: onlySet ? [] : g.grants.filter(c => has(c.capability, c.does, 'granted capabilities')),
      theme: g.theme && (!onlySet || themed) && has(THEME_NAME, THEME_DOC),
    }
    const some = settingCount(left) + left.links.length + left.routes.length + left.grants.length > 0
    return some || at?.section === g.feature ? [left] : []
  })
}

// The words a page's search finds the settings by.
export const settingWords = (g: SettingGroup): string[] => [
  g.feature,
  ...g.switches.flatMap(r => [r.key, r.doc]),
  ...g.keys.flatMap(keyWords).map(w => w ?? ''),
  ...g.links.map(l => linkWords(l).name),
  ...(g.theme ? [THEME_NAME, THEME_DOC] : []),
]

const FOLD_FROM = 20

// The part of a key its entry is named by: up to a list's index, else the first two segments of a longer one.
function entryOf(key: string): string | undefined {
  const list = /^.*?\[\d+\]/.exec(key)?.[0]
  if (list) return list === key ? undefined : list
  const parts = key.split('.')
  return parts.length > 2 ? parts.slice(0, 2).join('.') : undefined
}

// Rows under one entry with their counts, or a row of its own without `entry`; `folded` is how the entry starts.
export type SettingFold = { entry?: string; folded: boolean; set: number; pending: number; rows: SettingKey[] }

// `total` is how many keys the feature has before any filter. A piece that is an entry stands in it.
export function foldEntries(keys: SettingKey[], total: number): SettingFold[] {
  const named = new Set(keys.map(r => entryOf(r.key)))
  const entryIn = (r: SettingKey) => (r.line !== undefined && named.has(r.key) ? r.key : entryOf(r.key))
  const sizes = new Map<string, number>()
  for (const r of keys) {
    const entry = entryIn(r)
    if (entry) sizes.set(entry, (sizes.get(entry) ?? 0) + 1)
  }
  const out: SettingFold[] = []
  const at = new Map<string, SettingFold>()
  for (const r of keys) {
    const entry = entryIn(r)
    const own = total >= FOLD_FROM && entry && (sizes.get(entry) ?? 0) > 1 ? entry : undefined
    let fold = own ? at.get(own) : undefined
    if (!fold) {
      fold = { entry: own, folded: !!own, set: 0, pending: 0, rows: [] }
      if (own) at.set(own, fold)
      out.push(fold)
    }
    fold.rows.push(r)
    fold.set += r.set ? 1 : 0
    fold.pending += r.pending ? 1 : 0
  }
  return out
}

export function onOff(on: boolean | undefined): string | undefined {
  if (on === undefined) return undefined
  return on ? ON : OFF
}

// The board's word for what the switch stands at.
function boardValue(b: Board, row: SwitchRow): string | undefined {
  const args: { [key: string]: string | undefined } = row.values.find(v => v.args)?.args ?? {}
  if (args.leader) return onOff(intakeOn(b, args.leader))
  switch (row.key) {
    case ENABLE:
      return onOff(!b.features?.find(f => f.name === row.feature)?.off_by)
    case 'docker-power':
    case 'kind-power':
      return onOff(b.power?.units.find(u => u.name === row.feature)?.on)
    case 'awake-mode':
      return b.awake && (b.awake.mode || OFF)
    case TEXT_SIZE:
      return textSize(b.text_size?.size || undefined)
    case 'pins-place':
      return b.pins?.place || undefined
    case 'pins-fold':
      return b.pins?.fold || undefined
    case 'remote-tailnet':
      return onOff(b.remote?.enabled)
    case 'remote-lan':
      return onOff(b.remote?.lan.entry.on)
  }
  return undefined
}

// What a switch stands at: `set` for a chosen value nothing names.
export const switchValue = (b: Board, row: SwitchRow): string =>
  (row.value || boardValue(b, row)) ?? (row.set ? 'set' : row.default)

export const choicesOf = (row: SwitchRow) => row.values.filter(v => v.command)

const EMPTY = new Set(['', '""', "''", '[]', '{}', 'null'])

export const isEmpty = (v: string | undefined | null) => EMPTY.has((v ?? '').trim())

export const valueText = (v: string | undefined | null): string => (isEmpty(v) ? 'empty' : String(v))

export const shownValue = (r: ConfigRow, v: string | undefined): string =>
  (v === '0' || v === '0s') && r.zero ? `${v} — ${r.zero}` : valueText(v)

// The default a key falls back to without the file's value.
export const defaultOf = (r: ConfigRow) => (!r.set || r.default ? r.value : r.builtin)

type StoreSign = { kind: 'config' | 'database' | 'file' | 'browser'; text: string }

function storeSign(store: string): StoreSign {
  if (store === 'browser') return { kind: 'browser', text: store }
  if (store.startsWith('.run/')) return { kind: 'file', text: store }
  const [text] = store.split(':')
  return { kind: text === 'config.yml' ? 'config' : 'database', text }
}

// The three signs of a row: chosen or not, when a change acts, and where it is kept; `edit` is a key only the file changes.
export type Signs = { set: boolean; acts: 'instantly' | 'after reload'; store: StoreSign; edit: boolean }

export function signsOf(row: SwitchRow | ConfigRow): Signs {
  const store = storeSign(row.store)
  return {
    set: row.set,
    acts: row.live ? 'instantly' : 'after reload',
    store,
    edit: store.kind === 'config' && !('edit' in row && row.edit),
  }
}
