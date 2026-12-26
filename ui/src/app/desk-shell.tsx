import type { KeyboardEvent, ReactNode } from 'react'

import clsx from 'clsx'
import {
  BookOpen,
  ChevronsUpDown,
  CornerDownLeft,
  Maximize,
  MessagesSquare,
  Minimize,
  Search,
  SquareTerminal,
} from 'lucide-react'
import { useContext, useEffect, useEffectEvent, useLayoutEffect, useRef, useState } from 'react'

import { run } from '../lib/api'
import { keepPathRow, keepPicks, pathRow, picksOf, type DeskPick } from '../lib/desk-picks'
import { routeOf } from '../lib/hash'
import { dropAnchor, go, href, replaceRoute, useAnchor, useRoute, useShortWindow } from '../lib/route'
import { useAvailable, usePersistent } from '../lib/store'
import { banterAnchor, BanterColumn } from '../pages/leader/conversation'
import { AskBook, newAskBook, type AskChoice, type LiveAsk } from '../pages/task/planner-ask'
import { inlineItem, type Acts } from '../rows/items'
import { Meta, ToneText } from '../rows/parts'
import { Md } from '../ui/chat'
import { armedTone, armedToneOf, disarmDrawn, OutwardConfirm, useArm } from '../ui/cmd'
import { Spine } from '../ui/columns'
import {
  DeskDrawn,
  DeskFolds,
  DeskFooter,
  DeskFrame,
  DeskKeyButton,
  DeskMenu,
  DeskPane,
  DeskRow,
  DeskTabs,
  recordKey,
} from '../ui/desk'
import {
  DESK_MAIN,
  DeskRecordRows,
  deskLevelOf,
  firstStop,
  FOCUSABLE,
  nearest,
  pickDesk,
  recordRowOf,
  stepDesk,
  stepFile,
  useDeskKeys,
  type DeskKey,
  type RecordRow,
  type RecordRowsApi,
} from '../ui/desk-keys'
import { Age } from '../ui/marks'
import { HERO_FOLD } from '../scene/hero'
import { blockKeys, focusedBlock, frameBlock, keepFrame, useFocusedBlock, useHasCrew, type At } from './blocks'
import { flashTo, KeyListContext, placeSaved, TOGGLE, typingIn, visible } from './hooks'
import { clearAnswer, edge, lit, litWhenDrawn, noAction, unavailable, useKeyEcho, whyOff } from './key-echo'
import { rowActsOf, wordsOf } from './page-acts'
import { ANSWER_MS, WalkContext, walkEsc, walkHint } from './walk'

import type { StartScope } from '../lib/store'
import type { Tone } from '../lib/types'
import type { DeskAct, DeskEnter, DeskHint, DeskTab, DeskTabMark } from '../ui/desk'
import type { MenuItem } from '../ui/menu'
import type { DeskPlace } from './walk'

// `key` stays a record's own through its states; `of` is the record's id on the board.
export type DeskItem<K extends string = string> = {
  key: string
  kind: K
  of: string
  ref: string
  title: string
  state: string
  tone: Tone
  at?: number
  due?: number
  yours: boolean
  log?: boolean // a row of a `log` view, its `ref` the row's type
}

export type DeskGroup<R extends DeskItem = DeskItem> = {
  id: string
  title: string
  tone?: Tone
  empty?: string
  uncounted?: boolean // its head shows no count
  rows: R[]
}

// A view with a `badge` shows its count in its tone, not `yours` or `total`.
export type DeskViewRows<R extends DeskItem = DeskItem> = {
  groups: DeskGroup<R>[]
  yours: number
  total: number
  badge?: { count: number; tone?: Tone; text?: string } // `text` is drawn beside the label
  mark?: DeskTabMark
  label?: string // of the tab; else `mode`, else the view id
  mode?: string // the grouping shown
  other?: { mode: string; groups: DeskGroup<R>[] } // the grouping not shown
}

export function viewRows<R extends DeskItem>(groups: DeskGroup<R>[]): DeskViewRows<R> {
  const rows = groups.flatMap(g => g.rows)
  return { groups, yours: rows.filter(r => r.yours).length, total: rows.length }
}

// The next row after `key` that waits for the user, from the top past the last one.
function nextYours(rows: DeskItem[], key: string): string | undefined {
  const at = rows.findIndex(r => r.key === key)
  return [...rows.slice(at + 1), ...rows.slice(0, Math.max(at, 0))].find(r => r.yours && r.key !== key)?.key
}

const TABS = ['now', 'activity', 'diff'] as const
export type RecordTab = (typeof TABS)[number]

const DESK_SIDES = new Set<string>(['list', 'record'])
const HERO_BLOCKS = new Set<string>(['hero', 'crew'])

// The `letter` of an item that a shifted arrow runs, by the arrow's code.
const SHIFTED: Partial<Record<string, string>> = { ArrowUp: '⇧↑', ArrowDown: '⇧↓' }

const i = 'size-3.5'

// Kept in the browser, or in the demo alone on the UI kit.
export function useDeskKept<T>(prefix: string, key: string, initial: T, kept: boolean): [T, (v: T) => void] {
  const own = useState(initial)
  const store = usePersistent(prefix + key, initial)
  return kept ? store : own
}

type LevelHint = { at: Element; esc: string; up: boolean; field: boolean }

type Items = (MenuItem | false | '' | undefined)[]

export const actItems = (a: Acts, onMerge?: () => void): Items => [
  ...a.inline.map(x => inlineItem(x, onMerge)),
  ...a.menu,
]

// Drops a repeat of the same command.
export function uniqueItems(items: Items): MenuItem[] {
  const seen = new Set<string>()
  return items
    .filter((x): x is MenuItem => !!x)
    .filter(x => {
      const id = x.cmd ? x.cmd + JSON.stringify(x.args) : x.label
      if (seen.has(id)) return false
      seen.add(id)
      return true
    })
}

const detailOf = () => document.querySelector<HTMLElement>('[data-desk-detail]')

// Where in the record the find field was opened from.
function newFindOrigin() {
  let pressed: Element | null = null
  let from: HTMLElement | undefined
  // A click focuses its button before it runs, so the focus is read at the press.
  const press = (e: Event) => (pressed = e.type === 'keydown' ? null : document.activeElement)
  return {
    watch: () => {
      addEventListener('pointerdown', press, true)
      addEventListener('keydown', press, true)
      return () => {
        removeEventListener('pointerdown', press, true)
        removeEventListener('keydown', press, true)
      }
    },
    take: () => {
      const at = pressed ?? document.activeElement
      from = at instanceof HTMLElement && detailOf()?.contains(at) ? at : undefined
    },
    giveBack: (gone: () => void) => {
      if (from?.isConnected) from.focus({ preventScroll: true })
      else if (from) gone()
    },
  }
}

// The drawn stops of a desk's list, in order: its rows and each Show more.
const listRows = () => [...document.querySelectorAll<HTMLElement>('[data-desk-row]')]

const rowOf = (key: string) => listRows().find(r => r.dataset.deskRow === key)

const MORE = 'more:'

const markedPane = () => document.querySelector('[data-desk] [data-on]')

// Whether a block other than the marked pane has the keys.
const elsewhere = (at?: At) => !!at && (HERO_BLOCKS.has(at.block) || (at.block === 'activity' && at.framed))

const flashPane = () => {
  if (!elsewhere(focusedBlock())) lit(markedPane())
}

const rectOf = (key: string) => rowOf(key)?.getBoundingClientRect()

const TALL_ROW = 48

// What a menu of a record row stands beside: the part of the row in sight, only the top of a tall one.
function rectIn(row: HTMLElement): DOMRect {
  const at = row.getBoundingClientRect()
  const view = row.closest('[data-desk-body]')?.getBoundingClientRect()
  const top = Math.max(at.top, view?.top ?? at.top)
  const bottom = Math.min(at.bottom, view?.bottom ?? at.bottom)
  const height = Math.max(0, bottom - top)
  return new DOMRect(at.left, top, at.width, height > innerHeight / 3 ? TALL_ROW : height)
}

function focusIn(el: HTMLElement | undefined) {
  el?.focus({ preventScroll: true })
  el?.scrollIntoView?.({ block: 'nearest' })
}

// The record row that has the focus, itself or by a control of it.
const focusedRow = () => recordRowOf(document.activeElement)

const inOverlay = () => !!document.activeElement?.closest('[role="menu"], [role="dialog"]')

// The picked row's line, once drawn; never out of a menu or dialog that opened meanwhile. Returns its frame.
function focusRow(key: string, reveal?: boolean): number {
  return requestAnimationFrame(() => {
    if (inOverlay()) return
    rowOf(key)?.focus({ preventScroll: true })
    if (reveal) revealRow(key)
  })
}

// Scrolls the list and the page to the row without focus, clear of the desk's footer, whose height depends on the
// width; `page` keeps the page still, or from moving up; `back` keeps a list whose place the history entry restored.
function revealRow(key: string, page?: 'still' | 'down', back?: boolean) {
  const row = rowOf(key)
  const main = row?.closest('main')
  const top = main?.scrollTop ?? 0
  const kept = row?.closest<HTMLElement>('[data-kept]')
  // A walk or arrow step drops the mark: the next return scrolls to its row again.
  if (!back) kept?.removeAttribute('data-kept')
  const list = back ? kept : undefined
  const listTop = list?.scrollTop ?? 0
  row?.scrollIntoView?.({ block: 'nearest' })
  if (list) list.scrollTop = listTop
  if (main && (page === 'still' || (page === 'down' && main.scrollTop < top))) main.scrollTop = top
  const footer = row?.closest('[data-desk]')?.querySelector('footer')
  if (row && main && footer && page !== 'still') {
    const view = list?.getBoundingClientRect()
    const hidden = !!view?.height && row.getBoundingClientRect().top >= view.bottom
    const under = row.getBoundingClientRect().bottom - footer.getBoundingClientRect().top
    if (under > 0 && !hidden) main.scrollTop += Math.ceil(under)
  }
  return row
}

export type DeskPicking<R extends DeskItem = DeskItem> = {
  cur?: R
  more?: string // the pane whose Show more is picked, in place of a row
  hot: boolean
  onPick: (key: string) => void
  onMenu: (key: string) => void
}

export const deskRow = <R extends DeskItem>(
  r: R,
  { cur, hot, onPick, onMenu }: DeskPicking<R>,
  { mark, indent }: { mark?: ReactNode; indent?: boolean } = {},
) => (
  <DeskRow
    key={r.key}
    rowKey={r.key}
    refText={r.ref}
    title={r.title}
    state={r.state}
    tone={r.tone}
    at={r.at}
    due={r.due}
    log={r.log}
    on={r.key === cur?.key}
    hot={hot}
    dim={!r.yours}
    indent={indent}
    mark={mark}
    onPick={() => onPick(r.key)}
    onMenu={() => onMenu(r.key)}
  />
)

