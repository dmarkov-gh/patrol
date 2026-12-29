import type { KeyboardEvent, ReactNode } from 'react'

import {
  BookOpen,
  CornerDownLeft,
  Images,
  Maximize,
  MessagesSquare,
  Minimize,
  Search,
  SquareTerminal,
} from 'lucide-react'
import { useContext, useEffect, useEffectEvent, useLayoutEffect, useRef, useState } from 'react'

import { run } from '../lib/api'
import { go, href, replaceRoute, useAnchor, useRoute, useShortWindow } from '../lib/route'
import { useAvailable } from '../lib/store'
import { BanterColumn } from '../pages/leader/conversation'
import { AskBook, newAskBook, type AskChoice } from '../pages/task/planner-ask'
import { inlineItem, type Acts } from '../rows/items'
import { armedTone, armedToneOf, disarmDrawn, useArm } from '../ui/cmd'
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
import { shotsIn } from '../ui/shots'
import { HERO_FOLD } from '../scene/hero'
import { column, focusedBlock, frameBlock, keepFrame, useFocusedBlock } from './blocks'
import {
  detailOf,
  elsewhere,
  focusedRow,
  focusIn,
  focusRow,
  HEALTH_STOP,
  listRows,
  markedPane,
  newFindOrigin,
  offRows,
  rectIn,
  rectOf,
  rowOf,
} from './desk-list'
import { HealthRow, QuestionMenu, type Asked, type DeskHealth } from './desk-record'
import { KeyListContext, leaveHeld, TOGGLE, typingIn, visible } from './hooks'
import { edge, litWhenDrawn, noAction, unavailable, useKeyEcho, whyOff } from './key-echo'
import { namedButton, rowActsOf, wordsOf } from './page-acts'
import { useDeskKept, type Desk, type DeskArming, type RecordTab } from './use-desk'
import { opensBeside, useDeskHints } from './use-desk-hints'
import { useDeskLanding } from './use-desk-landing'
import { useDeskPictures } from './use-desk-pictures'
import { WalkContext, walkHint } from './walk'

import type { StartScope } from '../lib/store'
import type { Tone } from '../lib/types'
import type { DeskAct, DeskEnter, DeskHint, DeskTab, DeskTabMark } from '../ui/desk'
import type { MenuItem } from '../ui/menu'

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
  typeRef?: boolean // `ref` is a type word: the footer names the row by its title
  live?: boolean // `state` depends on when the page is read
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

// The `letter` of an item that a shifted arrow runs, by the arrow's code.
const SHIFTED: Partial<Record<string, string>> = { ArrowUp: '⇧↑', ArrowDown: '⇧↓' }

const i = 'size-3.5'

export type LevelHint = { at: Element; esc: string; up: boolean; field: boolean }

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

export type DeskPicking<R extends DeskItem = DeskItem> = {
  cur?: R
  more?: string // the pane whose Show more is picked, in place of a row
  health?: boolean // Health is picked, in place of a row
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
    live={r.live}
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

// The jump keys of the nearest panes with rows after and before the picked one, by the panes' row counts; `above`: the
// pick stands over the first pane.
export function jumpCaps(counts: number[], picked: number, above?: boolean): ('⇧J' | '⇧K' | undefined)[] {
  const next = picked < 0 && !above ? -1 : counts.findIndex((n, i) => i > picked && n > 0)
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
    pick.health,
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
        on={pick.hot && (at >= 0 || pick.more === g.id || (n === 0 && !pick.cur && !pick.more && !pick.health))}
        reveal={at}
        empty={g.empty}
        right={rightOf?.(g)}
        rows={g.rows.map(r => deskRow(r, pick, { mark: mark?.(r) }))}
      />
    )
  })
}

// Where a link's anchor lands: another page, a dialog, or a view, the row to pick there and the element to flash.
export type DeskLanding<V extends string> =
  { href: string } | { open: () => void } | { view: V; mode?: string; key?: string; flash: string }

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

// What the key acts on: `at`, else the drawn button `label` names, else the picked record and its row.
export type ArmedKey = { key: string; label?: string; tone?: Tone; at?: () => HTMLElement | undefined }

