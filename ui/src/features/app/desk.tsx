import type { ReactNode } from 'react'

import clsx from 'clsx'
import { Eye, FileCheck, LayoutGrid, List, Maximize, Minimize, Plus } from 'lucide-react'
import { Fragment, Suspense, useEffect, useEffectEvent, useLayoutEffect, useRef, useState } from 'react'

import {
  Actions,
  actMenu,
  Age,
  asCall,
  backToPin,
  Cmd,
  CONFIG_ROUTE,
  CRITTERS_ROUTE,
  DeskButton,
  DeskFeedPane,
  DeskGroups,
  GROUP_ICON,
  DeskPane,
  DeskRecord,
  DeskShell,
  edge,
  ENGINE_ID,
  featureHref,
  FILTER_ID,
  FlatBlocks,
  GARAGE_ROUTE,
  garageAnchor,
  go,
  goBack,
  goHash,
  href,
  isConfigPage,
  isSettingsPage,
  listPage,
  members,
  Meta,
  offersOf,
  openFromPin,
  openSession,
  pageRoute,
  pinOrigin,
  PLANS_ROUTE,
  plansMeta,
  RecordBox,
  recordKey,
  replaceRoute,
  run,
  SETTINGS_ROUTE,
  Skeleton,
  stepOf,
  takePinReturn,
  ToneText,
  unavailable,
  useAnchor,
  useAvailable,
  useDesk,
  useDeskArm,
  useDeskKept,
  useLoadedBoard,
  usePersistent,
  usePlans,
  useRoute,
  viewRows,
} from '../../sdk'
import {
  AskButton,
  causeActs,
  CauseBody,
  causeKey,
  checkAct,
  CRITTERS_VIEW,
  DeskPins,
  EventRows,
  featureMeta,
  FeatureScheme,
  GarageList,
  instructionLead,
  LazyInstructions,
  PATROL_DESK,
  pinActs,
  pinsFold,
  pinsOf,
  pinsOrder,
  pinsPlace,
  PinsSkeleton,
  runsByMember,
  seenSeqs,
  settingItems,
  settingSections,
  Timeline,
  turnedOff,
  UNPIN,
} from '../../sdk/patrol'
import { useLinks } from './activity'
import { noticeActs, noticesOf } from './alerts'
import { setCount, useConfig, useConfigMode } from './config'
import {
  causesOf,
  firstPick,
  groupId,
  halfOf,
  instructionCounts,
  landingOf,
  LINKS,
  listed,
  patrolViews,
  SECTIONS,
  sectionTitle,
  withRuntime,
  type DeskSection,
  type Half,
  type PatrolItem,
  type PatrolView,
} from './desk-rows'
import { runtimeParts, upNow, useCaptures, useDay, useRuntime } from './runtime'
import { RuntimePartBody } from './runtime-desk'

import type {
  Act,
  ActList,
  AgentPlan,
  Board,
  Cause,
  ConfigView,
  Desk,
  DeskAct,
  FeatureRow,
  ListDesk,
  ListPage,
  PinOrigin,
} from '../../sdk'
import type { CrittersView } from '../../sdk/patrol'

const VIEWS: PatrolView[] = ['home', 'engine', 'activity']
const i = 'size-3.5'

// `short` names the act on its button.
type RowAct = DeskAct & Pick<Act, 'id'> & { short?: string }

// What Enter may run on a cause or a notice, by the act's id.
const MAIN_ACTS = ['fix', 'rule', 'seen', 'dismiss', 'ask']

// How many of a record's actions stand in its head as buttons, more on a cause.
const SLOTS = 2
const CAUSE_SLOTS = 3

type Block = 'Garage' | 'Pins'
const BLOCKS: Block[] = ['Garage', 'Pins']

const blockRoute = (block: Block) => ({ Garage: GARAGE_ROUTE, Pins: ['patrol', 'pins'] })[block]

const BLOCK_OF: Partial<Record<PatrolItem['kind'], Block>> = { cause: 'Garage' }

const openAct = (label: string, to: string): RowAct => ({ label, icon: <LayoutGrid className={i} />, href: to })

const openFull = (block: Block): RowAct => openAct(`Open ${block} in full`, href(...blockRoute(block)))

// The feature a row is about, whose events are its feed.
function featureOfRow(b: Board, r: PatrolItem, cause?: Cause): FeatureRow | undefined {
  const name = cause?.feature ?? (r.kind === 'feature' ? r.of : undefined)
  return b.features?.find(f => f.name === name)
}

const PINS_ROW = 'section:pins'
const INSTRUCTIONS_ROW = 'section:instructions'
const SETTINGS_ROW = 'section:settings'
const CONFIG_ROW = 'section:config'
const CAPTURES_ROW = 'runtime:captures'

// The record's pin `id`, else the first one, takes the focus unless a pin, a menu or a field has it.
function focusPin(id?: number) {
  const held = document.activeElement
  if (held?.closest('[role="menu"], [role="dialog"], input, textarea')) return
  const all = [...document.querySelectorAll<HTMLElement>('[data-desk-detail] [data-pin]')]
  const own = all.find(p => p.contains(held))
  const to = own ?? all.find(p => p.dataset.pin === String(id)) ?? all.at(0)
  if (!own) to?.focus({ preventScroll: true })
  to?.scrollIntoView?.({ block: 'nearest' })
}

// What `o` widens over the list.
type Widened = 'pins' | 'garage' | 'instructions'

const wideRoute = (of: Widened) =>
  ({ pins: blockRoute('Pins'), garage: GARAGE_ROUTE, instructions: pageRoute('instructions') })[of]

type PatrolRows = Desk<PatrolItem, PatrolView>

// `row`: the list row its address picks unless `on`, one of its rows, is picked; `stay` keeps the focus in the record
// once it folds, else the list takes the keys.
type WideRow = { row?: string; on: boolean; empty: boolean; stay?: () => void }

const inRecord = (el: Element | null) => !el || el === document.body || !!el.closest('[data-desk-detail]')

