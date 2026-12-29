import type { CSSProperties, FocusEvent, KeyboardEvent, MouseEvent, ReactNode } from 'react'

import clsx from 'clsx'
import { useReducedMotion } from 'motion/react'
import { useContext, useEffect, useEffectEvent, useId, useLayoutEffect, useRef, useState } from 'react'

import { blockKeys, useFocusedBlock, useHasCrew } from '../app/blocks'
import { haltButton } from '../app/desk-shell'
import {
  KeyListContext,
  leaveHeld,
  overlayOpen,
  TOGGLE,
  typingIn,
  useEntry,
  useKeptScroll,
  visible,
} from '../app/hooks'
import { askAgain, edge, litWhenDrawn, unavailable, useKeyEcho } from '../app/key-echo'
import { rowActsOf } from '../app/page-acts'
import { backToPin, pinOrigin } from '../app/pin-return'
import { topHint, WalkContext, walkEsc, walkHint } from '../app/walk'
import { keepPicks, picksOf } from '../lib/desk-picks'
import { keepForEntry } from '../lib/history-store'
import { armedToneOf, disarmDrawn } from './cmd'
import { inHead, PRESSES, pressName } from './columns-press'
import { deskRecordRem, DeskFooter, DeskMenu, recordKey, type DeskAct, type DeskHint } from './desk'
import {
  DeskRecordRows,
  FOCUSABLE,
  nearest,
  pickDesk,
  recordRowOf,
  stepDesk,
  useDeskKeys,
  type DeskKey,
  type RecordRow,
  type RecordRowsApi,
} from './desk-keys'

import type { Tone } from '../lib/types'

export type ColumnRow = {
  key: string
  title: string
  href: string
  line: ReactNode
  head?: ReactNode // the title of the group the row starts
  label?: string // what the footer calls opening it, else its title
  away?: () => void // opens another page instead of the next column
  beside?: boolean // with `away`: it opens beside all the same
}

// A letter of a column, or `,`, `.` or `/`. `hint` names it in the footer, `cap` with other keys; a text it returns says there
// why it cannot run. `wait` is set while it waits for its second press: what that press confirms and how to drop it.
export type ColumnKey = {
  letter: string
  label: string
  hint?: boolean
  cap?: string
  run: () => string | { text: string; tone: Tone } | void
  wait?: { confirm: string; drop: () => void }
}

// A list with `rows`, or a content with a `body`. `id` keeps what is drawn through its states, `href` is its address.
export type Column = {
  main?: string[] // selectors of a content's main action, the first drawn one takes the focus on entering
  deeper?: string // the control of the content that opens the next column, focused on the way back from it
  alone?: boolean // as the last column it leaves only spines of the passed ones
  id: string
  name: string // its word in the footer
  title: string
  href: string
  rem?: number // the width of a list
  min?: number // the rem it needs as the last column beside a third whole one
  shares?: boolean // a list that takes its width out of the content's room
  head?: ReactNode // a box marked `data-find` in it holds the list's search
  rows?: ColumnRow[]
  grid?: boolean
  body?: ReactNode // under the rows, or the content
  find?: { q: string; setQ: (q: string) => void }
  keys?: ColumnKey[]
  acts?: DeskAct[] // of the picked row
  actsOf?: string // what they are of instead, which titles their menu
  loading?: boolean // its rows are still coming
  marks?: boolean // the `useRecordRow` rows of its body are its stops, each with its own Enter and actions
  foot?: ReactNode // under the scrolling body
}

export type ColumnPicks = Record<string, string | undefined>

const STORE = 'columns:'
const PREFIX = 'path:'

function readPicks(entry: string): ColumnPicks | undefined {
  const raw: unknown = JSON.parse(sessionStorage.getItem(STORE + entry) ?? 'null')
  if (!raw || typeof raw !== 'object') return undefined
  return Object.fromEntries(Object.entries(raw).filter((x): x is [string, string] => typeof x[1] === 'string'))
}

const lastPicks = (): ColumnPicks =>
  Object.fromEntries(Object.entries(picksOf(PREFIX) ?? {}).map(([id, pick]) => [id, pick.key]))

const without = (picks: ColumnPicks, ids: string[]): ColumnPicks =>
  ids.some(id => id in picks) ? Object.fromEntries(Object.entries(picks).filter(([id]) => !ids.includes(id))) : picks