type DeskGroupsProps<R extends DeskItem> = DeskPicking<R> & {
  groups: DeskGroup<R>[]
  q: string
  idOf?: (group: string) => string | undefined // the anchor other pages link the group by
  mark?: (r: R) => ReactNode
  rightOf?: (g: DeskGroup<R>) => ReactNode // sits in the group's head
}

// The jump keys of the nearest panes with rows after and before the picked one, by the panes' row counts.
export function jumpCaps(counts: number[], picked: number): ('⇧J' | '⇧K' | undefined)[] {
  const next = picked < 0 ? -1 : counts.findIndex((n, i) => i > picked && n > 0)
  const previous = counts.findLastIndex((n, i) => i < picked && n > 0)
  return counts.map((_, i) => {
    if (i === next) return '⇧J'
    return i === previous ? '⇧K' : undefined
  })
}

export function DeskGroups<R extends DeskItem>({ groups, q, idOf, mark, rightOf, ...pick }: DeskGroupsProps<R>) {
  const shown = groups.filter(g => g.rows.length > 0 || (g.empty && !q))
  if (!shown.length) return <p className="px-3 text-12h text-faint">Nothing matches.</p>
  const caps = jumpCaps(
    shown.map(g => g.rows.length),
    shown.findIndex(g => g.id === pick.more || g.rows.some(r => r.key === pick.cur?.key)),
  )
  return shown.map((g, n) => {
    const at = g.rows.findIndex(r => r.key === pick.cur?.key)
    return (
      <DeskPane
        key={g.id + q}
        paneId={g.id}
        jumpCap={caps[n]}
        id={idOf?.(g.id)}
        title={g.title}
        tone={g.rows.length ? g.tone : undefined}
        count={g.uncounted ? undefined : g.rows.length}
        on={pick.hot && (at >= 0 || pick.more === g.id || (n === 0 && !pick.cur && !pick.more))}
        reveal={at}
        empty={g.empty}
        right={rightOf?.(g)}
        rows={g.rows.map(r => deskRow(r, pick, { mark: mark?.(r) }))}
      />
    )
  })
}

type Answered<R> = { mode: string; key: string; rows: R[]; ask?: string }
type Open = 'menu' | 'row' | 'ask' | 'commands'
type Said = { text: string; tone: Tone }

// Where a link's anchor lands: another page, a dialog, or a view, the row to pick there and the element to flash.
export type DeskLanding<V extends string> =
  { href: string } | { open: () => void } | { view: V; mode?: string; key?: string; flash: string }

type DeskArming = { armedFor: string; setArmedFor: (id: string) => void }

export type Desk<R extends DeskItem, V extends string> = DeskArming & {
  views: readonly V[]
  view: V
  mode: string
  rows: R[]
  cur?: R
  hot: boolean // the list holds the keys, not the record
  tab: RecordTab
  setTab: (t: RecordTab) => void
  say?: Said
  setSay: (s?: Said) => void
  flash: () => void // the pane a key gave the keys to
  show: (view: V, keep?: boolean) => void // keep: the view's grouping stays
  pickIn: (mode: string, key: string) => void
  landing: boolean // the walk picks the row the desk opens on
  remembers: (mode: string) => boolean // the desk opened with the row picked there before
  path?: string // the row a path of columns left to open the desk on
  answer: (ask?: string) => void
  picking: DeskPicking<R>
  // For DeskShell alone.
  more?: string // as in `picking`
  leaveMore: () => void // hands the pick back to the row under Show more
  answered?: Answered<R>
  open?: Open
  setOpen: (o?: Open) => void
  near?: DOMRect
  setNear: (r?: DOMRect) => void
  setSide: (s: 'list' | 'detail') => void
  step: (d: number, stay?: boolean) => void // stay: the focus stays where it is
  jumpTo: (key: string) => void
  turn: (d: number) => void
  toList: () => void
  toDetail: (stop?: (detail: HTMLElement) => HTMLElement | undefined) => void // the record's own box with no stop
  land: (to: { view: V; mode?: string; key?: string }) => void
  // As `land`, a row the current grouping lists staying in it, unless `mode` names another.
  landOn: (view: V, key: string, mode?: string) => void
  restore: (at: DeskPlace) => void
  home: () => void // the first view's first row, else the list's frame
}

type UseDeskProps<R extends DeskItem, V extends string> = {
  prefix: string // of its kept choices in the browser
  keys: boolean // off: the choices stay in this desk alone
  views: readonly V[]
  q: string
  setQ: (q: string) => void
  rowsOf: (view: V) => { mode: string; rows: R[] } // `mode` is the view, or the name of its grouping
  group?: (view: V, mode: string) => void // turns the view to `mode`, its own name for none
  // The rows that lead into columns under `route`: left for them from one, the desk opens on it on the way back.
  leads?: { row: string; route: string[] }[]
  entry?: (view: V) => string | undefined // the row a view picks as the desk moves to it
}

// A desk's pick and choices. The page reads `cur` to give DeskShell the row's record and actions.
export function useDesk<R extends DeskItem, V extends string>({
  prefix,
  keys,
  views,
  q,
  setQ,
  rowsOf,
  group,
  leads,
  entry,
}: UseDeskProps<R, V>): Desk<R, V> {
  const walk = useContext(WalkContext)
  const walking = !!walk?.on && keys
  const [keptView, setView] = useDeskKept<string>(prefix, 'view', views[0], keys)
  const [keptTab, setTab] = useDeskKept<string>(prefix, 'tab', 'now', keys)
  const tab = TABS.find(t => t === keptTab) ?? 'now'
  const [side, setSide] = useState<'list' | 'detail'>('list')
  const [remembered] = useState(() => (keys ? picksOf(prefix) : undefined))
  const [path] = useState(() => (keys ? pathRow(prefix) : undefined))
  const [picks, setPicks] = useState<Record<string, DeskPick>>(remembered ?? {})
  const [answered, setAnswered] = useState<Answered<R>>()
  const [say, setSay] = useState<Said>()
  const [armedFor, setArmedFor] = useState('')
  const [open, setOpen] = useState<Open>()
  const [near, setNear] = useState<DOMRect>()
  const [picked, setPicked] = useState<{ mode: string; pane: string }>()
  const due = useRef(0) // the last frame that gives a row of the list the focus

  const view = views.find(v => v === keptView) ?? views[0]
  const { mode, rows } = rowsOf(view)

  // The pick stays while its row is listed; an answered row hands it to the next that waits, unless a walk does, one
  // that left to the row in its place.
  const [opening] = useState(() => {
    const key = picks[mode] ? undefined : entry?.(view)
    return key === undefined ? undefined : { mode, key, at: 0 }
  })
  let was: DeskPick | undefined = picks[mode] ?? (opening?.mode === mode ? opening : undefined)
  useEffect(() => {
    if (!opening) return
    const frame = requestAnimationFrame(() => revealRow(opening.key, 'still'))
    return () => cancelAnimationFrame(frame)
  }, [opening])
  const settled = !!answered && (answered.mode !== mode || !rows.find(r => r.key === answered.key)?.yours)
  if (settled) {
    setAnswered(undefined)
    if (answered.mode === mode && !walking) {
      const order = answered.rows.map(r => ({ ...r, yours: rows.some(x => x.key === r.key && x.yours) }))
      const next = nextYours([...order, ...rows.filter(r => !order.some(x => x.key === r.key))], answered.key)
      if (next) was = { key: next, at: 0 }
    }
  }
  const listed = rows.findIndex(r => r.key === was?.key)
  const at = listed >= 0 ? listed : Math.max(0, Math.min(was?.at ?? 0, rows.length - 1))
  const row = rows.at(at)
  if (row && (picks[mode]?.key !== row.key || picks[mode].at !== at))
    setPicks({ ...picks, [mode]: { key: row.key, at } })
  // A picked Show more leaves the row pick under it and no row current.
  const more = picked?.mode === mode ? picked.pane : undefined
  const cur = more === undefined ? row : undefined
  const stop = more === undefined ? row?.key : MORE + more

  useLayoutEffect(() => {
    if (keys) keepPicks(prefix, picks)
  }, [keys, prefix, picks])

  useEffect(() => {
    if (!answered) return
    const timer = setTimeout(() => setAnswered(undefined), ANSWER_MS)
    return () => clearTimeout(timer)
  }, [answered])

  // `path` holds the mark read on mount, which lands once; a reload inside the columns keeps it in storage.
  const arrive = useEffectEvent(() => {
    if (keys && leads) keepPathRow(prefix)
  })
  const leave = useEffectEvent(() => {
    const lead = keys ? leads?.find(l => l.row === cur?.key) : undefined
    const to = routeOf(location.hash)
    if (lead?.route.every((part, n) => to[n] === part)) keepPathRow(prefix, lead.row)
  })
  useLayoutEffect(() => {
    arrive()
    return () => leave()
  }, [])

  const pick = (key: string, reveal?: boolean, stay?: boolean) => {
    const n = rows.findIndex(r => r.key === key)
    if (n < 0) return
    setPicks({ ...picks, [mode]: { key, at: n } })
    setPicked(undefined)
    if (key !== row?.key) setAnswered(undefined)
    landOnStop(key, reveal, stay)
  }
  const flash = () => {
    if (keys) requestAnimationFrame(flashPane)
  }
  const landOnStop = (key: string, reveal?: boolean, stay?: boolean) => {
    const passes = elsewhere(focusedBlock()) || rowOf(key)?.closest('section') !== markedPane()
    setSay(undefined)
    setSide('list')
    if (stay) return requestAnimationFrame(() => revealRow(key))
    due.current = focusRow(key, reveal)
    // After the frame that focuses the row, which takes the keys from the hero.
    if (passes) flash()
  }
  const pickIn = (to: string, key: string) => {
    setPicked(undefined)
    setPicks({ ...picks, [to]: { key, at: 0 } })
  }
  // Over what the list draws, so a hidden row is never a stop.
  const step = (d: number, stay?: boolean) => {
    const drawn = listRows()
    const from = drawn.findIndex(el => el.dataset.deskRow === stop)
    const next = drawn.at(Math.max(0, from + d))?.dataset.deskRow
    if (!next || next === stop) edge(drawn[from])
    if (!next) return
    if (!next.startsWith(MORE)) return pick(next, true, stay)
    setPicked({ mode, pane: next.slice(MORE.length) })
    setAnswered(undefined)
    landOnStop(next, true, stay)
  }
  const leaveMore = () => {
    setPicked(undefined)
    if (row && document.activeElement === document.body) due.current = focusRow(row.key)
  }
  const show = (v: V, keep = false) => {
    setView(v)
    if (!keep) group?.(v, v)
    setSide('list')
    setSay(undefined)
    const key = v === view ? undefined : entry?.(v)
    if (key === undefined) return
    pickIn(rowsOf(v).mode, key)
    requestAnimationFrame(() => revealRow(key, 'still'))
  }
  const turn = (d: number) => {
    show(views[(views.indexOf(view) + d + views.length) % views.length], true)
    flash()
  }
  const toList = () => {
    setSide('list')
    if (!stop) return
    const line = rowOf(stop)
    if (line && !inOverlay()) line.focus({ preventScroll: true })
    // A row not drawn yet, or in the inert column of a widened record, takes the focus on the next frame.
    if (line && document.activeElement === line) revealRow(stop)
    else due.current = focusRow(stop, true)
  }
  const toDetail = (stop: (detail: HTMLElement) => HTMLElement | undefined = firstStop) => {
    if (more !== undefined) return noAction()
    cancelAnimationFrame(due.current)
    const was = document.activeElement
    setSide('detail')
    const box = detailOf()
    const first = box && stop(box)
    if (first) focusIn(first)
    else box?.focus({ preventScroll: true })
    if (document.activeElement === was) noAction()
  }
  const answer = (ask?: string) => {
    if (!cur?.yours) return
    setAnswered({ mode, key: cur.key, rows, ask })
  }
  const openMenu = (key: string) => {
    if (key !== cur?.key) pick(key)
    setNear(rectOf(key))
    setOpen('menu')
  }
  const land = (to: { view: V; mode?: string; key?: string }) => {
    if (q) setQ('')
    show(to.view, true)
    group?.(to.view, to.mode ?? to.view)
    setTab('now')
    if (to.key) pickIn(to.mode ?? to.view, to.key)
  }
  const landOn = (v: V, key: string, as?: string) => {
    const here = v === view && (as === undefined || as === mode) && rows.some(r => r.key === key)
    show(v, true)
    if (!here) group?.(v, as ?? v)
    setTab('now')
    pickIn(here ? mode : (as ?? v), key)
  }
  const restore = (at: DeskPlace) => {
    const v = views.find(x => x === at.view)
    if (!v) return
    setQ(at.q)
    show(v, true)
    group?.(v, at.mode)
    setTab(at.tab)
    if (at.key) pickIn(at.mode, at.key)
  }
  const home = () => {
    const to = rowsOf(views[0])
    const first = to.rows.at(0)
    const at = focusedBlock()
    show(views[0], true)
    // An answered row's hand-over would override the pick.
    setAnswered(undefined)
    if (!first) {
      setPicked(undefined)
      // A frame that has the keys already would answer `no action here`.
      requestAnimationFrame(() => frameBlock('list', at?.block === 'list' && at.framed))
      return
    }
    pickIn(to.mode, first.key)
    landOnStop(first.key, true)
  }

  // The newest message shows, so it drops the answer to a key.
  const tell = (s?: Said) => {
    clearAnswer()
    setSay(s)
  }

  const hot = side === 'list'
  return {
    views,
    view,
    mode,
    rows,
    cur,
    hot,
    tab,
    setTab,
    say,
    setSay: tell,
    flash,
    show,
    pickIn,
    landing: keys && !!walk?.landing,
    remembers: m => !!remembered?.[m],
    path,
    answer,
    picking: { cur, more, hot, onPick: key => pick(key), onMenu: openMenu },
    more,
    leaveMore,
    armedFor,
    setArmedFor,
    answered,
    open,
    setOpen,
    near,
    setNear,
    setSide,
    step,
    jumpTo: key => pick(key, true),
    turn,
    toList,
    toDetail,
    land,
    landOn,
    restore,
    home,
  }
}