// A widened record is its route: going there widens it, leaving it folds it. The address stays only while a row of the
// record is picked and it keeps the keys, and the find text does not change, save the clearing on Garage.
function useWidened(desk: PatrolRows, keys: boolean, q: string, rows: Record<Widened, WideRow>) {
  const route = useRoute().join('/')
  const wide = keys
    ? (['pins', 'garage', 'instructions'] as const).find(of => wideRoute(of).join('/') === route)
    : undefined
  const at = wide && rows[wide]
  // Set once drawn wide; `held`: the record had the keys.
  const stood = useRef<{ of: Widened; held: boolean; q: string }>(undefined)
  const folding = useRef(false)
  const leave = (back: boolean) => {
    if (folding.current) return
    folding.current = true
    const pinned = back ? pinOrigin(location.hash) : undefined
    if (pinned) return backToPin(pinned)
    if (!back || !goBack(hash => hash === href('patrol'))) replaceRoute('patrol')
  }
  const enter = useEffectEvent(() => {
    if (!at || at.on || at.empty || stood.current?.of === wide) return
    if (desk.view !== 'home') desk.show('home', true)
    else if (at.row) desk.land({ view: 'home', key: at.row })
  })
  useLayoutEffect(() => enter(), [wide, desk.view])
  const settle = useEffectEvent(() => {
    const was = stood.current
    if (!at || (was && was.of !== wide)) {
      stood.current = undefined
      folding.current = false
    }
    if (!wide || !at) {
      if (!was) return
      const { stay } = rows[was.of]
      if (!desk.hot && stay) stay()
      else if (inRecord(document.activeElement)) desk.toList()
      return
    }
    if (at.empty) return leave(false)
    if (!at.on) {
      if (stood.current) leave(false)
      return
    }
    const now = (stood.current ??= { of: wide, held: false, q })
    const found = now.q !== q && (wide !== 'garage' || !!q)
    if ((now.held && desk.hot) || found) return leave(false)
    now.held = !desk.hot
  })
  useEffect(() => settle(), [wide, at?.on, at?.empty, desk.hot, q])
  return {
    wide,
    fold: () => leave(true),
    toggle: (of: Widened) => (wide === of ? leave(true) : go(...wideRoute(of))),
  }
}

// The last focused pin, which takes the focus as the Pins widen.
function usePinFocus(ready: boolean) {
  const last = useRef<number>(undefined)
  // After the frame that focuses a picked row.
  useEffect(() => {
    if (!ready) return
    const frame = requestAnimationFrame(() => focusPin(last.current))
    return () => cancelAnimationFrame(frame)
  }, [ready])
  return {
    refocus: () => focusPin(last.current),
    onFocus: (id?: number) => {
      if (id !== undefined) last.current = id
    },
  }
}

const causeRow = (key: string) => 'cause:' + key

// `entering` takes the focus from anything but a menu or a field, else only the record's own moves.
function focusCause(c: Cause | undefined, entering: boolean) {
  const row = c && document.getElementById(garageAnchor(c))
  const held = document.activeElement
  if (!row || held?.closest('[role="menu"], [role="dialog"], input, textarea')) return
  if (row.contains(held) ? !entering : !entering && !inRecord(held)) return
  if (!row.contains(held)) row.focus({ preventScroll: true })
  row.scrollIntoView?.({ block: 'nearest' })
}

// A closing popover gives the focus to its button in a timer it sets once it is gone.
const afterPopover = (then: () => void) => void requestAnimationFrame(() => setTimeout(then))

// The row takes the focus from its own button or from nothing.
function takeBack(c?: Cause) {
  const row = c && document.getElementById(garageAnchor(c))
  const held = document.activeElement
  if (row && (!held || held === document.body || row.contains(held))) row.focus({ preventScroll: true })
}

type CauseSpot = { key: string; order: string[] }

// The focused row of the widened Garage as the causes stand now: one that left hands over to the next in the old
// `order`, else to the previous one.
function heirOf(spot: CauseSpot, keys: string[], cur?: string): CauseSpot | undefined {
  if (keys.includes(spot.key)) return spot.order.join('\n') === keys.join('\n') ? spot : { key: spot.key, order: keys }
  const at = spot.order.indexOf(spot.key)
  const near = at < 0 ? [cur, ...keys] : [...spot.order.slice(at + 1), ...spot.order.slice(0, at).reverse()]
  const key = near.find(k => k !== undefined && keys.includes(k))
  return key === undefined ? undefined : { key, order: keys }
}

// The focus of the widened Garage, which the desk's pick follows: on entering it goes to the cause the address names,
// else to the picked one.
function useCauseFocus(desk: PatrolRows, on: boolean, causes: Cause[]) {
  const anchor = useAnchor()
  const linked = causes.find(c => garageAnchor(c) === anchor)
  const keys = causes.map(causeKey)
  const cur = desk.cur?.kind === 'cause' ? desk.cur.of : undefined
  const [spot, setSpot] = useState<CauseSpot>()
  let next: CauseSpot | undefined
  if (on && spot) next = heirOf(spot, keys, cur)
  else if (on && cur !== undefined) next = { key: linked ? causeKey(linked) : cur, order: keys }
  if (next !== spot) setSpot(next)
  const key = next?.key
  if (key !== undefined && key !== cur && !desk.hot && desk.rows.some(r => r.key === causeRow(key)))
    desk.pickIn('home', causeRow(key))

  const causeOf = (k?: string) => causes.find(c => causeKey(c) === k)
  const seen = useRef<string>(undefined) // the row the focus was last given to
  const follow = useEffectEvent(() => {
    const was = seen.current
    if (key === undefined || was !== undefined) seen.current = key
    if (key !== undefined && was !== undefined && was !== key) focusCause(causeOf(key), false)
  })
  // Before the shell looks where the focus is after a pick.
  useLayoutEffect(() => follow(), [key])
  const enter = useEffectEvent(() => {
    const to = linked ?? causeOf(key)
    if (!to) return
    seen.current = causeKey(to)
    setSpot(was => was && { ...was, key: causeKey(to) })
    focusCause(to, true)
    desk.setSide('detail')
  })
  const ready = key !== undefined
  useEffect(() => {
    if (!ready || (seen.current !== undefined && !anchor)) return
    const frame = requestAnimationFrame(() => enter())
    return () => cancelAnimationFrame(frame)
  }, [ready, anchor])
  return {
    onFocus: (k: string) => setSpot(was => (was && was.key !== k ? { ...was, key: k } : was)),
    refocus: () => afterPopover(() => takeBack(causeOf(key))),
  }
}

// The sections Enter opens as columns.
const COLUMNS_OF: Partial<Record<DeskSection, string[]>> = {
  critters: CRITTERS_ROUTE,
  settings: SETTINGS_ROUTE,
  config: CONFIG_ROUTE,
  plans: PLANS_ROUTE,
}