// The picked row of each column by its id, kept per history entry; `path` is what the address picks. Without `keep`
// it stays in this drawing. `hold` remembers a row shown by default, in this drawing only.
export function useColumnPicks(path: ColumnPicks, keep = true) {
  const shown = useEntry()
  const entry = keep ? shown : ''
  const [st, setSt] = useState<{ entry: string; picks: ColumnPicks; held: ColumnPicks }>(() => ({
    entry,
    picks: keep ? { ...lastPicks(), ...readPicks(entry) } : {},
    held: {},
  }))
  const told = Object.entries(path).filter((x): x is [string, string] => x[1] !== undefined)
  let { picks, held } = st
  if (st.entry !== entry) {
    const read = readPicks(entry)
    picks = { ...picks, ...read }
    held = without(held, Object.keys(read ?? {}))
  }
  if (told.some(([id, key]) => picks[id] !== key)) picks = { ...picks, ...Object.fromEntries(told) }
  held = without(
    held,
    told.map(([id]) => id),
  )
  if (picks !== st.picks || held !== st.held || entry !== st.entry) setSt({ entry, picks, held })
  useEffect(() => {
    if (!keep) return
    keepForEntry(entry, STORE + entry, JSON.stringify(picks))
    keepPicks(
      PREFIX,
      Object.fromEntries(Object.entries(picks).flatMap(([id, key]) => (key ? [[id, { key, at: 0 }]] : []))),
    )
  }, [keep, entry, picks])
  const pick = (id: string, key: string) =>
    setSt(was => ({ ...was, picks: { ...was.picks, [id]: key }, held: without(was.held, [id]) }))
  const hold = (id: string, key: string) => {
    if (path[id] !== undefined) return
    setSt(was => (was.held[id] === key ? was : { ...was, held: { ...was.held, [id]: key } }))
  }
  return { picks: { ...picks, ...held }, pick, hold }
}

const REM = 16
const GAP = 0.75
const SPINE = 2
const LIST = 26
// The width a last column without a `min` keeps before a third column stands whole.
const CONTENT = 50
const SLIDE_MS = 160

// The first of `columns` drawn whole: the list and what it opens, and the column before them where the last one keeps
// its width; the last one itself when it stands alone. `strip` is the page's width in rem, 0 before it is measured.
export function firstWhole(columns: Pick<Column, 'rem' | 'alone' | 'min' | 'shares'>[], strip: number): number {
  if (columns.at(-1)?.alone) return columns.length - 1
  if (columns.at(-2)?.shares) return firstWhole([...columns.slice(0, -2), {}], strip)
  const list = Math.max(0, columns.length - 2)
  if (list === 0) return 0
  const spines = list * (SPINE + GAP)
  const whole = [columns[list - 1], columns[list]].reduce((sum, c) => sum + (c.rem ?? LIST) + GAP, 0)
  return strip - spines - whole >= (columns.at(-1)?.min ?? CONTENT) ? list - 1 : list
}

const plain = (e: MouseEvent) => e.button === 0 && !e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey

const FOCUS: FocusOptions = { preventScroll: true }
const ITEM = '[data-record-row], [data-act-row], li'
const OFF = ':disabled, [aria-disabled="true"]'

const CODES: Partial<Record<string, string>> = { ',': 'Comma', '.': 'Period', '/': 'Slash' }
const codeOf = (letter: string) => CODES[letter] ?? 'Key' + letter.toUpperCase()

const drawnOf = (box: HTMLElement, selectors: string[]) => {
  for (const all of selectors) {
    const el = visible(all, box).find(x => !x.matches(OFF))
    if (el) return el
  }
}

const FRAME = 'flex min-h-0 min-w-0 flex-col overflow-hidden rounded-lg border'
const DIM = 'transition-opacity duration-150 motion-reduce:transition-none data-closing:opacity-40'

type Hover = (at?: number) => {
  onMouseEnter?: () => void
  onMouseLeave: () => void
  onFocus?: () => void
  onBlur: () => void
}

// A folded list as a strip with its title, which a click opens; `cap` shows Esc on it.
export function Spine({
  title,
  href,
  cap,
  closing,
  dims,
  onOpen,
}: {
  title: string
  href: string
  cap: boolean
  closing?: boolean
  dims?: ReturnType<Hover>
  onOpen: () => void
}) {
  return (
    <a
      href={href}
      title={'Back to ' + title}
      data-spine={title}
      data-closing={closing || undefined}
      {...dims}
      onClick={e => {
        if (!plain(e)) return
        e.preventDefault()
        onOpen()
      }}
      className={clsx(
        'flex w-8 flex-none flex-col items-center gap-2 rounded-lg border border-line bg-bg py-2 text-12 text-mute outline-none hover:border-accent/70 hover:text-fg focus-visible:border-accent focus-visible:text-fg focus-visible:outline-none',
        DIM,
      )}
    >
      <span className="flex h-6 flex-none items-center [&_kbd]:min-w-0 [&_kbd]:px-0.5">{cap && recordKey('esc')}</span>
      <span className="min-h-0 rotate-180 truncate [writing-mode:vertical-rl]">{title}</span>
    </a>
  )
}