// A key that asks for a second press; arming one of a desk's keys disarms the others. `onArm` runs on the first press.
export function useDeskArm({ armedFor, setArmedFor }: DeskArming, id: string, confirm?: string) {
  const { armed, needs, arm, disarm } = useArm(confirm)
  const press = (act: () => void, onArm?: () => void) => {
    if (confirm && (needs || armedFor !== id)) {
      onArm?.()
      setArmedFor(id)
      return arm()
    }
    disarm()
    act()
  }
  return { armed: armed && (needs || armedFor === id), press, disarm }
}

// What Enter does on a row that waits.
export type DeskOffer = {
  label: string
  press?: string // starts the label of the button it arms
  field?: string // what it focuses instead
  ask?: string // the question the menu shows, in the record's ask book
  sole?: boolean // the record has this one question, so any answer is its answer
}

// Who asks a row's question, and when.
export type DeskAsker = { from: string; at?: number }

// `main`, then `labels`: what Enter runs in a record with no question, the first it has. `stops`, commands or labels, go
// last in the menus. `halts`, commands or labels: the first the record has is what `x` stops. `into` names in the footer
// the rows of a record Enter only steps into.
export type DeskCmds = { main: string[]; labels: string[]; stops: string[]; halts?: string[]; into?: string }

const isAct = (it: MenuItem, id: string) => it.cmd === id || it.label === id

// The record's or a row's Stop as `x` runs it, on the second press.
function haltOf(items: (DeskAct | false)[], halts: string[] = []): DeskAct | undefined {
  const on = items.filter(it => !!it && !it.disabled)
  const it = halts.map(id => on.find(x => x && isAct(x, id))).find(Boolean)
  return it ? { ...it, letter: 'x', confirm: it.confirm ?? it.outward ?? it.label + '?' } : undefined
}

// The items with the halting one under its letter.
const withHalt = (items: (DeskAct | false)[], halts?: string[]) => {
  const halt = haltOf(items, halts)
  return items.map(it => (halt && it && it.label === halt.label && it.cmd === halt.cmd ? halt : it))
}

const mainOf = (acts: MenuItem[], { main, labels }: DeskCmds): MenuItem | undefined =>
  main.map(c => acts.find(a => a.cmd === c && !a.disabled)).find(Boolean) ??
  acts.find(a => labels.includes(a.label) && !a.disabled)

// Why the act Enter would run is off, on a row that has no other.
const mainOff = (acts: MenuItem[], { main, labels }: DeskCmds) =>
  acts.find(a => a.disabled && ((!!a.cmd && main.includes(a.cmd)) || labels.includes(a.label)))?.disabled

const stopsLast = (items: (DeskAct | false)[], { stops }: DeskCmds) => {
  const isStop = (it: DeskAct | false) => !!it && ((!!it.cmd && stops.includes(it.cmd)) || stops.includes(it.label))
  const isHalt = (it: DeskAct | false) => !!it && it.letter === 'x' && isStop(it)
  return [...items.filter(it => !isStop(it)), ...items.filter(it => isStop(it) && !isHalt(it)), ...items.filter(isHalt)]
}

const TAB_KEYS: Record<RecordTab, string> = { now: 'w', activity: 'v', diff: 'd' }

// The picked record's frame: its ref and title in the border, its tabs on the right when it has them. `fill` takes the
// whole height, else as much as its content needs.
export function DeskRecord({
  item,
  hot,
  tab,
  onTab,
  fill,
  paper,
  children,
}: {
  item: DeskItem
  hot: boolean
  tab?: RecordTab
  onTab?: (t: RecordTab) => void
  fill?: boolean
  paper?: boolean
  children: ReactNode
}) {
  return (
    <DeskPane
      block="record"
      paper={paper}
      title={
        <>
          <span className="text-accent">{item.ref}</span> {item.title}
        </>
      }
      on={hot}
      right={
        onTab && (
          <DeskTabs
            label="Record"
            tabs={TABS.map(id => ({ id, label: id, keys: TAB_KEYS[id] }))}
            value={tab ?? 'now'}
            onPick={id => onTab(TABS.find(x => x === id) ?? 'now')}
          />
        )
      }
      className={clsx(
        'min-h-0 [@container_detail_(max-height:24rem)]:min-h-40',
        onTab && 'pt-5! [clip-path:inset(-0.75rem_0_0)]',
        fill ? 'flex-1' : 'flex-initial',
      )}
    >
      {children}
    </DeskPane>
  )
}

// The record's questions: their outward buttons ask for a second press, and `onAnswer` hears each press and ⌘↵.
export function DeskAskBox({ onAnswer, children }: { onAnswer: () => void; children: ReactNode }) {
  return (
    <OutwardConfirm.Provider value>
      <div
        data-desk-ask
        role="presentation"
        onClickCapture={e => {
          if (e.target instanceof Element && e.target.closest('button')) onAnswer()
        }}
        onKeyDownCapture={e => {
          if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) onAnswer()
        }}
        className="flex-none px-3 empty:hidden"
      >
        {children}
      </div>
    </OutwardConfirm.Provider>
  )
}

// The question as the menu opened with it, of the row `key`; `fresh`: an answer to another one opened it.
type Asked = DeskAsker & { id: string; key: string; title: string; live: LiveAsk; fresh?: boolean }

// An answer's letter is its place, as its label may hold no Latin one; `w` is the own words', `y` the walk's.
const CHOICE_LETTERS = 'abcdefghijklmnopqrstuvxz'

// Which answers the card's draft goes with.
function draftNote({ draft, choices: all }: LiveAsk): string {
  const choices = all.filter(c => !c.leads)
  const takers = choices.filter(c => !c.off && !c.textless)
  if (takers.length === choices.length) return `Your draft goes along: ${draft}`
  if (!takers.length) return `Your draft stays in the card: ${draft}`
  return `Your draft goes along with ${takers.map(c => c.label).join(', ')} only: ${draft}`
}

function QuestionMenu({
  asked: { title, from, at, live, fresh },
  near,
  onChoose,
  onWrite,
  onClose,
  onBlocked,
  onEnter,
}: {
  asked: Asked
  near?: DOMRect
  onChoose: (c: AskChoice) => void
  onWrite: () => void
  onClose: () => void
  onBlocked: (why: string) => void
  onEnter: (now?: DeskEnter) => void
}) {
  const answers = live.choices.filter(c => !c.leads)
  const letters = [...CHOICE_LETTERS].filter(l => !live.choices.some(c => c.leads === l))
  return (
    <DeskMenu
      title={title}
      fresh={fresh}
      meta={
        <Meta
          items={[
            from,
            <ToneText key="asks" tone="you">
              asks you
            </ToneText>,
            at && <Age key="at" epoch={at} />,
          ]}
        />
      }
      near={near}
      body={
        <>
          <Md breaks className="break-words">
            {live.question}
          </Md>
          {live.draft && <p className="pt-2 text-12 break-words whitespace-pre-wrap text-mute">{draftNote(live)}</p>}
        </>
      }
      items={[
        ...live.choices.map((c): DeskAct => ({
          label: c.label,
          letter: c.leads ?? letters[answers.indexOf(c)],
          first: c.first,
          confirm: c.confirm,
          tone: c.tone,
          safe: c.safe,
          disabled: c.off,
          loading: c.loading,
          sends: !c.write && !c.leads,
          onSelect: () => onChoose(c),
        })),
        !live.wordless && { label: 'Answer in your own words…', letter: 'w', tone: 'idle', onSelect: onWrite },
      ]}
      onClose={onClose}
      onBlocked={onBlocked}
      onEnter={onEnter}
    />
  )
}

// What the key acts on: `at`, else the drawn button `label` names, else the picked record and its row.
type ArmedKey = { key: string; label?: string; tone?: Tone; at?: () => HTMLElement | undefined }