// The row a page address picks: Settings' or Config's own.
function rowOfPage(route: string[]) {
  if (isSettingsPage(route)) return SETTINGS_ROW
  return isConfigPage(route) ? CONFIG_ROW : undefined
}

const setIn = (c: ConfigView | null) => c && c.sections.reduce((n, s) => n + setCount(s), 0)

// `keyed`: the button shows the act's key in the icon's place.
function headButton(a: RowAct, solid: boolean, keyed?: boolean): ReactNode {
  const lead = keyed && a.letter ? recordKey(a.letter) : a.icon
  if (a.href)
    return (
      <a
        href={a.href}
        className={clsx(
          'inline-flex h-7 min-w-0 items-center gap-1.5 rounded-lg px-2.5 text-12 font-medium whitespace-nowrap',
          solid
            ? 'bg-accent text-[var(--on-accent)] hover:brightness-110'
            : 'border border-line bg-panel hover:bg-hover',
        )}
      >
        {lead}
        <span className="truncate">{a.short ?? a.label}</span>
      </a>
    )
  const { confirm, safe } = a
  const look = { label: a.short ?? a.label, icon: lead, solid, confirm, safe, title: a.disabled ?? a.title }
  const call = a.cmd && asCall(a.cmd, a.args)
  if (call) return <Cmd {...call} {...look} inert={!!a.disabled} track={false} />
  return a.onSelect && <Cmd cmd="" {...look} inert={!!a.disabled} local={keyed} onPress={a.onSelect} />
}

// The `x` cap on the button that key presses.
const capped = (a: RowAct): RowAct =>
  a.letter === 'x'
    ? {
        ...a,
        icon: (
          <>
            {recordKey('x')}
            {a.icon}
          </>
        ),
      }
    : a

type Asking = { open: boolean; set: (open: boolean) => void }

// The record's actions, the first ones as buttons, what Enter runs solid; Ask past them keeps a hidden anchor for its
// launch.
const headActs = (b: Board, acts: RowAct[], main: string | undefined, cause: Cause | undefined, ask: Asking): Act[] =>
  acts.map((a, n): Act => {
    const shown = n < (cause ? CAUSE_SLOTS : SLOTS)
    if (a.id !== 'ask' || !cause) return { ...a, button: shown ? headButton(capped(a), a.label === main) : undefined }
    const launch = (
      <AskButton
        c={cause}
        b={b}
        labelled={shown}
        cap={recordKey('a')}
        open={ask.open}
        onOpenChange={ask.set}
        anchor={!shown}
      />
    )
    return shown ? { ...a, button: launch } : { ...a, button: undefined, anchor: launch }
  })

const downChecks = (b: Board, feature: string) =>
  (b.checks ?? []).filter(c => c.features?.includes(feature) && c.state === 'down' && !c.resting)

// Run check for each failing check of a feature's row; a check with no period has no command.
function checkActs(b: Board, r: PatrolItem): RowAct[] {
  const checks = (r.kind === 'feature' ? downChecks(b, r.of) : []).filter(c => c.every)
  return checks.map(({ name }) => {
    const act = checkAct(name)
    return { ...act, id: 'check-' + name, label: checks.length > 1 ? `${act.label} ${name}` : act.label }
  })
}

// Presses the button of `letter` the feature's record draws, or says why it cannot; false with none drawn.
function pressDrawn(letter: string): boolean {
  const button = document.querySelector<HTMLElement>(`[data-desk-detail] [data-press="${letter}"] button`)
  if (!button) return false
  if (button.getAttribute('aria-disabled')) unavailable(button.title)
  else button.click()
  return true
}