// The drawn button that shows `x` as its key, else the ■ of the Auto / Stop pair.
export const haltButton = (box: HTMLElement) =>
  visible('button [data-cap]', box)
    .find(cap => cap.textContent === 'x')
    ?.closest('button') ?? visible('[data-run-stop]', box).at(0)

// The first `x` on a run's Stop only picks ■ of its Auto / Stop pair; true once it did.
export function pickStop(cmd?: string): boolean {
  const run = cmd === 'item-stop' || cmd === 'stop'
  const stop = run ? visible('[data-run-stop]').at(0) : undefined
  if (!stop || stop === document.activeElement) return false
  stop.focus()
  return true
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

// Where the focus is in the record: in a row, on a control Enter presses itself or a checkbox it turns, or on the button
// of the main action.
export type Spot = { row?: HTMLElement; presses?: boolean; toggles?: boolean; main?: HTMLElement }

// What Enter does on the focused row: `label` for the footer, none for the row's menu; `act` runs through the row's arm.
export type RowPlan = {
  label?: string
  confirm?: string
  armed?: boolean
  tone?: Tone
  arms?: Tone // of `act` once armed
  off?: string
  start?: StartScope
  beside?: boolean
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
  deeper,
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
  const path = deeper && { ...deeper, run: () => void (leaveHeld() || deeper.run()) }
  const [folded, setFolded] = useDeskKept('', HERO_FOLD, false, keys)
  const [limits, setLimits] = useState<Record<string, number>>({})
  const setLimit = (pane: string, n: number) => setLimits(was => ({ ...was, [pane]: n }))
  const clickStop = () => rowOf(desk.off ?? '')?.click()
  useLayoutEffect(() => {
    if (desk.off !== undefined && !rowOf(desk.off)) desk.leaveStop()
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

  // The leader's Banter stands in the record's column at its own address.
  const route = useRoute()
  const banterOn = keys && !!banter && route.length === 2 && route[0] === banter.page && route[1] === 'banter'
  const shutBanter = () => {
    if (banterOn) replaceRoute(banter.page)
  }

  // Health stays open while the view, the pick and the tab under it do.
  const under = `${desk.view}:${cur?.key}:${tab}`
  const [openedOver, setOpenedOver] = useState<string>()
  const closeHealth = () => setOpenedOver(undefined)
  // Dropped, not only hidden: the same view, pick and tab again keep it shut.
  if (openedOver !== undefined && openedOver !== under) closeHealth()
  const onStop = desk.off === HEALTH_STOP
  const healthOn = !!health && (openedOver === under || (onStop && !banterOn))
  // False on the picked stop, where the panel shows and the list keeps the keys.
  const inHealth = healthOn && !(onStop && hot)
  // A figure left open closes as the panel goes; kept, as a view without Health passes no `health`.
  const figureBack = useRef<() => void>(undefined)
  useEffect(() => {
    if (!healthOn) figureBack.current?.()
    figureBack.current = healthOn ? health?.back : undefined
  })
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
    else if (it.href) {
      const inside = it.href.startsWith('#')
      if (!inside || !leaveHeld(it.href)) window.open(it.href, inside ? '_self' : '_blank', 'noopener')
    } else if (it.cmd)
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
  // Opens the menu of the picture's question, which answers nothing; none without one that has choices.
  const answersAt = (shot: HTMLElement) => {
    const own = recordRowOf(shot)
    const inRow = own && facts.get(own)?.ask
    // A picture outside its question's row names the ask in `data-shot-ask`.
    const id = inRow || shot.closest<HTMLElement>('[data-shot-ask]')?.dataset.shotAsk
    const row = inRow ? own : visible('[data-record-row]', detailOf() ?? document).find(el => facts.get(el)?.ask === id)
    if (!cur || !id || !book.get(id)?.choices.length) return undefined
    // Once the closing viewer has given the focus back.
    return () =>
      void requestAnimationFrame(() => openAsk(cur, id, { row, sole: offer?.ask === id ? offer.sole : undefined }))
  }
  const pictures = useDeskPictures({
    on: !!banter && !banterOn && !healthOn,
    answersAt,
    onNone: () => refuse('No pictures here', 'idle'),
  })
  const picturesItem = (row?: HTMLElement): DeskAct => ({
    label: 'Pictures',
    letter: 'p',
    icon: <Images className={i} />,
    // After the closing menu has given the focus back.
    onSelect: () => void requestAnimationFrame(() => pictures.open(row)),
  })
  const openRow = (row: HTMLElement) => {
    const { acts: typed = [], label, enter: own } = facts.get(row) ?? NO_FACTS
    const { name, acts: drawn } = rowActsOf(row, { noShots: !!banter })
    const first = mainOf(typed, cmds)
    const link = row.querySelector<HTMLElement>('[data-list-row]')
    const all = uniqueItems([
      own && label && { label, onSelect: own },
      first,
      !!link && { label: label ?? 'Open', onSelect: () => link.click() },
      ...typed,
      ...drawn,
      !!banter && shotsIn(row).length > 0 && picturesItem(row),
    ])
    if (!all.length) return refuse('No actions here', 'idle')
    desk.setNear(rectIn(row))
    setRowMenu({ title: name, items: withHalt(all, cmds.halts) })
    setMenuRow(row)
    setOpen('row')
  }
  const enterOf = (row: HTMLElement): RowEnter => {
    const { ask, acts: typed = [], enter: own, label, inPlace } = facts.get(row) ?? NO_FACTS
    if (own) return { label, tone: 'accent', beside: !inPlace, run: own }
    const buttons = [...row.querySelectorAll<HTMLElement>('[data-main-act]')].filter(
      el => !el.closest('[data-row-acts]') && recordRowOf(el) === row,
    )
    const on = buttons.filter(el => el.getAttribute('aria-disabled') !== 'true')
    const armed = on.find(el => el.dataset.armed)
    if (armed) return { label: armed.title, armed: true, tone: armedToneOf(armed), run: () => armed.click() }
    if (ask && offer?.ask === ask)
      return { label: offer.label, tone: 'you', beside: !offerIn(detailOf(), offer).act, run: () => void enter(row) }
    const live = ask ? book.get(ask) : undefined
    if (ask && cur && live) {
      const label = live.blocked ? undefined : 'Answer'
      return { label, tone: 'you', beside: true, run: () => void openAsk(cur, ask, { row }) }
    }
    const act = mainOf(typed, cmds)
    if (act) {
      const arms = armedTone(act.tone, act.safe)
      const confirm = act.confirm ?? act.outward
      return { label: act.label, confirm, tone: 'accent', arms, start: act.start, beside: opensBeside(act), act }
    }
    const why = mainOff(typed, cmds)
    if (why) return { off: why }
    const button = on.at(0)
    if (button) return { label: wordsOf(button) || button.title, tone: 'you', run: () => button.click() }
    if (buttons.length) return { off: whyOff(buttons[0]) }
    const link = row.querySelector<HTMLElement>('[data-list-row]')
    if (link) return { label: label ?? 'open', tone: 'accent', beside: true, run: () => link.click() }
    const field = row.querySelector<HTMLElement>(ROW_FIELD)
    if (field) return { label: label ?? 'write', tone: 'accent', beside: true, run: () => field.focus() }
    const answered = ask && mainOff(acts, cmds)
    return answered ? { off: answered } : { run: () => openRow(row) }
  }
  const planOf = (row?: HTMLElement): RowPlan => {
    if (!row?.isConnected) return {}
    const { label, confirm, armed, tone, arms, off, start, beside } = enterOf(row)
    return { label, confirm, armed, tone, arms, off, start, beside }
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
      presses:
        active !== row && !act && !!active?.matches('button, a[href], summary, [role="button"], [role="switch"]'),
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
    if (inHealth) return false
    const focused = document.activeElement
    if (focused instanceof HTMLElement && offRows(focused.dataset.deskRow ?? '')) return focused.click()
    if (desk.off !== undefined) return clickStop()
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
    if (inHealth || (banterOn && !hot)) return false
    const focused = document.activeElement
    if (column.off()) return refuse('No actions here', 'idle')
    if (focused instanceof HTMLElement && focused.dataset.deskRow === HEALTH_STOP) return focused.click()
    if (desk.off === HEALTH_STOP) return clickStop()
    // A control of its own has no actions: Space never opens its owner's from it.
    if (!hot && (spot.presses || spot.toggles)) return refuse('No actions here', 'idle')
    const at = here()
    return at ? openRow(at) : listMenu()
  }
  const pickedKey = () => desk.off ?? cur?.key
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
    if (!onRow && pickStop(halt.cmd)) return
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
  // The ■ of a run pair takes the stop over from the key, by its own click.
  const pressStop = useEffectEvent((e: MouseEvent) => {
    if (e.target instanceof Element && e.target.closest('[data-run-stop]')) desk.setArmedFor('')
  })
  useEffect(() => {
    if (!waiting) return
    const away = (e: PointerEvent) => pressAway(e)
    const stopped = (e: MouseEvent) => pressStop(e)
    document.addEventListener('pointerdown', away)
    document.addEventListener('click', stopped, true)
    return () => {
      document.removeEventListener('pointerdown', away)
      document.removeEventListener('click', stopped, true)
    }
  }, [waiting])
  const back = (from: Element | null = document.activeElement) => {
    const took = disarmDrawn()
    if (waiting) return desk.setArmedFor('')
    if (took) return
    if (inHealth) {
      if (health?.back) return health.back()
      closeHealth()
      setSide('list')
      return column.reframe() || (pickedKey() ? toList() : frameBlock('list'))
    }
    const form = deskLevelOf(from)
    if (form) return form.escape()
    if (banterOn) return hot ? shutBanter() : toList()
    if (strip) return strip.fold()
    if (!hot) return toList()
    if (column.leave()) return
    if (drawn !== 'now') return setTab('now')
    if (q) return setQ('')
    column.up(rowOf(pickedKey() ?? ''), onLeave)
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
    { code: 'KeyJ', run: () => column.step(1) || move(1) },
    { code: 'KeyK', run: () => column.step(-1) || move(-1) },
    { code: 'KeyJ', shift: true, run: () => column.step(1) || jump(1) },
    { code: 'KeyK', shift: true, run: () => column.step(-1) || jump(-1) },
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
    ...(cmds.halts && !inHealth && !banterOn ? [{ code: 'KeyX', once: true, run: runHalt }] : []),
    ...(banter && !banterOn && !healthOn ? [{ code: 'KeyP', once: true, run: () => pictures.open(here()) }] : []),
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
  useDeskKeys(deskKeys, keys)
  const openHealth = () => {
    if (!inHealth) column.mark()
    health?.back?.()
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

  useDeskLanding({
    desk,
    keys,
    anchor,
    banterOn,
    q,
    setQ,
    views,
    landOf,
    offer,
    walk,
    waiting,
    added,
    openAsk,
    setFinding,
    closeHealth,
    shutBanter,
    setWidened,
    foldWide: wide?.fold,
  })

  const [settled, setSettled] = useState(false) // past the first frame
  useEffect(() => {
    const frame = requestAnimationFrame(() => setSettled(true))
    return () => cancelAnimationFrame(frame)
  }, [])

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
    [
      ...rowActs,
      widenItem && recorded(widenItem),
      pictures.pictured && recorded(picturesItem()),
      ...extras,
      terminalItem,
      diffItem && recorded(diffItem),
    ],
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

  const { walkedKeys, name, again, againTone } = useDeskHints({
    desk,
    keys,
    q,
    grid,
    tabbed,
    drawn,
    cmds,
    offer,
    path,
    onLeave,
    rowHints,
    ownHints,
    armedKey,
    level,
    spot,
    row,
    mainButton,
    plan,
    main,
    can,
    rowCan,
    mainArm,
    rowArm,
    haltArm,
    halt,
    onRow,
    menuEnter,
    rowItems,
    widens,
    ownWide,
    strip,
    inField,
    waiting,
    healthOn: inHealth,
    banterOn,
    walk,
    focused,
    enter,
    enterRow,
    clickStop,
    toMain,
    openRow,
    listMenu,
    toggleWide,
    runHalt,
    back,
    move,
    toBanter,
    openFind,
    openKeys,
    pictures: pictures.pictured ? () => pictures.open(here()) : undefined,
  })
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
                  {tabsRight}
                </>
              }
            />
            {health && <HealthRow health={health} on={healthOn} picked={onStop} hot={hot} onOpen={openHealth} />}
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
                !q && desk.off === undefined && <p className="px-3 text-12h text-faint">Nothing here yet.</p>
              )}
            </div>
          </>
        }
        footer={
          <DeskFooter
            block={name}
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
                      desk.leaveStop()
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
      {pictures.viewer}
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