// The drawn button of the act `label` names; one in a row is the row's own.
const namedButton = (box: HTMLElement, label?: string) =>
  visible('button:not(:disabled, [aria-disabled="true"])', box).find(
    el => !!label && !recordRowOf(el) && [wordsOf(el), el.title, el.getAttribute('aria-label')].includes(label),
  )

// The drawn button that shows `x` as its key.
export const haltButton = (box: HTMLElement) =>
  visible('button [data-cap]', box)
    .find(cap => cap.textContent === 'x')
    ?.closest('button') ?? undefined

// The page's health: a row over the list that `h` or a click opens in the record's place.
export type DeskHealth = {
  standing: number
  off?: string // the first figure worse than usual
  body: ReactNode
}

function HealthRow({ health, on, onOpen }: { health: DeskHealth; on: boolean; onOpen: () => void }) {
  return (
    <button
      type="button"
      aria-pressed={on}
      onClick={onOpen}
      className={clsx(
        'flex flex-none cursor-pointer items-center gap-2 rounded-lg border px-3 py-1.5 text-left',
        on ? 'border-accent/60 bg-accent/10' : 'border-line hover:bg-hover',
      )}
    >
      {recordKey('h')}
      <span className="flex-none font-medium">Health</span>
      <span className="flex-none text-mute">{health.standing} standing</span>
      <span className={clsx('ml-auto min-w-0 truncate text-12', health.off ? 't-fail tone' : 'text-faint')}>
        {health.off ?? 'last 7 days'}
      </span>
    </button>
  )
}

type DeskShellProps<R extends DeskItem, V extends string> = {
  desk: Desk<R, V>
  health?: DeskHealth
  wide?: { title: string; href: string; fold: () => void } // the record is widened over the list, a strip with `title`
  widens?: 'issues' | 'tasks' | 'reviews' // the page of an item desk, whose `o` widens the picked record
  keys: boolean // off keeps the UI kit's desks silent
  q: string
  setQ: (q: string) => void
  views: Record<V, DeskViewRows<R>>
  modes?: Partial<Record<V, DeskTab['modes']>>
  modesRight?: ReactNode // on the line of the view's modes
  tabsRight?: ReactNode
  list: ReactNode
  grid?: boolean // the list's rows stand in two dimensions, so an arrow goes to the nearest on its side
  detail: ReactNode
  tabbed: boolean // the record has the tabs
  stepsFiles?: boolean // the diff tab's files take `,` and `.`
  feeds: boolean // the record has an activity feed
  acts: MenuItem[]
  cmds: DeskCmds
  deeper?: { label: string; run: () => void } // the picked row leads into columns: what Enter opens
  offer?: DeskOffer
  asker: (item: R, ask: string) => DeskAsker
  terminal?: () => void
  ownKeys: DeskKey[]
  ownHints: (DeskHint | false)[]
  armedKey?: ArmedKey // the page's own key that waits for its second press
  extras: (DeskAct | false)[] // after the row's actions, in its menu and the commands
  commands: (DeskAct | false)[]
  links: (DeskAct | false)[]
  landOf: (anchor: string) => DeskLanding<V> | undefined
  filterId: string
  onLeave?: () => void // where Esc goes from the list, else to its frame
  onFind?: () => boolean // `/` with the focus in the record; false opens the desk's find
  rowHints?: (row: HTMLElement) => (DeskHint | false)[] // while the focus stands on a record row
  banter?: { page: 'issues' | 'tasks' | 'reviews'; body: ReactNode } // drawn at `<page>/banter`
}

// Kinds whose `of` may repeat the id of what waits.
const NO_STOP = new Set(['run', 'pull'])

// The row a step landed on, until it is shown and its question is open.
type Landing = { key: string; ask?: string; auto?: boolean; back?: boolean; shown?: boolean }

// Where the focus is in the record: in a row, on a control Enter presses itself or a checkbox it turns, or on the button
// of the main action.
type Spot = { row?: HTMLElement; presses?: boolean; toggles?: boolean; main?: HTMLElement }

// What Enter does on the focused row: `label` for the footer, none for the row's menu; `act` runs through the row's arm.
type RowPlan = {
  label?: string
  confirm?: string
  armed?: boolean
  tone?: Tone
  arms?: Tone // of `act` once armed
  off?: string
  start?: StartScope
}
type RowEnter = RowPlan & { act?: MenuItem; run?: () => void }

const factsOf = ({ ask, label, acts }: RecordRow) =>
  JSON.stringify([ask, label, acts?.map(a => [a.label, a.cmd, a.args, a.disabled, a.confirm])])

const NO_FACTS: RecordRow = {}

// The record row `x` acts on and what it runs there.
type RowHalt = { row: HTMLElement; act: DeskAct }

const idOf = (it?: MenuItem) => it && JSON.stringify([it.label, it.cmd, it.args, it.confirm])

const ROW_FIELD = 'textarea:not([readonly]), input:not([readonly], [type="hidden"], [type="file"])'

type RowMenu = { title: string; items: (DeskAct | false)[] }