const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`

// What a section holds; the pins' Place and Fold as their menu rows name them now. A `wide` one names each kind of
// instruction that waits.
function SectionMeta({
  b,
  section,
  settings,
  plans,
  config,
  wide,
}: {
  b: Board
  section: DeskSection
  settings: RowAct[]
  plans: AgentPlan[] | null
  config: ConfigView | null
  wide: boolean
}) {
  if (section === 'plans') return plans && <Meta items={plansMeta(plans, true)} />
  if (section === 'config') {
    if (!config) return null
    const set = setIn(config)
    const file = (
      <span key="file" title={config.file}>
        {config.file.split('/').at(-1)}
      </span>
    )
    return <Meta items={[file, plural(config.sections.length, 'feature'), !!set && `${set} set`]} />
  }
  if (section === 'settings') {
    const off = turnedOff(b)
    return <Meta items={[plural(settingSections(b).length, 'section'), off > 0 && `${off} off`]} />
  }
  if (section === 'pins') {
    const pins = b.pins ? plural(pinsOf(b.pins).length, 'pin') : 'loading'
    return <Meta items={[pins, ...settings.map(a => a.label.split(' → ')[0])]} />
  }
  if (section === 'instructions') {
    const { wait, over } = instructionCounts(b)
    return (
      <Meta
        items={[
          ...(wide ? instructionLead(offersOf(b).length, b.instructions) : []),
          plural(b.instructions.length, 'instruction'),
          !wide && wait > 0 && (
            <ToneText key="wait" tone="you">
              {wait} waiting
            </ToneText>
          ),
          over > 0 && (
            <ToneText key="over" tone="fail">
              {over} over
            </ToneText>
          ),
        ]}
      />
    )
  }
  const runs = runsByMember(b.sessions, b.areas ?? [])
  const working = members().filter(m => runs.has(m.role)).length
  return <Meta items={[plural(members().length, 'role'), working > 0 && `${working} working`]} />
}

const linkRow = (page: ListPage) => 'link:' + page

// The rows of the activity view take the address of their list: it picks its row, and leaving the row drops it.
function useListAddress(desk: PatrolRows, keys: boolean, link?: ListPage) {
  const route = useRoute()
  const page = keys ? listPage(route) : undefined
  const stood = useRef<ListPage>(undefined) // the addressed list whose row has been picked
  const follow = useEffectEvent(() => {
    if (!page || link === page) stood.current = page
    else if (stood.current === page) replaceRoute('patrol')
    else desk.land({ view: 'activity', key: linkRow(page) })
  })
  useLayoutEffect(() => follow(), [page, link])
  return page
}

// The words in the search field of the lists that have one.
const FIELD_OF: Partial<Record<ListPage, string>> = { events: 'item or task', calls: 'task or issue' }

const listField = () => document.querySelector<HTMLElement>('[data-desk-detail] [data-page-search]')

const focusListField = () => {
  const field = listField()
  field?.focus()
  return !!field
}

type PatrolDeskProps = {
  q: string
  setQ: (q: string) => void
  heroActs: ActList
  critters: ReactNode // the Critters page's list or gallery, which a feature does not import
  plans: ReactNode // the Plans page's list, as `critters`
  settings?: ReactNode // the sections of Settings, as `critters`
  config?: ReactNode // the groups of Config, as `critters`
  feature?: (name: string, wide: boolean) => ReactNode // a feature's first column, as `critters`
  list?: (page: ListPage, desk: ListDesk) => ReactNode // a list of the activity view, as `critters`
  keys?: boolean
  pick?: string // the row a desk of the UI kit opens on
}

// Patrol's desk in Bridge under the hero: the blocks of the page as rows by view, the picked row with its actions and
// events, or the picked page whole, on the right. `keys` off keeps the UI kit's desks silent.
export function PatrolDesk(props: PatrolDeskProps) {
  const { q, setQ, heroActs, critters, plans: planList, settings: settingList, keys = true, pick } = props
  const { feature: featureBody, list, config: configList } = props
  const b = useLoadedBoard()
  const links = useLinks()
  const { plans } = usePlans()
  const { view: config } = useConfig()
  const [configMode, setConfigMode] = useConfigMode()
  const can = useAvailable()
  const [asking, setAsking] = useState('')
  const [pinAt, setPinAt] = useState<number>() // the widget with the focus, or whose menu has it
  const [news, setNews] = useState(0) // presses of New instruction
  const [storedView, setCrittersView] = usePersistent<CrittersView>(CRITTERS_VIEW, 'list')
  const base = patrolViews(b, links, q, { plans, set: setIn(config) })
  const [half, setHalf] = useDeskKept<Half>(PATROL_DESK, 'half', 'features', keys)
  const [mode, setMode] = usePersistent<'cards' | 'scheme'>('features:mode', 'cards')
  const desk = useDesk<PatrolItem, PatrolView>({
    prefix: PATROL_DESK,
    keys,
    views: VIEWS,
    q,
    setQ,
    rowsOf: v =>
      v === 'engine'
        ? { mode: half, rows: base.engine.groups.flatMap(g => (halfOf(g.id) === half ? g.rows : [])) }
        : { mode: v, rows: base[v].groups.flatMap(g => g.rows) },
    group: (_, as) => {
      if (as === 'features' || as === 'runtime') setHalf(as)
    },
    leads: [
      { row: 'section:critters', route: CRITTERS_ROUTE },
      { row: SETTINGS_ROW, route: SETTINGS_ROUTE },
      { row: CONFIG_ROW, route: CONFIG_ROUTE },
      { row: 'section:plans', route: PLANS_ROUTE },
      ...(b.features ?? []).map(f => ({ row: 'feature:' + f.name, route: ['patrol', 'feature', f.name] })),
    ],
  })
  const { cur, setSay } = desk
  const link = cur?.kind === 'link' ? LINKS.find(p => p === cur.of) : undefined
  const addressed = useListAddress(desk, keys, link)
  const rt = useRuntime(cur?.kind === 'runtime')
  const day = useDay(cur?.key === 'runtime:day')
  const captures = useCaptures(cur?.key === CAPTURES_ROW, false)
  const parts = runtimeParts(rt.reading, rt.tab, day.day, captures.list)
  const read = withRuntime(base, parts, rt.reading ? upNow(rt.reading, rt.seen) : undefined)
  const views = {
    ...read,
    engine: { ...viewRows(read.engine.groups.filter(g => halfOf(g.id) === half)), badge: read.engine.badge },
  }
  const showHalf = (to: Half) => {
    desk.show('engine', true)
    setHalf(to)
  }

  const causes = causesOf(b)
  const anchor = useAnchor()
  const linked = causes.find(c => garageAnchor(c) === anchor) ?? causes.at(0)
  const home = desk.view === 'home'
  const onPins = home && cur?.key === PINS_ROW
  const pinCount = b.pins && pinsOf(b.pins).length
  const wideRows: Record<Widened, WideRow> = {
    pins: { row: PINS_ROW, on: onPins, empty: pinCount === 0, stay: () => pinFocus.refocus() },
    garage: {
      row: linked && causeRow(causeKey(linked)),
      on: home && cur?.kind === 'cause',
      empty: causes.length === 0,
    },
    instructions: {
      row: INSTRUCTIONS_ROW,
      on: home && cur?.key === INSTRUCTIONS_ROW,
      empty: false,
      stay: () => document.activeElement?.scrollIntoView?.({ block: 'nearest' }),
    },
  }
  const { wide, fold, toggle } = useWidened(desk, keys, q, wideRows)
  const pinFocus = usePinFocus(wide === 'pins' && onPins && !!pinCount)
  const garageWide = wide === 'garage' && wideRows.garage.on
  const causeFocus = useCauseFocus(desk, wide === 'garage', causes)
  // Every row of the widened Garage can be picked.
  const clearFind = useEffectEvent(() => {
    if (wide === 'garage' && q) setQ('')
  })
  useLayoutEffect(() => clearFind(), [wide])

  // The record of a feature, a Runtime part or a list widens in place, until another pick or other find text.
  const [widened, setWidened] = useState<{ key: string; q: string }>()
  // The address of the runtime half lands on it folded.
  const runtimeAddress = useRoute().join('/') === 'patrol/runtime' && keys
  if (widened && (runtimeAddress || widened.key !== cur?.key || widened.q !== q)) setWidened(undefined)
  const rowWide = !wide && !!widened && widened.key === cur?.key && widened.q === q
  const [folds, setFolds] = useState(0)
  const foldRow = () => {
    setWidened(undefined)
    setFolds(n => n + 1)
    desk.toList()
  }
  // The focus leaves the record as the list is drawn again, a capture it stood on included.
  const focusFolded = useEffectEvent(() => {
    if (folds) document.querySelector<HTMLElement>(`[data-desk-row="${cur?.key}"]`)?.focus({ preventScroll: true })
  })
  useLayoutEffect(() => focusFolded(), [folds])
  const toggleRow = () => {
    if (rowWide) return foldRow()
    if (!cur) return
    setWidened({ key: cur.key, q })
    if (desk.hot) desk.toDetail(box => (link && box.querySelector<HTMLElement>('[data-desk-into]')) || box)
  }

  const onFeatures = desk.view === 'engine' && half === 'features'
  const scheme = mode === 'scheme'
  const flipScheme = () => setMode(scheme ? 'cards' : 'scheme')
  const drawnScheme = useRef(scheme)
  // The focused row leaves with the list or the scheme, so the picked one takes the focus again.
  const refocusPick = useEffectEvent(() => {
    if (drawnScheme.current === scheme) return undefined
    drawnScheme.current = scheme
    if (!desk.hot) return undefined
    if (!scheme) return void desk.toList()
    // Without a scroll, which could take the scheme's head out of sight.
    const frame = requestAnimationFrame(() =>
      document.querySelector<HTMLElement>(`[data-desk-row="${cur?.key}"]`)?.focus({ preventScroll: true }),
    )
    return () => cancelAnimationFrame(frame)
  })
  useEffect(() => refocusPick(), [scheme])

  const route = useRoute()
  const address = route.join('/')
  const engineAddress = keys && address === 'patrol/engine'
  const pageRow = keys ? rowOfPage(route) : undefined
  const unseen = useRef<string>(undefined) // the row a page address picked, not scrolled to yet
  const toAddressed = useEffectEvent(() => {
    if (engineAddress) desk.land({ view: 'engine', mode: 'features' })
    else if (runtimeAddress) desk.land({ view: 'engine', mode: 'runtime', key: 'runtime:overview' })
    else if (pageRow) {
      desk.land({ view: 'home', key: pageRow })
      unseen.current = pageRow
    } else return
    replaceRoute('patrol')
  })
  useLayoutEffect(() => toAddressed(), [address])
  // In a frame: a fresh page has then been put at its top.
  const toPageRow = useEffectEvent(() => {
    if (!unseen.current || cur?.key !== unseen.current) return
    unseen.current = undefined
    desk.toList()
  })
  useEffect(() => {
    const frame = requestAnimationFrame(() => toPageRow())
    return () => cancelAnimationFrame(frame)
  }, [address, cur?.key])

  const returned = useRef<PinOrigin>(undefined)
  const backTo = useRef<number>(undefined) // the pin that gets the keys back
  const toPin = (from: PinOrigin) => {
    if (pinCount === 0) return desk.home()
    const all = b.pins ? pinsOf(b.pins) : []
    const to = all.find(p => p.id === from.id) ?? all.at(Math.min(from.at, all.length - 1))
    desk.land({ view: 'home', key: PINS_ROW })
    pinFocus.onFocus(to?.id ?? from.id)
    backTo.current = to?.id ?? from.id
  }
  const start = useEffectEvent(() => {
    // Kept in a ref: StrictMode runs this twice and the return is handed out once.
    const from = (returned.current ??= takePinReturn())
    if (from) return toPin(from)
    if (engineAddress || runtimeAddress || pageRow || addressed || desk.landing) return
    if (wide && !wideRows[wide].empty) return
    if (desk.path && !pick) {
      if (!desk.path.startsWith('feature:')) return desk.land({ view: 'home', key: desk.path })
      return desk.land({ view: 'engine', mode: 'features', key: desk.path })
    }
    const key = pick ?? firstPick(base)
    if (key && !desk.remembers('home')) desk.pickIn('home', key)
  })
  useLayoutEffect(() => start(), [])
  // A record a pin opened folds with the desk still drawn.
  const folded = useEffectEvent(() => {
    const from = takePinReturn()
    if (from) toPin(from)
  })
  useLayoutEffect(() => folded(), [wide, addressed])
  // A frame after the one that focuses the picked row.
  useEffect(() => {
    const id = backTo.current
    if (id === undefined || !onPins || !pinCount) return
    let frame = requestAnimationFrame(() => {
      frame = requestAnimationFrame(() => {
        focusPin(id)
        backTo.current = undefined
      })
    })
    return () => cancelAnimationFrame(frame)
  }, [onPins, pinCount])

  const cause = cur?.kind === 'cause' ? causes.find(c => causeKey(c) === cur.of) : undefined
  const pins = b.pins ? pinsOf(b.pins) : []
  const section = cur?.kind === 'section' ? SECTIONS.find(s => s === cur.of) : undefined
  const columns = section && COLUMNS_OF[section]
  if (pinAt !== undefined && (desk.hot || section !== 'pins')) setPinAt(undefined)
  const pin = section === 'pins' && !desk.hot ? pins.find(p => p.id === pinAt) : undefined
  const notice = cur?.kind === 'notice' ? noticesOf(b).at(Number(cur.of)) : undefined
  const feature = cur && featureOfRow(b, cur, cause)
  const pinned = addressed && pinOrigin(location.hash)
  const block = cur && BLOCK_OF[cur.kind]
  // A headless `call` session has no terminal.
  const session = cause?.item
    ? b.sessions.find(s => !s.call && String(stepOf(s)?.item) === String(cause.item))
    : undefined
  const settings: RowAct[] = b.pins ? settingItems(pinsPlace(b.pins), pinsFold(b.pins)) : []

  const askOpen = !!cause && asking === cur?.key
  const [askedByAct, setAskedByAct] = useState(false) // else by a row's button, which takes the focus back itself
  const setAsk = (on: boolean) => {
    setAsking(on && cur ? cur.key : '')
    if (on) setAskedByAct(true)
    else if (!garageWide) desk.toList()
    else if (askedByAct) causeFocus.refocus()
  }
  // The launch of a row of the widened Garage.
  const rowAsk = {
    open: causes.map(causeKey).find(key => causeRow(key) === asking),
    set: (key: string, on: boolean, byAct = false) => {
      if (!on) return setAsk(false)
      setAskedByAct(byAct)
      causeFocus.onFocus(key)
      setAsking(causeRow(key))
    },
  }
  // Start takes the focus, so Enter starts the chat with the default picks.
  useEffect(() => {
    if (!askOpen) return
    const frame = requestAnimationFrame(() =>
      [...document.querySelectorAll<HTMLElement>('[role="menu"] button')]
        .find(x => x.textContent.startsWith('Start'))
        ?.focus({ preventScroll: true }),
    )
    return () => cancelAnimationFrame(frame)
  }, [askOpen])

  const letterOf = (a: Act) => {
    if (a.id === 'ask') return 'a'
    return a.label === 'Dismiss' ? 'x' : undefined
  }
  const pinItems = pin && b.pins ? pinActs(pin, pins, pinsOrder(b.pins)) : []
  const newInstruction = () => setNews(n => n + 1)
  const gallery = storedView === 'gallery'
  // The focused row leaves with its view, so the record takes its focus.
  const holdRecord = () =>
    document.activeElement
      ?.closest('[data-desk-body]')
      ?.closest<HTMLElement>('[data-desk-detail]')
      ?.focus({ preventScroll: true })
  const flipCritters = () => {
    holdRecord()
    setCrittersView(gallery ? 'list' : 'gallery')
  }
  const onlySet = configMode === 'set'
  const flipConfig = () => {
    holdRecord()
    setConfigMode(onlySet ? 'all' : 'set')
  }
  // What a section's own key does, on its button and in its menu.
  const sectionAct = (of: DeskSection): RowAct | undefined => {
    if (of === 'instructions')
      return { label: 'New instruction', letter: 'n', icon: <Plus className={i} />, onSelect: newInstruction }
    if (of === 'config') {
      const [label, Icon] = onlySet ? ['All values', List] : ['Set in file', FileCheck]
      return { label, letter: 'g', icon: <Icon className={i} />, onSelect: flipConfig }
    }
    if (of !== 'critters') return undefined
    const icon = gallery ? <List className={i} /> : <LayoutGrid className={i} />
    return { label: gallery ? 'List' : 'Gallery', letter: 'g', icon, onSelect: flipCritters }
  }
  const widenAct = (on: boolean, onSelect: () => void): RowAct => {
    const [label, Icon] = on ? ['Fold back', Minimize] : ['Widen', Maximize]
    return { label, letter: 'o', icon: <Icon className={i} />, onSelect }
  }
  const wideAct = (of: Widened) => widenAct(wide === of, () => toggle(of))
  const onFeature = cur?.kind === 'feature'
  const part = cur?.kind === 'runtime' ? parts.find(p => p.id === cur.of)?.id : undefined
  const inPlace = onFeature || !!part || !!link
  const rowActs = (): RowAct[] => {
    const ctx = { b, checks: b.checks ?? [], run: b.mechanic_run }
    if (section) {
      const own = sectionAct(section)
      if (section === 'pins') return [wideAct(section), ...settings]
      if (section === 'instructions') return [...(own ? [own] : []), wideAct(section)]
      return own ? [own] : []
    }
    if (cause) return causeActs(cause, ctx, () => setAsk(true)).map(a => ({ ...a, letter: letterOf(a) }))
    if (notice) return noticeActs(notice).map(a => ({ ...a, letter: letterOf(a) }))
    if (!cur) return []
    return [...checkActs(b, cur), ...(inPlace ? [widenAct(rowWide, toggleRow)] : [])]
  }
  const acts = [...rowActs(), ...(block ? [wideAct('garage')] : [])]

  // A section, a Runtime part and a list have none, Enter steps into the content; nor has a feature, Enter opens its
  // columns.
  const mains = (): RowAct[] => {
    if (section || inPlace) return []
    return cause || notice ? acts.filter(a => a.id && MAIN_ACTS.includes(a.id)) : acts
  }

  const mainLabel = mains().find(a => !a.disabled)?.label

  const press = (a: RowAct) => {
    if (a.disabled) return unavailable(a.disabled)
    if (!can.ok) return unavailable(can.reason ?? '')
    if (a.onSelect) return a.onSelect()
    if (!a.cmd) return
    void run(a.cmd, a.args).then(ok =>
      setSay({ text: a.label + (ok ? ' sent' : ' failed'), tone: ok ? 'done' : 'fail' }),
    )
  }
  const byLetter = (l: string) => acts.find(a => a.letter === l)
  const pickFirst = () => unavailable('Pick a widget first', 'idle')
  const away = pin ? pinItems.find(a => a.letter === 'x') : byLetter('x')
  const awayWord = pin ? 'unpin' : (away?.label.toLowerCase() ?? '')
  const awayArm = useDeskArm(desk, `${cur?.key}:${pin?.id ?? ''}:x`, away?.confirm)
  const pressAway = () => {
    if (section === 'pins' && !pin) return pickFirst()
    if (onFeature) return void (pressDrawn('x') || unavailable('Nothing to turn off here', 'idle'))
    if (!away) return unavailable('Nothing to dismiss here', 'idle')
    awayArm.press(
      () => press(away),
      () => setSay(undefined),
    )
  }
  const pressAsk = () => {
    const ask = byLetter('a')
    if (ask) press(ask)
    else unavailable('Only a Garage row takes a question', 'idle')
  }
  // What `o` widens on the picked row, besides a record that widens in place.
  const widens: Widened | undefined = cause ? 'garage' : (['pins', 'instructions'] as const).find(of => of === section)
  const fullWord = (inPlace ? rowWide : !!widens && wide === widens) ? 'fold back' : 'widen'
  const pressP = () => void (pressDrawn('p') || unavailable('Nothing to update here', 'idle'))
  const full = () => {
    if (inPlace) return toggleRow()
    return widens ? toggle(widens) : false
  }

  // What Enter from the list steps into.
  let intoWord = cur?.key === CAPTURES_ROW ? 'captures' : undefined
  if (link) intoWord = 'entries'
  if (section)
    intoWord = {
      pins: 'widgets',
      instructions: 'instructions',
      critters: 'critters',
      settings: 'sections',
      config: 'groups',
      plans: 'plans',
    }[section]
  const columnsOf = (name: string) => ({ label: name, run: () => goHash(featureHref(name)) })
  let deeper = onFeature && feature ? columnsOf(feature.name) : undefined
  if (columns) deeper = { label: sectionTitle(section), run: () => go(...columns) }

  const seqs = seenSeqs(causes, b.mechanic_run)
  const seenAll: RowAct = {
    label: 'Mark all seen',
    icon: <Eye className={i} />,
    cmd: 'cause-seen',
    args: { ids: seqs },
    disabled: seqs.length ? undefined : 'No Garage row to mark seen',
  }
  const pressS = () => {
    if (desk.view !== 'home') return unavailable('Garage is in home', 'idle')
    if (section !== 'pins') return press(seenAll)
    const size = pinItems.find(a => a.cmd === 'pin-size')
    if (size) press(size)
    else pickFirst()
  }
  const move = (label: string) => {
    const a = pinItems.find(x => x.label === label)
    if (a) press(a)
    else if (pin) edge(document.activeElement)
    else pickFirst()
  }

  const feeds = !garageWide && (!!cause?.item || !!cause?.task || !!feature?.publishes?.length)
  const showFeed = feeds && desk.tab === 'activity'
  const feed = () => {
    if (cause?.item) return <Timeline filter={{ item: cause.item }} />
    if (cause?.task) return <Timeline filter={{ task: cause.task }} />
    return feature && <EventRows key={feature.name} f={feature} plain />
  }
  const feedOf = () => {
    if (cause?.item) return `${cause.item_kind ?? 'item'} #${cause.item}`
    return cause?.task ? 'task ' + cause.task : 'feature ' + (feature?.name ?? '')
  }

  const sectionBody = (of: DeskSection): ReactNode => {
    if (of === 'critters') return critters
    if (of === 'plans') return planList
    if (of === 'settings') return settingList
    if (of === 'config') return configList
    if (of === 'instructions') return <LazyInstructions desk={{ news, wide: wide === 'instructions' }} />
    if (!b.pins) return <PinsSkeleton />
    const onFocusPin = (id?: number) => {
      pinFocus.onFocus(id)
      setPinAt(id)
    }
    const onOpen = (p: (typeof pins)[number], at: number) =>
      openFromPin({ route: p.route, id: p.id, at, wide: wide === 'pins' })
    return (
      <DeskPins pins={pins} order={pinsOrder(b.pins)} settings={settings} onFocusPin={onFocusPin} onOpen={onOpen} />
    )
  }

  const body = (): ReactNode => {
    if (cause) return <CauseBody c={cause} run={b.mechanic_run} />
    return notice && <p className="max-w-[60rem] text-body break-words whitespace-pre-wrap">{notice.text}</p>
  }

  const shown = cur && views[desk.view].groups.flatMap(g => g.rows).find(r => r.key === cur.key)
  // One record for every cause: its key never follows the pick.
  const garage = shown && (
    <DeskRecord key="garage" item={{ ...shown, ref: '', title: 'Garage' }} hot={!desk.hot}>
      <div data-desk-skip className="flex flex-none flex-wrap items-center gap-x-3 gap-y-1.5 px-3 pb-2">
        <div className="min-w-24 flex-1 text-12h">
          <Meta items={[plural(causes.length, 'row')]} />
        </div>
        <div className="flex min-w-0 flex-wrap items-center gap-1.5">
          {!!seqs.length && headButton({ ...seenAll, letter: 's' }, false, true)}
          {headButton(wideAct('garage'), false, true)}
        </div>
      </div>
      <FlatBlocks.Provider value>
        <div data-desk-body className="min-h-0 overflow-y-auto border-t border-line">
          <GarageList
            causes={causes}
            run={b.mechanic_run}
            checks={b.checks ?? []}
            b={b}
            onFocus={causeFocus.onFocus}
            ask={rowAsk}
          />
        </div>
      </FlatBlocks.Provider>
    </DeskRecord>
  )
  const listRecord = shown && link && (
    <DeskRecord key={shown.key} item={shown} hot={!desk.hot} fill>
      <div className="flex min-h-0 flex-1 flex-col">
        <Suspense fallback={<Skeleton />}>
          {list?.(link, {
            wide: rowWide,
            end: (
              <div data-desk-skip className="flex-none">
                {headButton(widenAct(rowWide, toggleRow), false, true)}
              </div>
            ),
          })}
        </Suspense>
      </div>
    </DeskRecord>
  )
  const detail = shown && (
    <>
      <DeskRecord key={shown.key} item={shown} hot={!desk.hot}>
        <div data-desk-skip className="flex flex-none flex-wrap items-center gap-x-3 gap-y-1.5 px-3 pb-2">
          <div className="min-w-24 flex-1 text-12h">
            {section && <SectionMeta {...{ b, section, settings, plans, config }} wide={!!wide} />}
            {onFeature && feature && <Meta items={featureMeta(feature, b)} />}
            {!section && !onFeature && (
              <Meta
                items={[
                  shown.state && (
                    <ToneText key="state" tone={shown.tone}>
                      {shown.state}
                    </ToneText>
                  ),
                  shown.at && <Age key="age" epoch={shown.at} />,
                ]}
              />
            )}
          </div>
          <div className="flex min-w-0 flex-wrap items-center gap-1.5">
            {section && (
              <>
                {acts.length > 0 && headButton(acts[0], false, true)}
                {wide === 'instructions' && headButton(wideAct(wide), false, true)}
              </>
            )}
            {inPlace &&
              acts
                .filter(a => !onFeature || rowWide || a.letter !== 'o')
                .map(a => <Fragment key={a.label}>{headButton(a, false, !!a.letter)}</Fragment>)}
            {!section && !inPlace && (
              <Actions acts={headActs(b, acts, mainLabel, cause, { open: askOpen, set: setAsk })} spacer={false} />
            )}
          </div>
        </div>
        {section && (
          <FlatBlocks.Provider value>
            <div data-desk-body className="min-h-0 overflow-y-auto border-t border-line">
              <Suspense fallback={<Skeleton />}>{sectionBody(section)}</Suspense>
            </div>
          </FlatBlocks.Provider>
        )}
        {onFeature && feature && !showFeed && (
          <div data-desk-body className="min-h-0 overflow-y-auto border-t border-line empty:hidden">
            <Suspense fallback={<Skeleton />}>{featureBody?.(feature.name, rowWide)}</Suspense>
          </div>
        )}
        {part && (
          <RuntimePartBody
            key={part}
            part={part}
            reading={rt.reading}
            tab={rt.tab}
            err={rt.err}
            day={day}
            captures={captures}
            expanded={rowWide}
          />
        )}
        {!section && !inPlace && !showFeed && (
          <FlatBlocks.Provider value>
            <div
              data-desk-body
              className="flex min-h-0 flex-col gap-1.5 overflow-y-auto border-t border-line px-3 py-2.5 empty:hidden"
            >
              <RecordBox row={{ acts }} className="flex flex-col gap-1.5">
                {body()}
              </RecordBox>
            </div>
          </FlatBlocks.Provider>
        )}
      </DeskRecord>
      {feeds && (
        <DeskFeedPane open={showFeed} onToggle={() => desk.setTab(showFeed ? 'now' : 'activity')}>
          <p className="px-3 pb-1.5 text-meta text-mute">Events of {feedOf()}</p>
          {feed()}
        </DeskFeedPane>
      )}
    </>
  )

  const stripped = (title: string, fold: () => void) => ({ title, href: href('patrol'), fold })
  let strip = wide ? stripped(desk.view, fold) : undefined
  const besideRow = part ? 'Runtime' : 'Engine'
  if (rowWide) strip = stripped(link ? 'Activity' : besideRow, foldRow)

  // The groups of a half share one anchor, on the first of them drawn; Engine's `g` too.
  const firstDrawn = desk.view === 'engine' ? views.engine.groups.find(g => g.rows.length)?.id : undefined
  const firstFeatures = onFeatures ? firstDrawn : undefined
  const featureRows = views.engine.groups.flatMap(g => g.rows)
  const schemeList = (
    <DeskPane
      id={ENGINE_ID}
      title="Features"
      on={desk.picking.hot}
      right={<DeskButton keys="g" label="list" onPress={flipScheme} />}
    >
      <FeatureScheme
        b={b}
        icons
        q={q}
        picked={onFeature ? cur.of : undefined}
        row={f => {
          const r = featureRows.find(x => x.of === f.name)
          return r && { 'data-desk-row': r.key, 'aria-current': r.key === cur?.key || undefined }
        }}
      />
    </DeskPane>
  )

  return (
    <DeskShell
      desk={desk}
      wide={strip}
      keys={keys}
      q={q}
      setQ={setQ}
      views={views}
      modes={{
        engine: {
          items: [
            { id: 'features', label: 'engine' },
            { id: 'runtime', label: 'runtime' },
          ],
          value: half,
          key: 'e',
          onPick: id => showHalf(id === 'runtime' ? 'runtime' : 'features'),
        },
      }}
      list={
        onFeatures && scheme ? (
          schemeList
        ) : (
          <DeskGroups
            groups={listed(views[desk.view].groups)}
            q={q}
            {...desk.picking}
            idOf={id => (desk.view === 'engine' && id !== firstDrawn ? undefined : groupId(id))}
            mark={r =>
              r.key === 'section:plans' && plans ? (
                <GROUP_ICON.open aria-hidden className="size-3.5 flex-none text-faint" />
              ) : undefined
            }
            rightOf={g => {
              if (g.id === firstFeatures) return <DeskButton keys="g" label="scheme" onPress={flipScheme} />
              const holds = g.rows.some(r => r.key === desk.cur?.key)
              const widen = holds && (!!widens || inPlace) && (
                <DeskButton keys="o" label={fullWord} onPress={() => void full()} />
              )
              if (g.id === 'pins' || g.id === 'activity' || halfOf(g.id) === 'runtime') return widen || undefined
              if (g.id !== 'garage') return undefined
              const seen = section !== 'pins' && !!seqs.length
              if (!seen && !widen) return undefined
              return (
                <>
                  {seen && <DeskButton keys="s" label="mark all seen" onPress={pressS} />}
                  {widen}
                </>
              )
            }}
          />
        )
      }
      grid={onFeatures && scheme}
      detail={garageWide ? garage : listRecord || detail}
      onLeave={pinned && (() => backToPin(pinned))}
      onFind={link && FIELD_OF[link] ? focusListField : undefined}
      rowHints={
        link &&
        (row => {
          if (!row.matches('[data-pick]')) return []
          const field = FIELD_OF[link]
          return [
            link !== 'subscriptions' && { keys: '↑', label: 'filters' },
            !!field && { keys: '/', label: field, onPress: () => void focusListField() },
          ]
        })
      }
      tabbed={false}
      feeds={feeds}
      acts={acts}
      cmds={{
        main: [],
        labels: mains().map(a => a.label),
        stops: ['Cancel', UNPIN, 'Restart'],
        halts: link && ['delivery-cancel', 'subscription-cancel'],
        into: intoWord,
      }}
      deeper={deeper}
      asker={() => ({ from: 'patrol' })}
      terminal={session && (() => openSession(session, b.rollouts))}
      ownKeys={[
        { code: 'KeyS', once: true, run: pressS },
        { code: 'KeyX', once: true, run: pressAway },
        { code: 'KeyA', once: true, run: pressAsk },
        ...(widens || inPlace ? [{ code: 'KeyO', once: true, run: full }] : []),
        ...(section === 'instructions' ? [{ code: 'KeyN', once: true, run: newInstruction }] : []),
        ...(section === 'critters' ? [{ code: 'KeyG', once: true, run: flipCritters }] : []),
        ...(section === 'config' ? [{ code: 'KeyG', once: true, run: flipConfig }] : []),
        ...(onFeatures ? [{ code: 'KeyG', once: true, run: flipScheme }] : []),
        ...(onFeature ? [{ code: 'KeyP', once: true, run: pressP }] : []),
        { code: 'ArrowUp', shift: true, run: () => move('Move up') },
        { code: 'ArrowDown', shift: true, run: () => move('Move down') },
      ]}
      ownHints={[
        !!away && {
          keys: 'x',
          label: awayArm.armed ? (away.confirm ?? '') : awayWord,
          tone: awayArm.armed ? 'fail' : undefined,
          keep: awayArm.armed,
          onPress: pressAway,
        },
        !!pin && { keys: 's', label: 'size', onPress: pressS },
        pins.length > 1 && !!pin && { keys: '⇧↑↓', label: 'order' },
        section === 'instructions' && { keys: 'n', label: 'new', onPress: newInstruction },
        section === 'critters' && { keys: 'g', label: gallery ? 'list view' : 'gallery', onPress: flipCritters },
        section === 'config' && { keys: 'g', label: onlySet ? 'all values' : 'set in file', onPress: flipConfig },
        !!byLetter('a') && { keys: 'a', label: 'ask', onPress: pressAsk },
        // On another row `o` stands in the picked group's head alone: the line has no room for it at 1280.
        ((!!section && !!widens) || garageWide || inPlace) && {
          keys: 'o',
          label: fullWord,
          keep: true,
          onPress: () => void full(),
        },
        onFeatures && { keys: 'g', label: scheme ? 'list' : 'scheme', keep: true, onPress: flipScheme },
      ]}
      armedKey={
        awayArm.armed
          ? {
              key: 'x',
              label: away?.label,
              at: () => (pin && document.querySelector<HTMLElement>(`[data-pin="${pin.id}"]`)) || undefined,
            }
          : undefined
      }
      extras={[]}
      commands={[seenAll, ...(section === 'pins' ? [] : settings), ...actMenu(heroActs).filter(a => !a.info)]}
      links={BLOCKS.filter(x => x !== (section === 'pins' ? 'Pins' : block)).map(openFull)}
      landOf={anchor => landingOf(b, base, anchor)}
      filterId={FILTER_ID}
    />
  )
}
