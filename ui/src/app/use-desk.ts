import { useContext, useEffect, useEffectEvent, useLayoutEffect, useRef, useState } from 'react'

import { keepPathRow, keepPicks, pathRow, picksOf, type DeskPick } from '../lib/desk-picks'
import { routeOf } from '../lib/hash'
import { usePersistent } from '../lib/store'
import { firstStop } from '../ui/desk-keys'
import { focusedBlock, frameBlock } from './blocks'
import {
  detailOf,
  elsewhere,
  flashPane,
  focusIn,
  focusRow,
  HEALTH_STOP,
  inOverlay,
  listRows,
  markedPane,
  MORE,
  offRows,
  rectOf,
  revealRow,
  rowOf,
} from './desk-list'
import { clearAnswer, edge, noAction } from './key-echo'
import { ANSWER_MS, WalkContext } from './walk'

import type { Tone } from '../lib/types'
import type { DeskItem, DeskPicking } from './desk-shell'
import type { DeskPlace } from './walk'

// The next row after `key` that waits for the user, from the top past the last one.
function nextYours(rows: DeskItem[], key: string): string | undefined {
  const at = rows.findIndex(r => r.key === key)
  return [...rows.slice(at + 1), ...rows.slice(0, Math.max(at, 0))].find(r => r.yours && r.key !== key)?.key
}

export const TABS = ['now', 'activity', 'diff'] as const
export type RecordTab = (typeof TABS)[number]

// Kept in the browser, or in the demo alone on the UI kit.
export function useDeskKept<T>(prefix: string, key: string, initial: T, kept: boolean): [T, (v: T) => void] {
  const own = useState(initial)
  const store = usePersistent(prefix + key, initial)
  return kept ? store : own
}

type Answered<R> = { mode: string; key: string; rows: R[]; ask?: string }
type Open = 'menu' | 'row' | 'ask' | 'commands'
type Said = { text: string; tone: Tone }

export type DeskArming = { armedFor: string; setArmedFor: (id: string) => void }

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
  off?: string // the picked stop that is no row
  leaveStop: () => void // hands the pick back to the row under `off`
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
  const [picked, setPicked] = useState<{ mode: string; key: string }>()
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
  // A picked Show more or Health leaves the row pick under it and no row current.
  const off = picked?.mode === mode ? picked.key : undefined
  const more = off?.startsWith(MORE) ? off.slice(MORE.length) : undefined
  const cur = off === undefined ? row : undefined
  const stop = off ?? row?.key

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
    if (offRows(key)) {
      setPicked({ mode, key })
      setAnswered(undefined)
      return landOnStop(key, reveal, stay)
    }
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
    if (next) pick(next, true, stay)
  }
  const leaveStop = () => {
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
    if (off !== undefined) return noAction()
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
    picking: { cur, more, health: off === HEALTH_STOP, hot, onPick: key => pick(key), onMenu: openMenu },
    more,
    off,
    leaveStop,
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