// The one desk of a Bridge page: its frame, view tabs, keys with their hints, menus, question and landing.
export function DeskShell<R extends DeskItem, V extends string>({
  desk,
  health,
  wide,
  widens,
  keys,
  q,
  setQ,
  views,
  modes,
  modesRight,
  tabsRight,
  list,
  grid,
  detail,
  tabbed,
  stepsFiles,
  feeds,
  acts,
  cmds,
  deeper: path,
  offer,
  asker,
  terminal,
  ownKeys,
  ownHints,
  armedKey,
  extras,
  commands,
  links,
  landOf,
  filterId,
  onLeave,
  onFind,
  rowHints,
  banter,
}: DeskShellProps<R, V>) {
  const { cur, hot, tab, setTab, setSay, setSide, answered, answer, open, setOpen, near } = desk
  const { step, turn, show, toList, toDetail } = desk
  const [folded, setFolded] = useDeskKept('', HERO_FOLD, false, keys)
  const [limits, setLimits] = useState<Record<string, number>>({})
  const setLimit = (pane: string, n: number) => setLimits(was => ({ ...was, [pane]: n }))
  const clickMore = () => rowOf(MORE + desk.more)?.click()
  useLayoutEffect(() => {
    if (desk.more !== undefined && !rowOf(MORE + desk.more)) desk.leaveMore()
  })
  const short = useShortWindow()
  const [added, setAdded] = useState(0) // counts the questions that joined the book
  const [book] = useState(() => newAskBook(() => setAdded(n => n + 1)))
  const [asked, setAsked] = useState<Asked>()
  const [menuRow, setMenuRow] = useState<HTMLElement>() // the record row the row or question menu opened from
  useLayoutEffect(() => {
    if (!menuRow || (open !== 'row' && open !== 'ask')) return
    menuRow.setAttribute('data-menu-open', '')
    return () => menuRow.removeAttribute('data-menu-open')
  }, [menuRow, open])
  const [menuEnter, setMenuEnter] = useState<DeskEnter>() // of the question menu
  const [finding, setFinding] = useState(false)
  const [origin] = useState(newFindOrigin)
  useEffect(() => origin.watch(), [origin])
  const openFind = () => {
    if (finding) return document.getElementById(filterId)?.focus()
    origin.take()
    setFinding(true)
  }
  const closeFind = () => {
    setFinding(false)
    origin.giveBack(desk.toList)
  }
  const anchor = useAnchor()
  const context = useContext(WalkContext)
  const walk = keys ? context : null
  const openKeys = useContext(KeyListContext)

  // Health stays open while the view, the pick and the tab under it do.
  const under = `${desk.view}:${cur?.key}:${tab}`
  const [openedOver, setOpenedOver] = useState<string>()
  const closeHealth = () => setOpenedOver(undefined)
  // Dropped, not only hidden: the same view, pick and tab again keep it shut.
  if (openedOver !== undefined && openedOver !== under) closeHealth()
  const healthOn = !!health && openedOver === under

  // The leader's Banter stands in the record's column at its own address.
  const route = useRoute()
  const banterOn = keys && !!banter && route.length === 2 && route[0] === banter.page && route[1] === 'banter'
  const shutBanter = () => {
    if (banterOn) replaceRoute(banter.page)
  }
  // The record stays widened until another pick or other find text.
  const [widened, setWidened] = useState<{ key: string; q: string }>()
  if (widened && (banterOn || widened.key !== cur?.key || widened.q !== q)) setWidened(undefined)
  const ownWide = !!widens && !banterOn && !!widened && widened.key === cur?.key && widened.q === q
  const [folds, setFolds] = useState(0)
  const foldOwn = () => {
    setWidened(undefined)
    setFolds(n => n + 1)
  }
  // Once the list is drawn again.
  const focusFolded = useEffectEvent(() => {
    if (folds) toList()
  })
  useLayoutEffect(() => focusFolded(), [folds])
  const strip = widens && ownWide ? { title: desk.view, href: href(widens), fold: foldOwn } : wide
  // An action that needs the record runs once the column is gone and the record shows.
  const [covered] = useState(() => new Set<() => void>())
  const onRecord = (act: () => void) => {
    if (!banterOn) return act()
    covered.add(act)
    shutBanter()
  }
  const uncover = useEffectEvent(() => {
    for (const act of covered) requestAnimationFrame(act)
    covered.clear()
  })
  useEffect(() => {
    if (!banterOn) uncover()
  }, [banterOn])
  const columnOf = () => detailOf()?.querySelector('[data-banter]')
  const [inField, setInField] = useState(false)
  const toBanter = () => {
    setSide('detail')
    columnOf()?.querySelector('textarea')?.focus({ preventScroll: true })
  }

  // A record without tabs ignores the remembered one and keeps it for the next with them; a feed alone stays open.
  const drawn: RecordTab = tabbed || (feeds && tab === 'activity') ? tab : 'now'
  const pastNow = tabbed && drawn !== 'now' // the questions and the main action's row are out of sight
  const main = mainOf(acts, cmds)
  const can = useAvailable(main?.start)
  const mainArm = useDeskArm(desk, `${cur?.key}:${main?.label}`, main?.confirm)

  const perform = (it: MenuItem) => {
    if (it.onSelect) it.onSelect()
    else if (it.href) window.open(it.href, it.href.startsWith('#') ? '_self' : '_blank', 'noopener')
    else if (it.cmd)
      void run(it.cmd, it.args).then(ok =>
        setSay({ text: ok ? it.label + ' sent' : it.label + ' failed', tone: ok ? 'done' : 'fail' }),
      )
  }
  // The UI kit's desks draw no answers.
  const refuse = (why: string, tone: Tone) => (keys ? unavailable(why, tone) : setSay({ text: why, tone }))
  const blocked = (why: string) => refuse(why, 'fail')
  const runMain = () => {
    if (!main) {
      const why = mainOff(acts, cmds)
      return why ? blocked(why) : toDetail()
    }
    if (main.cmd && !can.ok) return blocked(can.reason ?? '')
    mainArm.press(() => {
      answer()
      walk?.press()
      perform(main)
    })
  }
  // False when the question stays in the card.
  const openAsk = (
    item: R,
    id: string,
    { sole, fresh, row }: { sole?: boolean; fresh?: boolean; row?: HTMLElement },
  ) => {
    const live = book.get(id)
    const sent = answered?.key === item.key && (sole || answered.ask === id)
    const stop = live?.blocked ?? (!live && sent ? 'Answer sent' : undefined)
    if (stop) refuse(stop, 'idle')
    else if (live) {
      setAsked({ id, key: item.key, title: `${item.ref} ${item.title}`, live, fresh, ...asker(item, id) })
      desk.setNear(row ? rectIn(row) : rectOf(item.key))
      if (!fresh) setSay(undefined)
      setMenuEnter(undefined)
      setMenuRow(row)
      setOpen('ask')
    }
    return !!stop || !!live
  }
  // A menu opened before its data arrived takes the question anew once it has; any other stays as it opened.
  useEffect(() => {
    if (open !== 'ask' || !asked?.live.choices.some(c => c.loading)) return
    const frame = requestAnimationFrame(() => {
      const live = book.get(asked.id)
      if (live?.ask === asked.live.ask && !live.choices.some(c => c.loading)) setAsked({ ...asked, live })
    })
    return () => cancelAnimationFrame(frame)
  })
  // The question the menu shows, as it stands now; one that has gone is said in the footer.
  const stillAsked = () => {
    const live = asked && asked.key === cur?.key ? book.get(asked.id) : undefined
    if (live && live.ask === asked?.live.ask) return live
    refuse('The question has gone', 'idle')
  }
  // After the closing menu has given the focus back to the row.
  const writeOwn = () => {
    const live = stillAsked()
    if (!live) return
    setSide('detail')
    requestAnimationFrame(() => live.write())
  }
  const choose = (choice: AskChoice) => {
    const live = stillAsked()
    const now = live?.choices.find(c => c.key === choice.key)
    if (!live) return
    if (!now) return refuse('That answer has gone', 'idle')
    if (live.blocked) return refuse(live.blocked, 'idle')
    if (now.off) return blocked(now.off)
    if (now.write) return writeOwn()
    if (!now.leads) answer(asked?.id)
    now.press()
  }
  // The offer's block in the record and the button it presses. Only the offered ask's own block: another part's button
  // never stands in for its own.
  const offerIn = (detail: HTMLElement | null, { press, ask }: DeskOffer) => {
    const all = detail?.querySelector('[data-desk-ask]')
    const box = ask ? all?.querySelector(`[data-ask="${ask}"]`) : all
    const offers = [...(box?.querySelectorAll<HTMLElement>('[data-main-act]:not([aria-disabled="true"])') ?? [])]
    return { box, act: press ? offers.find(x => x.textContent.trim().startsWith(press)) : undefined }
  }
  const enter = (row?: HTMLElement) => {
    if (!cur) return false
    if (!offer) return runMain()
    if (tabbed && tab !== 'now') return setTab('now')
    const { ask, sole, field: wanted = 'textarea, input' } = offer
    const { box, act } = offerIn(detailOf(), offer)
    if (act) {
      if (hot) focusRow(cur.key)
      act.click()
      requestAnimationFrame(() => act.scrollIntoView?.({ block: 'nearest' }))
      return
    }
    if (ask && openAsk(cur, ask, { sole, row })) return
    const field = box?.querySelector<HTMLElement>(wanted) ?? box?.querySelector<HTMLElement>(FOCUSABLE)
    if (!field) return ask ? toDetail() : runMain()
    setSide('detail')
    field.focus()
  }

  // The record's rows: what each one's component says of it, where the focus is and what Enter does there.
  const [facts] = useState(() => new WeakMap<HTMLElement, RecordRow>())
  const [, setTurned] = useState(0) // draws anew when the focused row changes
  const [rowsApi] = useState((): RecordRowsApi => ({
    set: (el, row) => {
      const was = facts.get(el)
      facts.set(el, row)
      if (focusedRow() === el && (!was || factsOf(was) !== factsOf(row))) setTurned(n => n + 1)
    },
    turn: () => setTurned(n => n + 1),
  }))
  // The open form the focus is in, as the footer names it.
  const [level, setLevel] = useState<LevelHint>()
  const relevel = () => {
    const at = document.activeElement
    const hint = at ? deskLevelOf(at)?.hint() : undefined
    const next = at && hint ? { at, ...hint } : undefined
    if (next?.at !== level?.at || next?.esc !== level?.esc || next?.up !== level?.up) setLevel(next)
  }
  const [spot, setSpot] = useState<Spot>({})
  const [plan, setPlan] = useState<RowPlan>()
  const [rowMenu, setRowMenu] = useState<RowMenu>()
  const openRow = (row: HTMLElement) => {
    const { acts: typed = [], label, enter: own } = facts.get(row) ?? NO_FACTS
    const { name, acts: drawn } = rowActsOf(row)
    const first = mainOf(typed, cmds)
    const link = row.querySelector<HTMLElement>('[data-list-row]')
    const all = uniqueItems([
      own && label && { label, onSelect: own },
      first,
      !!link && { label: label ?? 'Open', onSelect: () => link.click() },
      ...typed,
      ...drawn,
    ])
    if (!all.length) return refuse('No actions here', 'idle')
    desk.setNear(rectIn(row))
    setRowMenu({ title: name, items: withHalt(all, cmds.halts) })
    setMenuRow(row)
    setOpen('row')
  }
  const enterOf = (row: HTMLElement): RowEnter => {
    const { ask, acts: typed = [], enter: own, label } = facts.get(row) ?? NO_FACTS
    if (own) return { label, tone: 'accent', run: own }
    const buttons = [...row.querySelectorAll<HTMLElement>('[data-main-act]')].filter(
      el => !el.closest('[data-row-acts]') && recordRowOf(el) === row,
    )
    const on = buttons.filter(el => el.getAttribute('aria-disabled') !== 'true')
    const armed = on.find(el => el.dataset.armed)
    if (armed) return { label: armed.title, armed: true, tone: armedToneOf(armed), run: () => armed.click() }
    if (ask && offer?.ask === ask) return { label: offer.label, tone: 'you', run: () => void enter(row) }
    const live = ask ? book.get(ask) : undefined
    if (ask && cur && live)
      return { label: live.blocked ? undefined : 'Answer', tone: 'you', run: () => void openAsk(cur, ask, { row }) }
    const act = mainOf(typed, cmds)
    if (act) {
      const arms = armedTone(act.tone, act.safe)
      return { label: act.label, confirm: act.confirm ?? act.outward, tone: 'accent', arms, start: act.start, act }
    }
    const why = mainOff(typed, cmds)
    if (why) return { off: why }
    const button = on.at(0)
    if (button) return { label: wordsOf(button) || button.title, tone: 'you', run: () => button.click() }
    if (buttons.length) return { off: whyOff(buttons[0]) }
    const link = row.querySelector<HTMLElement>('[data-list-row]')
    if (link) return { label: label ?? 'open', tone: 'accent', run: () => link.click() }
    const field = row.querySelector<HTMLElement>(ROW_FIELD)
    if (field) return { label: label ?? 'write', tone: 'accent', run: () => field.focus() }
    const answered = ask && mainOff(acts, cmds)
    return answered ? { off: answered } : { run: () => openRow(row) }
  }
  const planOf = (row?: HTMLElement): RowPlan => {
    if (!row?.isConnected) return {}
    const { label, confirm, armed, tone, arms, off, start } = enterOf(row)
    return { label, confirm, armed, tone, arms, off, start }
  }
  const replan = (row?: HTMLElement) => {
    const next = planOf(row)
    if (JSON.stringify(next) !== JSON.stringify(plan ?? {})) setPlan(next)
  }
  const [rowHalt, setRowHalt] = useState<RowHalt>()
  // The focused row's halting act, else that of the row the open level names.
  const haltIn = (): RowHalt | undefined => {
    const at = document.activeElement
    for (const row of [recordRowOf(at), deskLevelOf(at)?.row?.()]) {
      const act = row && haltOf(facts.get(row)?.acts ?? [], cmds.halts)
      if (act) return { row, act }
    }
  }
  const rehalt = () => {
    const next = haltIn()
    if (next?.row !== rowHalt?.row || idOf(next?.act) !== idOf(rowHalt?.act)) setRowHalt(next)
  }
  const onDetail = () => {
    setSide('detail')
    const active = document.activeElement
    setInField(typingIn(active))
    const row = recordRowOf(active)
    const act = active instanceof HTMLElement && active.matches(DESK_MAIN) ? active : undefined
    if (row !== spot.row || act !== spot.main) desk.setArmedFor('')
    setSpot({
      row,
      presses: active !== row && !act && !!active?.matches('button, a[href], summary'),
      toggles: !!active?.matches(TOGGLE),
      main: act,
    })
    replan(row)
    relevel()
    rehalt()
  }
  const rowCan = useAvailable(plan?.start)
  const rowArm = useDeskArm(desk, `row:${plan?.label}:${plan?.confirm}`, plan?.confirm)
  const enterRow = (row: HTMLElement) => {
    const { act, run: go, off, confirm } = enterOf(row)
    if (off) return blocked(off)
    if (!act) return go?.()
    if (act.cmd && !rowCan.ok) return blocked(rowCan.reason ?? '')
    // A text the footer has not shown yet is no first press.
    if (confirm !== plan?.confirm) return setTurned(n => n + 1)
    rowArm.press(() => {
      if (!tabbed) {
        answer()
        walk?.press()
      }
      perform(act)
    })
  }
  const row = hot ? undefined : spot.row
  const mainButton = !hot && spot.main?.isConnected ? spot.main : undefined
  const watched = row ?? mainButton
  const follow = useEffectEvent(() => {
    replan(row)
    relevel()
    rehalt()
  })
  useEffect(() => {
    const frame = requestAnimationFrame(() => follow())
    return () => cancelAnimationFrame(frame)
  })
  useEffect(() => {
    if (!watched) return
    const watch = new MutationObserver(() => setTurned(n => n + 1))
    watch.observe(watched, {
      childList: true,
      subtree: true,
      characterData: true,
      attributeFilter: ['data-armed', 'aria-disabled'],
    })
    return () => watch.disconnect()
  }, [watched])
  const here = () => (hot ? undefined : focusedRow())
  // The drawn button of the main action; one in a row is the row's own.
  const mainButtonIn = (box: HTMLElement): HTMLElement | undefined => {
    if (drawn === 'diff') return undefined
    if (offer) return pastNow ? undefined : offerIn(box, offer).act
    // A link to where the main action goes is its drawn control too.
    const link = main?.href && visible('a[data-desk-into]', box).find(el => el.getAttribute('href') === main.href)
    return link || namedButton(box, main?.label)
  }
  // The row that asks or runs the main action, or the control the offer names.
  const mainRowIn = (box: HTMLElement): HTMLElement | undefined => {
    if (offer) {
      const at = offerIn(box, offer).box
      if (offer.ask) return recordRowOf(at ?? null)
      const field = offer.field && !offer.press ? at?.querySelector<HTMLElement>(offer.field) : undefined
      return field && !typingIn(field) ? field : undefined
    }
    if (!main) return visible('[data-record-row][data-ask]', box).at(0)
    const id = ({ label, cmd, args }: MenuItem) => JSON.stringify([label, cmd, args])
    return visible('[data-record-row]', box).find(el => {
      const act = recordRowOf(el) === el ? enterOf(el).act : undefined
      return !!act && id(act) === id(main)
    })
  }
  // Without a drawn one the record's box takes the focus, and Enter there runs the main action.
  const toMain = () =>
    toDetail(box => {
      for (const el of box.querySelectorAll(DESK_MAIN)) el.removeAttribute('data-desk-main')
      const button = mainButtonIn(box)
      button?.setAttribute('data-desk-main', '')
      if (button) return button
      const idle = !offer && !main && !mainOff(acts, cmds)
      return (
        (pastNow || idle ? undefined : mainRowIn(box)) ??
        visible('[data-desk-into]', box).at(0) ??
        (idle || (!tabbed && drawn !== 'now') ? firstStop(box) : undefined)
      )
    })
  const onEnter = () => {
    // Its links take Enter themselves; nothing acts on the hidden record.
    if (healthOn) return false
    const focused = document.activeElement
    if (focused instanceof HTMLElement && focused.dataset.deskRow?.startsWith(MORE)) return focused.click()
    if (desk.more !== undefined) return clickMore()
    // Its own controls take Enter; the hidden record's action never runs.
    if (banterOn) return columnOf()?.contains(focused) ? false : toBanter()
    if (!cur) return false
    if (hot) return path ? path.run() : toMain()
    const box = detailOf()
    if (!box?.contains(focused)) return toMain()
    // The button may have become another action's.
    if (focused?.matches(DESK_MAIN)) return mainButtonIn(box) === focused ? enter() : toMain()
    const at = here()
    return at ? enterRow(at) : enter()
  }
  const toggleWide = () => {
    if (ownWide) return foldOwn()
    if (!cur) return noAction()
    setWidened({ key: cur.key, q })
    if (hot) toMain()
  }
  const listMenu = () => {
    if (!cur) return false
    if (!rowItems.some(Boolean)) return refuse('No actions here', 'idle')
    desk.picking.onMenu(cur.key)
  }
  const onSpace = () => {
    if (healthOn || (banterOn && !hot)) return false
    const at = here()
    return at ? openRow(at) : listMenu()
  }
  const pickedKey = () => (desk.more === undefined ? cur?.key : MORE + desk.more)
  // A pick that moved to another row takes along the focus its old record held, so Enter never runs the new one's action.
  const follows = useEffectEvent(() => {
    const active = document.activeElement
    if (keys && !hot && (active === document.body || active === detailOf() || active?.matches(DESK_MAIN))) toList()
  })
  useEffect(() => follows(), [cur?.key])

  const onRow = hot ? undefined : rowHalt
  const halt = onRow?.act ?? haltOf([...acts, ...extras], cmds.halts)
  const haltArm = useDeskArm(desk, `${cur?.key}:halt:${onRow ? idOf(onRow.act) : halt?.confirm}`, halt?.confirm)
  const runHalt = () => {
    if (!halt) return refuse('Nothing to stop', 'idle')
    haltArm.press(
      () => perform(halt),
      () => setSay(undefined),
    )
  }

  const toTerminal = () => (terminal ? terminal() : refuse('No terminal runs for it', 'idle'))
  // A key waits for its second press; `armedFor` outlives the wait, and the armed fixture shows one without it.
  const waiting = !!desk.armedFor && (mainArm.armed || rowArm.armed || haltArm.armed || !!armedKey)
  // The elements a waiting key acts on, with the tone of each.
  const waits = (): [HTMLElement[], Tone] => {
    const box = detailOf()
    const picked = [box?.querySelector<HTMLElement>('[data-page-block="record"]'), rowOf(pickedKey() ?? '')]
    const at = (el: HTMLElement | undefined, tone: Tone): [HTMLElement[], Tone] => [
      (el ? [el] : picked).filter(x => !!x),
      tone,
    ]
    if (!box) return [[], 'fail']
    if (haltArm.armed && onRow) return at(haltButton(onRow.row) ?? onRow.row, 'fail')
    if (haltArm.armed) return at(haltButton(box) ?? namedButton(box, halt?.label), 'fail')
    if (mainArm.armed) return at(mainButtonIn(box) ?? mainRowIn(box), armedTone(main?.tone, main?.safe))
    const act = rowArm.armed && spot.row ? enterOf(spot.row).act : undefined
    if (rowArm.armed) return at(spot.row, armedTone(act?.tone, act?.safe))
    const own = armedKey?.at?.() ?? namedButton(box, armedKey?.label)
    // A drawn armed control already shows the wait.
    if (!own && box.querySelector('[data-armed]')) return [[], 'fail']
    return at(own, armedKey?.tone ?? 'fail')
  }
  useLayoutEffect(() => {
    if (!waiting) return
    const [marked, tone] = waits()
    for (const el of marked) el.setAttribute('data-waits', tone)
    return () => marked.forEach(el => el.removeAttribute('data-waits'))
  })
  // A press elsewhere drops the wait; the footer's hints and the marked button are the key's own.
  const pressAway = useEffectEvent((e: PointerEvent) => {
    if (e.target instanceof Element && e.target.closest('[data-desk] footer, button[data-waits], [data-armed]')) return
    desk.setArmedFor('')
  })
  useEffect(() => {
    if (!waiting) return
    const away = (e: PointerEvent) => pressAway(e)
    document.addEventListener('pointerdown', away)
    return () => document.removeEventListener('pointerdown', away)
  }, [waiting])
  const back = (from: Element | null = document.activeElement) => {
    const took = disarmDrawn()
    if (waiting) return desk.setArmedFor('')
    if (took) return
    if (healthOn) {
      closeHealth()
      setSide('list')
      return pickedKey() ? toList() : frameBlock('list')
    }
    const form = deskLevelOf(from)
    if (form) return form.escape()
    if (banterOn) return hot ? shutBanter() : toList()
    if (strip) return strip.fold()
    if (!hot) return toList()
    if (drawn !== 'now') return setTab('now')
    if (q) return setQ('')
    return onLeave ? onLeave() : frameBlock('list')
  }
  const onSlash = () => {
    const inRecord = !hot && !!detailOf()?.contains(document.activeElement)
    if (!inRecord || !onFind?.()) openFind()
  }
  const toggleFold = () => {
    if (short) return noAction()
    keepFrame(() => setFolded(!folded))
  }
  const within = (go: (box: HTMLElement) => boolean) => {
    const box = detailOf()
    const back = elsewhere(focusedBlock())
    if (!box || !go(box)) edge(document.activeElement)
    else if (back) desk.flash()
  }
  const move = (d: 1 | -1) => (hot ? step(d) : within(box => stepDesk(box, d)))
  const arrow = (code: string) => {
    if (!hot && code === 'ArrowUp' && deskLevelOf(document.activeElement)?.up()) return
    const at = hot && grid ? rowOf(pickedKey() ?? '') : undefined
    if (!hot) within(box => pickDesk(box, code))
    else if (at) {
      const rows = listRows()
      const to = nearest(at, rows, code, { beyond: true })
      if (to) step(rows.indexOf(to) - rows.indexOf(at))
      else edge(at)
    } else if (code === 'ArrowUp' || code === 'ArrowDown') step(code === 'ArrowDown' ? 1 : -1)
    else edge(rowOf(pickedKey() ?? ''))
  }
  // To the first row of the drawn group beside the picked one's; the first group stands for the one above it.
  const openHidden = () => {
    const more = document.querySelector<HTMLElement>('[data-desk] [data-more-views]')
    if (!more) return false
    more.click()
  }
  const jump = (d: 1 | -1) => {
    const rows = listRows()
    const groups = [...new Set(rows.map(r => r.closest('section')))]
    const stop = pickedKey()
    const row = stop ? rowOf(stop) : undefined
    const at = groups.indexOf(row?.closest('section') ?? null)
    const to =
      at < 0 ? undefined : rows.find(r => r.closest('section') === groups[Math.max(0, at + d)])?.dataset.deskRow
    if (!to || to === stop) edge(row)
    if (to) desk.jumpTo(to)
  }
  // The focus a tab took away with it goes to the record's first stop.
  const toTab = (to: RecordTab) => {
    setTab(to)
    if (hot) return
    requestAnimationFrame(() => {
      const active = document.activeElement
      if (!active || active === document.body || !(active.checkVisibility?.() ?? true)) toDetail()
    })
  }
  const flip = () => {
    if (!feeds) return refuse('No activity for it', 'idle')
    toTab(tab === 'activity' ? 'now' : 'activity')
  }
  const flipDiff = () => toTab(tab === 'diff' ? 'now' : 'diff')
  const onFiles = !!stepsFiles && drawn === 'diff'
  const toFile = (d: 1 | -1) => {
    const box = detailOf()
    const back = elsewhere(focusedBlock())
    if (!box || !stepFile(box, d)) edge(document.activeElement)
    else if (back) desk.flash()
  }

  const nextMode = () => {
    const of = modes?.[desk.view]
    if (!of) return noAction()
    const at = of.items.findIndex(m => m.id === of.value)
    of.onPick(of.items[(at + 1) % of.items.length].id)
    desk.flash()
  }
  // The page's own `e` runs first; false hands the key to the view's modes.
  const onMode = () => {
    closeHealth()
    const own = ownKeys.find(k => k.code === 'KeyE' && !k.shift)
    if (!own || own.run() === false) nextMode()
  }

  const deskKeys: DeskKey[] = [
    ...['ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight'].map((code): DeskKey => ({ code, run: () => arrow(code) })),
    { code: 'KeyJ', run: () => move(1) },
    { code: 'KeyK', run: () => move(-1) },
    { code: 'KeyJ', shift: true, run: () => jump(1) },
    { code: 'KeyK', shift: true, run: () => jump(-1) },
    { code: 'Enter', run: onEnter },
    { code: 'Space', run: onSpace },
    { code: 'Escape', once: true, run: () => back() },
    { code: 'BracketLeft', run: () => turn(-1) },
    { code: 'BracketRight', run: () => turn(1) },
    { code: 'Equal', once: true, run: openHidden },
    { code: 'Equal', once: true, shift: true, run: openHidden },
    { code: 'KeyT', once: true, run: toTerminal },
    { code: 'KeyV', once: true, run: flip },
    ...(tabbed
      ? [
          { code: 'KeyW', once: true, run: () => (drawn === 'now' ? noAction() : toTab('now')) },
          { code: 'KeyD', once: true, run: flipDiff },
        ]
      : []),
    ...(onFiles
      ? [
          { code: 'Comma', run: () => toFile(-1) },
          { code: 'Period', run: () => toFile(1) },
        ]
      : []),
    ...(cmds.halts && !healthOn && !banterOn ? [{ code: 'KeyX', once: true, run: runHalt }] : []),
    ...(banter
      ? [
          {
            code: 'KeyB',
            once: true,
            run: () => {
              closeHealth()
              setWidened(undefined)
              toList()
              go(banter.page, 'banter')
            },
          },
        ]
      : []),
    { code: 'KeyZ', once: true, away: true, run: toggleFold },
    { code: 'Slash', once: true, run: onSlash },
    ...(widens && cur && !banterOn && !healthOn ? [{ code: 'KeyO', once: true, run: toggleWide }] : []),
    { code: 'Semicolon', once: true, run: () => setOpen('commands') },
    { code: 'Semicolon', once: true, shift: true, run: () => setOpen('commands') },
    // Before the page's keys: the first match alone runs.
    { code: 'KeyE', once: true, run: onMode },
    // A page's own key acts on the record, so it brings the record back.
    ...ownKeys.map(k => ({
      ...k,
      run: () => {
        closeHealth()
        const took = k.run()
        if (took !== false) shutBanter()
        return took
      },
    })),
  ]
  const crew = useHasCrew()
  useDeskKeys(deskKeys, keys)
  const openHealth = () => {
    shutBanter()
    setWidened(undefined)
    setOpenedOver(under)
    setSide('detail')
    // Once drawn.
    requestAnimationFrame(() => {
      const box = detailOf()
      if (box) focusIn(firstStop(box) ?? box)
    })
  }
  // Late, so a focused Next item keeps `h` for its Drop.
  useDeskKeys([{ code: 'KeyH', once: true, away: true, run: () => (health ? openHealth() : false) }], keys, true)
  const focused = useFocusedBlock()
  const echo = useKeyEcho()
  const away = elsewhere(focused)

  // Flashes the pane that has the keys as the desk opens and when they pass between the list and the record.
  useEffect(() => {
    if (!keys) return
    return litWhenDrawn(() => (elsewhere(focusedBlock()) ? null : markedPane()))
  }, [hot, keys])

  // The column goes with a view, a tab or a pick the user changes; one the board moves under it leaves it open.
  const held = useRef<{ view: V; tab: RecordTab; key?: string }>(undefined)
  const watchBanter = useEffectEvent(() => {
    const was = held.current
    const now = banterOn ? { view: desk.view, tab, key: pickedKey() } : undefined
    held.current = now
    if (!now) return
    // The column and Health share the record's place.
    if (!was) return closeHealth()
    if (was.view !== now.view || was.tab !== now.tab || (hot && was.key !== undefined && was.key !== now.key))
      shutBanter()
  })
  const pickNow = pickedKey()
  useLayoutEffect(() => watchBanter(), [banterOn, desk.view, tab, pickNow])

  // The Conversation lands an anchor of its own entries.
  const taken = banterOn && !!banterAnchor(anchor)
  const land = useEffectEvent(() => {
    if (!keys || !anchor || taken) return
    const to = landOf(anchor)
    if (!to) return
    if ('href' in to) return location.replace(to.href)
    if ('open' in to) return to.open()
    closeHealth()
    setWidened(undefined)
    desk.land(to)
    // A row anchor is not the flashed id, so the flash leaves it in the URL.
    dropAnchor(anchor)
    flashTo(to.flash)
    // In a frame after the flash's own: the picked row stays in sight.
    const { key } = to
    if (key) requestAnimationFrame(() => revealRow(key, 'still'))
  })
  // A row the board has not brought yet has no landing.
  const known = keys && !!anchor && !taken && !!landOf(anchor)
  useEffect(() => {
    const frame = requestAnimationFrame(() => land())
    return () => cancelAnimationFrame(frame)
  }, [anchor, known])

  const seat = walk?.seat
  const place = useEffectEvent((): DeskPlace => ({ view: desk.view, mode: desk.mode, key: cur?.key, tab, q }))
  const cancel = useEffectEvent(() => {
    if (waiting) {
      desk.setArmedFor('')
      return true
    }
    const form = deskLevelOf(document.activeElement)
    form?.escape()
    return !!form
  })
  const home = useEffectEvent(() => {
    shutBanter()
    setWidened(undefined)
    desk.home()
  })
  // A layout effect: its cleanup reads the page's scroll before the desk leaves it.
  useLayoutEffect(
    () =>
      seat?.(
        () => place(),
        () => cancel(),
        () => home(),
      ),
    [seat],
  )

  const landing = walk?.landing
  const done = useRef<number>(undefined)
  const landed = useRef<Landing>(undefined)
  const findStop = (of: string): { view: V; key: string; mode?: string } | undefined => {
    const isStop = (r: R) => r.of === of && !NO_STOP.has(r.kind)
    const own = desk.rows.find(isStop)
    if (own) return { view: desk.view, key: own.key }
    const all = desk.views.flatMap(view => {
      const { groups, mode, other } = views[view]
      return [{ groups, mode }, ...(other ? [other] : [])].flatMap(as =>
        as.groups.flatMap(g => g.rows.filter(isStop).map(r => ({ view, mode: as.mode, key: r.key, yours: r.yours }))),
      )
    })
    return all.find(r => r.yours) ?? all.at(0)
  }
  const arrive = useEffectEvent(() => {
    if (!landing || done.current === landing.seq) return
    setFinding(false)
    setOpen(undefined)
    closeHealth()
    shutBanter()
    setWidened(undefined)
    if ('back' in landing) {
      done.current = landing.seq
      landed.current = landing.back.key === undefined ? undefined : { key: landing.back.key, back: true }
      return desk.restore(landing.back)
    }
    // Comes again once the views are whole.
    if (q) return setQ('')
    done.current = landing.seq
    const at = findStop(landing.of)
    if (!at) {
      landed.current = undefined
      return setSay({ text: `No row for ${landing.of} here`, tone: 'fail' })
    }
    landed.current = { key: at.key, ask: landing.ask, auto: landing.auto }
    desk.landOn(at.view, at.key, at.mode)
    if (landing.auto) setSay({ text: 'answer sent · next opened', tone: 'done' })
  })
  useLayoutEffect(() => arrive(), [landing?.seq, q])

  // Shows the row, then opens its question, at once or when its record has drawn it; nothing here presses a button.
  const showLanded = useEffectEvent(() => {
    const at = landed.current
    if (!at || cur?.key !== at.key) return
    if (!at.shown) {
      at.shown = true
      if (!at.back) document.querySelector('[data-desk]')?.scrollIntoView?.({ block: 'nearest' })
      // The walk puts the page back itself: only the list scrolls to the row of a return.
      revealRow(at.key, at.back ? 'still' : undefined, at.back)?.focus({ preventScroll: true })
    }
    if (!at.ask) landed.current = undefined
    else if (openAsk(cur, at.ask, { sole: offer?.ask === at.ask && offer.sole, fresh: at.auto }))
      landed.current = undefined
    else detailOf()?.querySelector(`[data-ask="${at.ask}"]`)?.scrollIntoView?.({ block: 'nearest' })
  })
  useEffect(() => {
    const frame = requestAnimationFrame(() => showLanded())
    return () => cancelAnimationFrame(frame)
  }, [landing?.seq, cur?.key, added])

  // An anchor and a walk landing scroll the page themselves.
  const returned = useEffectEvent(() => !anchor && !desk.landing && (!!desk.path || desk.remembers(desk.mode)))
  const reveal = useEffectEvent(() => cur && revealRow(cur.key, 'down', true))
  // In a frame: useScrollTop, whose effect runs after this one, has then put a fresh page at its top.
  useEffect(() => {
    if (!returned()) return
    const frame = requestAnimationFrame(() => {
      placeSaved()
      reveal()
    })
    return () => cancelAnimationFrame(frame)
  }, [])

  const [settled, setSettled] = useState(false) // past the first frame
  useEffect(() => {
    const frame = requestAnimationFrame(() => setSettled(true))
    return () => cancelAnimationFrame(frame)
  }, [])

  useEffect(() => {
    if (!keys) return
    const drop = () => (landed.current = undefined)
    addEventListener('keydown', drop, true)
    addEventListener('pointerdown', drop, true)
    return () => {
      removeEventListener('keydown', drop, true)
      removeEventListener('pointerdown', drop, true)
    }
  }, [keys])

  const terminalItem: DeskAct | false = !!terminal && {
    label: 'Terminal',
    letter: 't',
    icon: <SquareTerminal className={i} />,
    onSelect: terminal,
  }
  const diffItem: DeskAct | false = tabbed && {
    label: 'Diff',
    letter: 'd',
    icon: <BookOpen className={i} />,
    onSelect: () => setTab('diff'),
  }
  // Wrapped once: a nested onRecord never runs its action.
  const recorded = (a: DeskAct): DeskAct => {
    const act = a.onSelect
    return act ? { ...a, onSelect: () => onRecord(act) } : a
  }
  // The row's actions, first the one Enter runs on the desk.
  const offered: DeskAct | undefined = offer && {
    label: offer.label,
    icon: <CornerDownLeft className={i} />,
    tone: 'you',
    onSelect: () => void enter(),
  }
  const press = offer?.press
  const own = press ? acts.find(a => !a.disabled && a.label.startsWith(press)) : undefined
  const first = own ?? offered ?? main
  const rowActs = [...(first ? [first] : []), ...acts.filter(a => a !== first)].map(recorded)
  const WideIcon = ownWide ? Minimize : Maximize
  const widenItem: DeskAct | false = !!widens &&
    !!cur && {
      label: ownWide ? 'Fold back' : 'Widen',
      letter: 'o',
      icon: <WideIcon className={i} />,
      // After the closing menu has given the focus back.
      onSelect: () => {
        closeHealth()
        requestAnimationFrame(() => toggleWide())
      },
    }
  const rowItems = withHalt(
    [...rowActs, widenItem && recorded(widenItem), ...extras, terminalItem, diffItem && recorded(diffItem)],
    cmds.halts,
  )
  // The desk's letters, the shell's `o` and `y` and the letters the row's items name keep their meaning in its menu.
  const kept = [
    'oy',
    health ? 'h' : '',
    ...deskKeys.map(k => /^Key(.)$/.exec(k.code)?.[1].toLowerCase() ?? ''),
    ...rowItems.map(it => (it && it.letter) || ''),
  ].join('')
  // An item named by a shifted arrow runs by it over the menu, whose own arrows step.
  const onShifted = (items: (DeskAct | false)[]) => (e: KeyboardEvent) => {
    const it = e.shiftKey && !e.repeat && items.find(x => x && !!x.letter && x.letter === SHIFTED[e.code])
    if (!it) return
    e.preventDefault()
    e.stopPropagation()
    if (it.disabled) return blocked(it.disabled)
    setOpen(undefined)
    perform(it)
  }

  const inLevel = hot ? undefined : level
  const enterHint = (): DeskHint | false => {
    if (desk.more !== undefined) return { keys: '⏎', keep: true, label: 'show more', onPress: clickMore }
    if (!cur || inLevel?.field) return false
    const hint = { keys: '⏎', keep: true, onPress: () => void (row && !mainButton ? enterRow(row) : enter()) }
    if (open === 'ask') return !!menuEnter && { ...hint, label: menuEnter.label, tone: menuEnter.tone ?? 'you' }
    if (hot && path) return { ...hint, label: path.label, tone: 'accent', onPress: path.run }
    if (hot) return { ...hint, label: cmds.into ?? 'open', tone: offer ? 'you' : 'accent', onPress: toMain }
    if (spot.toggles) return { keys: '⏎', keep: true, label: 'toggle' }
    if (spot.presses) return { keys: '⏎', keep: true, label: 'press' }
    if (mainButton?.dataset.armed) return { ...hint, label: mainButton.title, tone: armedToneOf(mainButton) }
    if (row && !mainButton) {
      if (!plan?.label || (plan.start && !rowCan.ok)) return false
      if (rowArm.armed && plan.confirm) return { ...hint, label: plan.confirm, tone: plan.arms }
      return { ...hint, label: plan.label, tone: plan.tone }
    }
    if (offer && drawn !== 'now' && tabbed) return { ...hint, label: 'now tab', tone: 'accent' }
    if (offer) return { ...hint, label: offer.label, tone: 'you' }
    if (!main || (main.cmd && !can.ok)) return false
    if (mainArm.armed) return { ...hint, label: main.confirm ?? main.label, tone: armedTone(main.tone, main.safe) }
    return { ...hint, label: main.label, tone: 'accent' }
  }
  const spaceHint: DeskHint | false = !!cur &&
    (!!row || rowItems.some(Boolean)) && {
      keys: 'space',
      label: 'actions',
      keep: true,
      onPress: () => void (row ? openRow(row) : listMenu()),
    }
  const widenHint: DeskHint | false = !!widens &&
    !!cur && { keys: 'o', label: ownWide ? 'fold back' : 'widen', keep: true, onPress: toggleWide }
  const haltHint: DeskHint | false = !!halt && {
    keys: 'x',
    label: haltArm.armed ? (halt.confirm ?? halt.label) : halt.label.toLowerCase(),
    tone: haltArm.armed ? 'fail' : undefined,
    keep: true,
    onPress: runHalt,
  }
  const above = drawn !== 'now' || q || onLeave ? 'back' : 'blocks'
  const outer = hot ? above : 'list'
  const escLabel = strip ? 'fold back' : outer
  const escHint: DeskHint = { keys: 'esc', label: 'row', keep: true, onPress: () => void back() }
  const columnHints: (DeskHint | false)[] = inField
    ? [{ keys: '⌘⏎', keep: true, label: 'send' }, { keys: 'tab', keep: true, label: 'feed' }, escHint]
    : [
        { keys: '↑↓', label: 'move', keep: true, onPress: () => move(1) },
        { keys: '?', label: 'keys', onPress: openKeys },
        escHint,
      ]
  const listHints: (DeskHint | false)[] = [
    { keys: '⏎', keep: true, label: 'write', onPress: toBanter },
    { keys: '↑↓', label: 'move', keep: true, onPress: () => move(1) },
    spaceHint,
    { keys: '?', label: 'keys', onPress: openKeys },
    { keys: 'esc', label: 'close banter', keep: true, onPress: () => void back() },
  ]
  const hints: (DeskHint | false)[] = [
    enterHint(),
    { keys: hot && !grid ? '↑↓' : '←↑↓→', label: 'move', keep: true, onPress: () => move(1) },
    spaceHint,
    widenHint,
    !!q && { keys: '/', label: `find: ${q}`, tone: 'accent', onPress: openFind },
    ...(row && rowHints ? rowHints(row) : []),
    (haltArm.armed || !!onRow) && haltHint,
    ...ownHints.filter(h => h && h.keep),
    { keys: '?', label: 'keys', onPress: openKeys },
    !!inLevel?.up && { keys: '↑', label: 'text', keep: true, onPress: () => void deskLevelOf(inLevel.at)?.up() },
    {
      keys: 'esc',
      label: waiting ? 'cancel' : (inLevel?.esc ?? escLabel),
      keep: true,
      onPress: () => void back(inLevel?.at),
    },
  ]
  // A framed block and the ones outside the desk's own two sides name their own keys, save under the question menu.
  const block =
    keys && open !== 'ask' && focused && (focused.framed || !DESK_SIDES.has(focused.block)) ? focused : undefined
  const blockHints = block && [...(DESK_SIDES.has(block.block) ? [spaceHint] : []), ...blockKeys(block, crew)]
  const healthHints: (DeskHint | false)[] = [
    { keys: '⏎', keep: true, label: 'open' },
    { keys: '↑↓', label: 'move', keep: true, onPress: () => move(1) },
    { keys: '?', label: 'keys', onPress: openKeys },
    { keys: 'esc', label: 'back', keep: true, onPress: () => void back() },
  ]
  const bantering = hot ? listHints : columnHints
  const deskHints = banterOn ? bantering : hints
  const shownKeys = (blockHints ?? (healthOn ? healthHints : deskHints)).filter(h => !!h)
  const walkedKeys =
    walk?.on && !waiting && !inLevel ? [...shownKeys.filter(h => h.keys !== 'esc'), walkEsc(walk)] : shownKeys
  // The tone of the press Enter waits for.
  const enterArmed =
    (mainArm.armed ? armedTone(main?.tone, main?.safe) : undefined) ??
    (rowArm.armed ? (plan?.arms ?? 'fail') : undefined) ??
    focused?.armed
  const armedCap = (enterArmed ? '⏎' : undefined) ?? (haltArm.armed ? 'x' : armedKey?.key)
  const again = armedCap && `Press ${armedCap} again`
  const againTone = enterArmed ?? (haltArm.armed ? 'fail' : (armedKey?.tone ?? 'fail'))
  const close = () => setOpen(undefined)
  const labelOf = (v: V) => views[v].label ?? views[v].mode ?? v

  return (
    <DeskDrawn.Provider value={settled}>
      <DeskFrame
        label="Desk"
        keep={keys ? 'desk' : undefined}
        onList={() => {
          closeHealth()
          setSide('list')
        }}
        onDetail={onDetail}
        onBack={ownWide ? () => detailOf()?.focus({ preventScroll: true }) : toList}
        away={keys && away}
        strip={strip && <Spine title={strip.title} href={strip.href} cap onOpen={strip.fold} />}
        tabs={
          <>
            <DeskTabs
              label="Views"
              tabs={desk.views.map(v => {
                const { yours, total, badge, mark } = views[v]
                return {
                  id: v,
                  label: labelOf(v),
                  badge: badge?.text,
                  count: badge ? badge.count || undefined : yours || total,
                  hot: !badge && yours > 0,
                  tone: badge?.tone,
                  mark,
                  modes: modes?.[v],
                }
              })}
              modesRight={modesRight}
              overflow
              value={desk.view}
              onPick={id => show(desk.views.find(v => v === id) ?? desk.views[0], true)}
              turnKeys={['[', ']']}
              right={
                <>
                  {banter && (
                    <DeskKeyButton
                      keys="b"
                      label="Banter"
                      icon={<MessagesSquare className={i} />}
                      pressed={banterOn}
                      onPress={() => go(banter.page, 'banter')}
                    />
                  )}
                  <DeskKeyButton keys="/" label="Find" icon={<Search className={i} />} onPress={openFind} />
                  {!short && (
                    <DeskKeyButton
                      keys="z"
                      label={folded ? 'Unfold' : 'Fold'}
                      icon={<ChevronsUpDown className={i} />}
                      onPress={toggleFold}
                    />
                  )}
                  {tabsRight}
                </>
              }
            />
            {health && <HealthRow health={health} on={healthOn} onOpen={openHealth} />}
          </>
        }
        list={<DeskFolds.Provider value={{ limits, setLimit, picked: desk.more, hot }}>{list}</DeskFolds.Provider>}
        detail={
          <>
            {healthOn && (
              <DeskPane block="record" title="Health · last 7 days" on={!hot}>
                <div className="px-3 pb-2">{health.body}</div>
              </DeskPane>
            )}
            {banterOn && (
              <DeskPane
                block="record"
                title="Banter"
                on={!hot}
                className="min-h-0 flex-1 animate-[enter_.18s_ease-out] motion-reduce:animate-none"
              >
                <div data-banter className="flex min-h-0 flex-1 flex-col">
                  <BanterColumn.Provider value>{banter.body}</BanterColumn.Provider>
                </div>
              </DeskPane>
            )}
            {/* Hidden, not unmounted: what is typed in the record stays. */}
            <div className={healthOn || banterOn ? 'hidden' : 'contents'}>
              {cur ? (
                <DeskRecordRows.Provider value={rowsApi}>
                  <AskBook.Provider value={book}>{detail}</AskBook.Provider>
                </DeskRecordRows.Provider>
              ) : (
                !q && desk.more === undefined && <p className="px-3 text-12h text-faint">Nothing here yet.</p>
              )}
            </div>
          </>
        }
        footer={
          <DeskFooter
            block={block?.name ?? (banterOn && !hot ? 'banter' : (!hot && cur?.ref) || desk.mode)}
            keys={walkedKeys}
            mark={walk ? walkHint(walk) : undefined}
            echo={keys ? echo : undefined}
            onKeys={openKeys}
            say={desk.say ?? (again ? { text: again, tone: againTone } : undefined)}
            again={again}
            againTone={againTone}
            find={
              finding
                ? {
                    id: keys ? filterId : undefined,
                    value: q,
                    onChange: v => {
                      desk.leaveMore()
                      setQ(v)
                    },
                    onStep: d => step(d, true),
                    onClose: closeFind,
                  }
                : undefined
            }
          />
        }
      />
      {open === 'menu' && cur && (
        <div role="presentation" className="contents" onKeyDownCapture={onShifted(rowItems)}>
          <DeskMenu
            title={`${cur.ref} ${cur.title}`.trim()}
            near={near}
            kept={kept}
            items={stopsLast(rowItems, cmds)}
            onClose={close}
            onBlocked={blocked}
          />
        </div>
      )}
      {open === 'row' && rowMenu && (
        <div role="presentation" className="contents" onKeyDownCapture={onShifted(rowMenu.items)}>
          <DeskMenu
            title={rowMenu.title}
            near={near}
            kept={kept}
            items={stopsLast(rowMenu.items, cmds)}
            onClose={close}
            onBlocked={blocked}
          />
        </div>
      )}
      {open === 'ask' && asked && (
        <QuestionMenu
          key={`${asked.key}:${asked.id}:${asked.live.ask}`}
          asked={asked}
          near={near}
          onChoose={choose}
          onWrite={writeOwn}
          onClose={close}
          onBlocked={blocked}
          onEnter={setMenuEnter}
        />
      )}
      {open === 'commands' && (
        <DeskMenu
          search
          title="Commands"
          items={stopsLast(
            [
              ...rowItems,
              ...commands,
              ...desk.views.map((v): MenuItem => ({ label: 'View ' + labelOf(v), onSelect: () => show(v) })),
              ...links,
            ],
            cmds,
          )}
          onClose={close}
          onBlocked={blocked}
        />
      )}
    </DeskDrawn.Provider>
  )
}