function Row({
  row,
  grid,
  on,
  hot,
  dims,
  onPick,
  onOpen,
  onMenu,
}: {
  row: ColumnRow
  grid?: boolean
  on: boolean
  hot: boolean
  dims?: ReturnType<Hover>
  onPick?: () => void
  onOpen: () => void
  onMenu?: () => void
}) {
  return (
    <>
      {row.head}
      <a
        href={row.href}
        data-list-row
        data-column-row={row.key}
        aria-current={on || undefined}
        {...dims}
        onFocus={() => {
          dims?.onFocus?.()
          onPick?.()
        }}
        onClick={e => {
          if (!plain(e)) return
          e.preventDefault()
          onOpen()
        }}
        onContextMenu={e => {
          if (!onMenu) return
          e.preventDefault()
          onMenu()
        }}
        className={clsx(
          'block min-w-0 scroll-my-8 outline-none focus-visible:outline-none',
          grid && 'rounded-lg border border-line',
          on && grid && 'border-accent',
          on && (hot ? 'bg-accent/15' : 'bg-hover'),
          !on && 'hover:bg-hover/60',
        )}
      >
        {row.line}
      </a>
    </>
  )
}

type PaneProps = {
  column: Column
  marks: RecordRowsApi
  role: 'list' | 'record' | undefined // the page block it is
  hot: boolean
  keep: boolean
  picked?: string
  closing: boolean
  style?: CSSProperties
  dimsOf: (row: ColumnRow) => ReturnType<Hover> | undefined
  onPick?: (key: string) => void
  onOpen: (row: ColumnRow) => void
  onMenu?: () => void
  onEnter?: (e: FocusEvent) => void
  onField: (e: KeyboardEvent<HTMLElement>) => void
}

function Pane({
  column: c,
  marks,
  role,
  hot,
  keep,
  picked,
  closing,
  style,
  dimsOf,
  onPick,
  onOpen,
  onMenu,
  onEnter,
  onField,
}: PaneProps) {
  const record = role === 'record'
  const box = useKeptScroll(keep ? c.href : undefined, el =>
    el.querySelector('[aria-current]')?.scrollIntoView?.({ block: 'nearest' }),
  )
  return (
    <div
      data-column={c.name}
      data-closing={closing || undefined}
      data-desk-detail={record || undefined}
      role="presentation"
      tabIndex={-1}
      style={style}
      onFocus={onEnter}
      onKeyDown={onField}
      className={clsx('flex min-w-0 outline-none', style ? 'flex-none' : 'flex-1', DIM)}
    >
      <section
        data-page-block={role}
        aria-label={c.title}
        data-on={hot || undefined}
        className={clsx(
          FRAME,
          'flex-1',
          hot
            ? 'border-accent bg-accent/5 in-data-away:border-accent/35 in-data-away:bg-transparent'
            : 'border-line bg-bg',
        )}
      >
        {c.head && (
          <div data-column-head className="min-h-0 flex-initial overflow-y-auto">
            {c.head}
          </div>
        )}
        <div
          ref={box}
          data-desk-body={record || undefined}
          className={clsx('min-h-28 flex-1 scroll-pb-4 overflow-y-auto', c.head && 'border-t border-line')}
        >
          {!!c.rows?.length && (
            <div className={clsx(c.grid && 'grid grid-cols-[repeat(auto-fill,minmax(8rem,1fr))] gap-3 p-3')}>
              {c.rows.map(r => (
                <Row
                  key={r.key}
                  row={r}
                  grid={c.grid}
                  on={!record && r.key === picked}
                  hot={hot}
                  dims={dimsOf(r)}
                  onPick={onPick && (() => onPick(r.key))}
                  onOpen={() => onOpen(r)}
                  onMenu={onMenu}
                />
              ))}
            </div>
          )}
          {c.marks ? <DeskRecordRows.Provider value={marks}>{c.body}</DeskRecordRows.Provider> : c.body}
        </div>
        {c.foot && <div className="flex-none">{c.foot}</div>}
      </section>
    </div>
  )
}

type ColumnsProps = {
  columns: Column[]
  at: number // the focused one: the last one, or the list before it, which shows what its picked row opens
  home: { label: string; href: string }
  picks: ColumnPicks
  onPick: (id: string, key: string) => void
  onShow?: (id: string, key: string) => void // the first row of a list whose pick is not among its rows
  onGo: (href: string, back?: boolean) => void // back: to the column before
  keys?: boolean // off keeps the UI kit's columns silent
  focusOn?: string // what the UI kit shows as hovered: a spine's title
  widens?: boolean // `o` gives the content the whole width, or folds it back
}

// A path through nested lists: the passed ones as spines on the left, then the list and what its picked row opens.
export function Columns(props: ColumnsProps) {
  const { columns, at, home, picks, onPick, onShow, onGo, keys = true, focusOn, widens } = props
  const last = columns.length - 1
  const hold = useEffectEvent(() => {
    columns.forEach((c, n) => {
      const first = c.rows?.at(0)
      // The record column previews: it marks no row.
      if (!first || c.loading || c.find?.q || (n === last && last > 0)) return
      if (!c.rows?.some(r => r.key === picks[c.id])) onShow?.(c.id, first.key)
    })
  })
  useEffect(() => hold())
  const list = Math.max(0, Math.min(at, last - 1))
  const now = columns[at]
  const rows = now.rows ?? []
  const picked = picks[now.id]
  const row = rows.find(r => r.key === picked) ?? rows.at(0)
  const inside = at === last && !now.rows
  // Set on the first level of a page opened from a desk pin: Esc and the home spine go back to the pin.
  const pinned = keys ? pinOrigin(now.href) : undefined
  const root = pinned ? { ...home, label: 'Patrol' } : home

  const waiting = keys ? now.keys?.find(k => k.wait) : undefined
  const waits = !!waiting
  const frame = useRef<HTMLElement>(null)
  const strip = useRef<HTMLDivElement>(null)
  const panes = useRef<HTMLDivElement>(null)
  const [width, setWidth] = useState(0)
  const measure = useEffectEvent(() => setWidth((strip.current?.clientWidth ?? 0) / REM))
  useLayoutEffect(() => {
    if (!strip.current) return
    measure()
    const seen = new ResizeObserver(() => measure())
    seen.observe(strip.current)
    return () => seen.disconnect()
  }, [])

  // The address of the widened content; `entered` once the keys were in it.
  const [wide, setWide] = useState<{ href: string; entered: boolean }>()
  const end = columns[last]
  const widenable = !!widens && last > 0 && !end.rows && !end.alone && !!end.href
  if (wide) {
    if (!widenable || wide.href !== end.href || (wide.entered && at !== last)) setWide(undefined)
    else if (!wide.entered && at === last) setWide({ ...wide, entered: true })
  }
  const widened = widenable && at === last && wide?.href === end.href
  const alone = !!end.alone || widened
  // A grid beside its record is as wide as the desk's record, so its tiles keep their places.
  const sized = columns.map((c, n) =>
    width && c.grid && !(n === last && last > 0) ? { ...c, rem: deskRecordRem(width) } : c,
  )
  const whole = alone ? last : firstWhole(sized, width)

  // A column a click or Enter leads back to: what stands right of it closes.
  const [over, setOver] = useState<{ of: string; at: number }>()
  const spineOf = (title: string) => (title === root.label ? -1 : columns.findIndex(c => c.title === title))
  const [spine, setSpine] = useState<{ of: string; title: string }>() // the focused one
  if (over && over.of !== now.href) setOver(undefined)
  if (spine && spine.of !== now.href) setSpine(undefined)
  let from = over?.at
  if (focusOn !== undefined) from = spineOf(focusOn)
  const dims: Hover = to => ({
    ...(to !== undefined && {
      onMouseEnter: () => setOver({ of: now.href, at: to }),
      onFocus: () => setOver({ of: now.href, at: to }),
    }),
    onMouseLeave: () => setOver(undefined),
    onBlur: () => setOver(undefined),
  })
  const closing = (n: number) => from !== undefined && n > from

  const [menu, setMenu] = useState<{ title: string; items: DeskAct[]; near?: DOMRect }>()
  const refuse = (why: string) => unavailable(why, 'idle')

  const id = useId()
  const drawn = () => document.getElementById(id)
  const pane = () => drawn()?.querySelector<HTMLElement>('[data-desk-detail]') ?? undefined
  const rowEl = (key?: string) =>
    [...(drawn()?.querySelectorAll<HTMLElement>('[data-page-block="list"] [data-column-row]') ?? [])].find(
      el => el.dataset.columnRow === key,
    )
  const field = () => drawn()?.querySelector<HTMLInputElement>('[data-page-block="list"] [data-find] input')

  // The column that last had the keys, and whether the content just entered may still hand the focus to its main action.
  const stood = useRef<{ href: string; at: number }>(undefined)
  const returned = useRef(false)
  const awaits = useRef(false)
  const landed = useRef<HTMLElement>(undefined) // the main action that got the focus, until a key, a press or a scroll
  const stopOf = (box: HTMLElement) =>
    drawnOf(box, [...(returned.current && now.deeper ? [now.deeper] : []), ...(now.main ?? [])])
  const land = (el?: HTMLElement) => {
    el?.focus(FOCUS)
    if (el && el !== pane()) el.scrollIntoView?.({ block: 'nearest' })
  }
  const focusNow = useEffectEvent(() => {
    const held = document.activeElement
    const free = !held || held === document.body || !!strip.current?.contains(held)
    if (!keys || !free || overlayOpen()) return
    if (!inside) return rowEl(row?.key)?.focus(FOCUS)
    const box = pane()
    if (!box || box.contains(held)) return
    const main = stopOf(box)
    awaits.current = !!now.main && !main
    landed.current = main
    land(main ?? box)
  })
  useLayoutEffect(() => {
    const was = stood.current
    if (was?.href !== now.href) {
      returned.current = !!was && was.at > at
      stood.current = { href: now.href, at }
    }
    focusNow()
  }, [now.href, at])
  // A main action drawn late takes the focus from the content, unless a key or a press came first; what is drawn above
  // it later does not push it out of sight.
  const lateMain = useEffectEvent(() => {
    const box = pane()
    if (landed.current && !landed.current.isConnected) return focusNow()
    if (landed.current && landed.current === document.activeElement)
      landed.current.scrollIntoView?.({ block: 'nearest' })
    if (!awaits.current || !box || document.activeElement !== box || overlayOpen()) return
    const main = stopOf(box)
    if (!main) return
    awaits.current = false
    landed.current = main
    land(main)
  })
  const settles = inside && !!now.main
  useEffect(() => {
    if (!settles || !keys) return
    const rest = () => (landed.current = undefined)
    const stop = () => {
      awaits.current = false
      rest()
    }
    addEventListener('keydown', stop, true)
    addEventListener('pointerdown', stop, true)
    addEventListener('wheel', rest, { capture: true, passive: true })
    return () => {
      removeEventListener('keydown', stop, true)
      removeEventListener('pointerdown', stop, true)
      removeEventListener('wheel', rest, true)
    }
  }, [settles, keys, now.href])
  // A picked row that is drawn late takes the focus back from the one, or the empty column, that stood in for it.
  const follow = useEffectEvent(() => {
    const held = document.activeElement
    if (held === document.body || held?.matches('[data-column-row], [data-column]')) focusNow()
  })
  useLayoutEffect(() => follow(), [row?.key])
  // The list and the gallery place the picked row apart.
  const grid = useRef(now.grid)
  const turned = useEffectEvent(() => rowEl(row?.key)?.scrollIntoView?.({ block: 'nearest' }))
  useLayoutEffect(() => {
    if (grid.current !== now.grid && at === 0) turned()
    grid.current = now.grid
  }, [now.grid, at])
  // A grid scrolled before the strip was measured stood narrower.
  const measured = width > 0
  const settled = useEffectEvent(() => {
    if (measured && now.grid) turned()
  })
  useLayoutEffect(() => settled(), [measured])

  const open = (r: ColumnRow) => {
    if (r.away) return r.away()
    if (keys && r.href !== now.href) onGo(r.href)
  }
  const back = () => {
    if (spine !== undefined) return focusBack()
    if (widened) return setWide(undefined)
    if ((pinned || at === 0) && leaveHeld()) return
    if (pinned) return backToPin(pinned)
    const to = at > 0 ? columns[at - 1] : home
    onGo(to.href, true)
  }
  const focusBack = () => (inside ? pane() : rowEl(row?.key))?.focus(FOCUS)
  // A waiting key or an armed button takes the first Esc.
  const escape = () => {
    const box = drawn()
    const took = !!box && disarmDrawn(box)
    if (waiting) return waiting.wait?.drop()
    if (!took) back()
  }
  const pick = (key: string) => {
    if (key !== picked) onPick(now.id, key)
  }
  const atEdge = () => edge(inside ? document.activeElement : (rowEl(row?.key) ?? document.activeElement))
  const step = (d: 1 | -1, stay = false) => {
    if (inside) {
      const box = pane()
      if (!box || !stepDesk(box, d)) atEdge()
      return
    }
    const next = rows[Math.min(rows.length - 1, Math.max(0, rows.findIndex(r => r === row) + d))]
    if (!next || next === row) atEdge()
    if (!next) return
    pick(next.key)
    const el = rowEl(next.key)
    if (!stay) el?.focus(FOCUS)
    el?.scrollIntoView?.({ block: 'nearest' })
  }
  // An arrow goes to the nearest thing on its side of the column that has the keys, or of a focused spine.
  const go = (code: string) => {
    const focusNear = (from: Element | undefined, all: string) => {
      const next = from && nearest(from, visible(all, drawn()?.closest('[data-desk]') ?? document), code)
      if (!next) return edge(from ?? document.activeElement)
      next.focus(FOCUS)
      next.scrollIntoView?.({ block: 'nearest' })
    }
    if (spine !== undefined) return focusNear(document.activeElement ?? undefined, '[data-spine]')
    if (inside) {
      const box = pane()
      if (!box || !pickDesk(box, code)) atEdge()
    } else if (now.grid) focusNear(rowEl(row?.key), '[data-page-block="list"] [data-column-row]')
    else if (code === 'ArrowUp' || code === 'ArrowDown') step(code === 'ArrowDown' ? 1 : -1)
    else atEdge()
  }
  // What each marked row of the content says of itself; `relabelled` counts the changes of the focused one.
  const [facts] = useState(() => new WeakMap<HTMLElement, RecordRow>())
  const [relabelled, setRelabelled] = useState(0)
  const [marks] = useState((): RecordRowsApi => {
    const turn = () => setRelabelled(n => n + 1)
    const set = (el: HTMLElement, row: RecordRow) => {
      const was = facts.get(el)
      facts.set(el, row)
      if (el === document.activeElement && was?.label !== row.label) turn()
    }
    return { set, turn }
  })
  const markOf = (el: Element | null) => (el instanceof HTMLElement ? facts.get(el) : undefined)
  const actions = () => {
    const box = inside ? pane() : undefined
    const held = document.activeElement
    if (inHead(held)) return refuse('No actions here')
    const item = box?.contains(held) ? (recordRowOf(held) ?? held?.closest<HTMLElement>(ITEM)) : undefined
    const own = item && box?.contains(item) ? rowActsOf(item) : undefined
    const { enter, label = '', acts: typed = [] } = (item && facts.get(item)) ?? {}
    // A row that lists its values has Enter's next one among them.
    const choices = typed.some(a => a.checked !== undefined)
    const all = [...(enter && !choices ? [{ label, onSelect: enter }] : []), ...typed, ...(own?.acts ?? [])]
    const acts = now.acts ?? []
    const items = [...all.filter((a, n) => ![...all.slice(0, n), ...acts].some(x => x.label === a.label)), ...acts]
    if (!items.length) return refuse('No actions here')
    const near = (item ?? rowEl(row?.key))?.getBoundingClientRect()
    const title = own?.name || (now.actsOf ?? (inside ? now.title : (row?.title ?? now.title)))
    setMenu({ title, items, near })
  }
  const find = () => {
    field()?.focus(FOCUS)
    field()?.select()
  }

  const widen = () => {
    if (widened) return setWide(undefined)
    setWide({ href: end.href, entered: at === last })
    if (at !== last) onGo(end.href)
  }
  const letters: ColumnKey[] = [
    ...(now.keys ?? []),
    ...(widenable ? [{ letter: 'o', label: widened ? 'fold back' : 'widen', hint: true, run: widen }] : []),
  ]
  const pressKey = (k: ColumnKey) => {
    const said = k.run()
    if (typeof said === 'string') refuse(said)
    else if (said) askAgain(said.text, said.tone)
  }

  // What the waiting key acts on: the button with its cap, else the spine of the column its actions are of.
  useLayoutEffect(() => {
    if (!waiting) return
    const box = drawn()
    const spines = [...(strip.current?.querySelectorAll<HTMLElement>('[data-spine]') ?? [])]
    const el = (box && haltButton(box)) ?? spines.find(x => x.dataset.spine === now.actsOf)
    el?.setAttribute('data-waits', 'fail')
    return () => el?.removeAttribute('data-waits')
  })
  const dropWait = useEffectEvent(() => waiting?.wait?.drop())
  useEffect(() => {
    if (!waits) return
    const away = (e: PointerEvent) => {
      if (!(e.target instanceof Element) || !e.target.closest('[data-desk] footer, [data-waits]')) dropWait()
    }
    // `disarmDrawn` finds the frame by its `data-armed`.
    const drop = (e: Event) => {
      if (e.target !== frame.current) return
      e.preventDefault()
      dropWait()
    }
    const el = frame.current
    el?.addEventListener('disarm', drop)
    document.addEventListener('pointerdown', away)
    return () => {
      el?.removeEventListener('disarm', drop)
      document.removeEventListener('pointerdown', away)
    }
  }, [waits])
  const enterMark = () => {
    const mark = inside && markOf(document.activeElement)
    if (!mark) return false
    if (mark.enter) mark.enter()
    else actions()
  }
  const deskKeys: DeskKey[] = [
    ...['ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight'].map((code): DeskKey => ({ code, run: () => go(code) })),
    { code: 'KeyJ', run: () => step(1) },
    { code: 'KeyK', run: () => step(-1) },
    { code: 'Enter', run: () => (!inside && row ? open(row) : enterMark()) },
    { code: 'Escape', once: true, run: escape },
    { code: 'Space', run: actions },
    ...(now.find ? [{ code: 'Slash', once: true, run: find }] : []),
    ...letters.map((k): DeskKey => ({ code: codeOf(k.letter), once: true, run: () => pressKey(k) })),
  ]
  useDeskKeys(deskKeys, keys)

  // In the search ↑↓ move the row, Enter keeps the words, Esc drops them; in a content's field Esc leaves it.
  const onField = (e: KeyboardEvent<HTMLElement>) => {
    const el = e.target
    if (e.defaultPrevented || !(el instanceof HTMLElement) || !el.matches('input, textarea, select')) return
    if (el.closest('[data-find]') && now.find) {
      const d = { ArrowDown: 1, ArrowUp: -1 }[e.key]
      if (d) step(d > 0 ? 1 : -1, true)
      else if (e.key === 'Escape' && now.find.q) now.find.setQ('')
      else if (e.key === 'Enter' || e.key === 'Escape') focusBack()
      else return
      e.preventDefault()
    } else if (e.key === 'Escape') {
      e.preventDefault()
      const to = recordRowOf(el) ?? pane()
      to?.focus(FOCUS)
    }
  }

  // What the focus can do: write in a field, in a content move at all and press what it stands on; `drops`: its row
  // waits for a second press.
  type Spot = { writes: boolean; moves: boolean; drops: boolean; head: boolean; presses: string; armed?: Tone }
  const [spot, setSpot] = useState<Spot>({ writes: false, moves: false, drops: false, head: false, presses: '' })
  const look = useEffectEvent(() => {
    const box = pane()
    const held = document.activeElement
    const writes = typingIn(held) && !!drawn()?.contains(held) && !held?.matches(TOGGLE)
    const body = box?.querySelector('[data-desk-body]')
    const scrolls = !!body && body.scrollHeight > body.clientHeight + 1
    const moves = inside && !!box && (scrolls || visible(FOCUSABLE, box).length > 0)
    const on = inside && held instanceof HTMLElement && held.matches(PRESSES) && !!box?.contains(held)
    const mark = inside ? markOf(held) : undefined
    let presses = mark ? (mark.label ?? 'actions') : ''
    if (on) presses = now.main ? pressName(held) : 'open'
    const drops = !!mark && !!held?.querySelector('[data-armed]')
    const head = inHead(held) && !!panes.current?.contains(held)
    const next = { writes, moves, drops, head, presses, armed: on ? armedToneOf(held) : undefined }
    // A focus move looks twice before a render: at the row it leaves and at the one it enters.
    setSpot(was =>
      next.writes === was.writes &&
      next.moves === was.moves &&
      next.drops === was.drops &&
      next.head === was.head &&
      next.presses === was.presses &&
      next.armed === was.armed
        ? was
        : next,
    )
  })
  useEffect(() => {
    const box = panes.current
    if (!box || !keys) return
    const onFocus = () => look()
    const frame = requestAnimationFrame(onFocus)
    const seen = new MutationObserver(() => {
      lateMain()
      look()
    })
    seen.observe(box, { childList: true, subtree: true, attributeFilter: ['data-armed', 'aria-disabled'] })
    box.addEventListener('focusin', onFocus)
    box.addEventListener('focusout', onFocus)
    return () => {
      cancelAnimationFrame(frame)
      seen.disconnect()
      box.removeEventListener('focusin', onFocus)
      box.removeEventListener('focusout', onFocus)
    }
  }, [keys, inside, now.href])

  useEffect(() => {
    const frame = requestAnimationFrame(() => look())
    return () => cancelAnimationFrame(frame)
  }, [relabelled])

  // The focus in a shown content opens it; a frame around it holds the focus itself.
  const enterContent = (e: FocusEvent) => {
    if (inside || columns[last].rows || !columns[last].href || !keys) return
    if (e.target instanceof HTMLElement && e.target.dataset.pageBlock) return
    onGo(columns[last].href)
  }

  // A column drawn before and after a move slides from its old place, with what stands beside it; one that stands alone,
  // is widened or takes its place, from where the last column stood.
  const calm = useReducedMotion()
  const places = useRef<{ of: string; left: Map<string, number>; alone: boolean; last: number }>(undefined)
  useLayoutEffect(() => {
    const box = panes.current
    if (!box || !width) return
    const shownNow = [...box.children].filter((el): el is HTMLElement => el instanceof HTMLElement)
    const left = new Map(shownNow.map((el, n) => [columns[whole + n]?.id ?? '', el.offsetLeft + box.offsetLeft]))
    const was = places.current
    const edgeNow = [...left.values()].at(-1) ?? 0
    places.current = { of: now.href, left, alone, last: edgeNow }
    if (!was || (was.of === now.href && was.alone === alone) || calm) return
    const shared = [...left].find(([id]) => was.left.has(id))
    const turned = alone || was.alone ? was.last - edgeNow : 0
    const d = shared ? (was.left.get(shared[0]) ?? 0) - shared[1] : turned
    if (!d) return
    for (const el of shownNow)
      el.animate?.([{ transform: `translateX(${d}px)` }, { transform: 'none' }], {
        duration: SLIDE_MS,
        easing: 'ease-out',
      })
  })

  const openKeys = useContext(KeyListContext)
  const context = useContext(WalkContext)
  const walk = keys ? context : null
  const crew = useHasCrew()
  const focused = useFocusedBlock()
  const before = at > 0 && !pinned ? columns[at - 1].title : root.label
  const foldLabel = widened ? 'fold back' : before
  const backLabel = spot.drops ? 'drop' : foldLabel
  const escLabel = waiting ? 'cancel' : backLabel
  const again = waiting && `Press ${waiting.letter} again`
  const hints = (): (DeskHint | false)[] => {
    const all: DeskHint = { keys: '?', label: 'keys', onPress: openKeys }
    if (spine !== undefined)
      return [
        { keys: '⏎', label: 'back to ' + spine.title, tone: 'accent', keep: true },
        { keys: 'esc', label: now.title, keep: true, onPress: focusBack },
        all,
      ]
    if (spot.writes) {
      const clears = !inside && !!now.find?.q
      return [
        !inside && rows.length > 1 && { keys: '↑↓', label: 'move', keep: true },
        {
          keys: 'esc',
          label: clears ? 'clear' : 'leave the field',
          keep: true,
          onPress: clears ? undefined : focusBack,
        },
      ]
    }
    const press: DeskHint | false = inside &&
      !!spot.presses && {
        keys: '⏎',
        label: spot.presses,
        keep: true,
        tone: spot.armed ?? (now.main ? 'accent' : undefined),
      }
    return [
      spot.head && !inside && { keys: '⏎', label: 'press', keep: true, tone: 'accent' },
      !!now.main && press,
      !inside &&
        !spot.head &&
        !!row && {
          keys: '⏎',
          label: row.label ?? row.title,
          tone: 'accent',
          keep: true,
          beside: !row.away || row.beside,
          onPress: () => open(row),
        },
      { keys: 'esc', label: escLabel, keep: true, onPress: escape },
      (inside ? spot.moves : rows.length > 1) && {
        keys: inside || now.grid ? '←↑↓→' : '↑↓',
        label: 'move',
        keep: true,
        onPress: () => step(1),
      },
      !now.main && press,
      !!waiting?.wait && {
        keys: waiting.letter,
        label: waiting.wait.confirm,
        tone: 'fail',
        keep: true,
        onPress: () => pressKey(waiting),
      },
      !!now.find && { keys: '/', label: now.find.q ? `find: ${now.find.q}` : 'find', onPress: find },
      ...letters
        .filter(k => k.hint && k.label !== spot.presses.toLowerCase())
        .map((k): DeskHint => ({ keys: k.cap ?? k.letter, label: k.label, onPress: () => pressKey(k) })),
      !spot.head &&
        (!!now.acts?.length || (!!now.marks && spot.presses !== '')) && {
          keys: 'space',
          label: 'actions',
          keep: true,
          onPress: actions,
        },
      all,
    ]
  }
  const other = keys && focused && (focused.framed || (focused.block !== 'list' && focused.block !== 'record'))
  const shown = (other ? blockKeys(focused, crew) : hints()).filter(h => !!h)
  const escKeys = walk?.on && !waiting ? [...shown.filter(h => h.keys !== 'esc'), walkEsc(walk)] : shown
  const echo = useKeyEcho()
  const away = keys && !!focused && focused.block !== 'list' && focused.block !== 'record'
  // Flashes the column that takes the keys.
  useEffect(() => {
    if (!keys || away) return
    return litWhenDrawn(() => panes.current?.querySelector('[data-on]'))
  }, [keys, away, at, now.id])

  const spines = [
    { title: root.label, href: root.href, n: -1 },
    ...columns.slice(0, whole).map((c, n) => ({ title: c.title, href: c.href, n })),
  ]
  return (
    <section
      ref={frame}
      aria-label="Columns"
      data-desk
      data-armed={waits || undefined}
      data-away={away || undefined}
      className="flex min-h-72 min-w-0 flex-1 flex-col gap-2 bg-bg px-3 pt-3 font-mono text-body"
    >
      <div ref={strip} className="relative flex min-h-0 flex-1 gap-3">
        {spines.map(s => (
          <Spine
            key={s.n}
            title={s.title}
            href={s.href}
            cap={pinned ? s.n === -1 : !inside && s.n === at - 1}
            closing={closing(s.n)}
            dims={{
              ...dims(s.n),
              onFocus: () => {
                setOver({ of: now.href, at: s.n })
                setSpine({ of: now.href, title: s.title })
              },
              onBlur: () => {
                setOver(undefined)
                setSpine(undefined)
              },
            }}
            onOpen={() => {
              if (!keys) return
              if (pinned && s.n === -1) backToPin(pinned)
              else onGo(s.href, s.n === at - 1)
            }}
          />
        ))}
        <div ref={panes} id={id} className="relative -mx-2 flex min-w-0 flex-1 gap-3 overflow-x-clip px-2">
          {columns.slice(whole).map((c, k) => {
            const n = whole + k
            const record = n === last && last > 0
            const lists = n === list ? 'list' : undefined
            return (
              <Pane
                key={c.id}
                column={c}
                marks={marks}
                role={record ? 'record' : lists}
                hot={n === at && spine === undefined}
                keep={keys}
                picked={n === at ? row?.key : picks[c.id]}
                closing={closing(n)}
                style={record ? undefined : { width: `${sized[n].rem ?? LIST}rem` }}
                dimsOf={r => (n < at && r.key !== picks[c.id] ? dims(n) : undefined)}
                onPick={n === at ? key => key !== row?.key && pick(key) : undefined}
                onOpen={open}
                onMenu={n === at ? actions : undefined}
                onEnter={record ? enterContent : undefined}
                onField={onField}
              />
            )
          })}
        </div>
      </div>
      <DeskFooter
        block={other ? focused.name : now.name}
        keys={walk ? [...escKeys, topHint(walk)] : escKeys}
        mark={walk ? walkHint(walk) : undefined}
        echo={keys ? echo : undefined}
        say={again ? { text: again, tone: 'fail' } : undefined}
        again={again}
        onKeys={openKeys}
      />
      {menu && (
        <DeskMenu
          title={menu.title}
          items={menu.items}
          near={menu.near}
          kept={['j', 'k', ...letters.map(k => k.letter)].join('')}
          onClose={() => setMenu(undefined)}
          onBlocked={refuse}
        />
      )}
    </section>
  )
}
