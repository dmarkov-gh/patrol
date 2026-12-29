import clsx from 'clsx'
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react'

import { splitHash } from '../lib/hash'
import { href, useAnchor, usePanel } from '../lib/route'
import { noteUpdate } from '../lib/update-trail'
import { firstStop, useDeskLevel, useRecordRow } from './desk-keys'
import { focusRow } from './peek'

import type { MenuItem } from './menu'

// A list a desk draws in its record: `wide` while the record is widened, `end` the last control of its filter line.
export type ListDesk = { wide: boolean; end?: ReactNode }

type DeskList = {
  wide: boolean
  open: (anchor: string) => void
  drawn: (ready: boolean) => void // whether the record has its content
}

type Pick = {
  picked: string
  held: boolean // the picked row is in the list
  register: (anchor: string) => () => void
  base?: string // the address the picks are written on, else the current one
  desk?: DeskList
}

// Null in Lookout, where no record column is drawn and nothing picks.
const PickContext = createContext<Pick | null>(null)

const INTERACTIVE = 'a, button, input, textarea, [role="menuitem"], [role="link"]'

// The picked row: a tint, and outside Bridge's key signs an accent bar on its left edge, with no layout shift.
export const PICKED = 'shadow-[inset_2px_0_0_var(--color-accent)] in-data-key-cue:shadow-none bg-hover/60'

// The line a record head shows on its right beside a ListDetail; none in a desk, whose footer names the keys.
export function PickHint() {
  if (useContext(PickContext)?.desk) return null
  return <span className="text-meta whitespace-nowrap text-mute">↑↓ move · Esc clears</span>
}

const hashOf = (anchor: string, base = '#' + splitHash(location.hash)[0]) => base + (anchor ? '#' + anchor : '')

// Whether the row `anchor` is the picked one; also tells the list the row exists, so a vanished one reads as gone.
export function usePick(anchor: string): boolean {
  const ctx = useContext(PickContext)
  const register = ctx?.register
  useEffect(() => register?.(anchor), [register, anchor])
  return ctx?.picked === anchor
}

// Where a row's link goes: the pick of its anchor inside a ListDetail, else `fallback`.
export function usePickHref(anchor: string, fallback: string): string {
  const ctx = useContext(PickContext)
  return ctx ? hashOf(anchor, ctx.base) : fallback
}

// The props of the element of the row `anchor`, in a desk also a stop of its arrows with the actions `acts`; none
// outside a ListDetail or with no anchor.
export function usePickRow(anchor?: string, acts?: MenuItem[]) {
  const ctx = useContext(PickContext)
  const desk = ctx?.desk
  const mark = useRecordRow({ enter: () => anchor && desk?.open(anchor), label: 'open', acts })
  if (!ctx || !anchor) return {}
  if (!desk) return { 'data-pick': anchor }
  const into = !ctx.held || ctx.picked === anchor
  return { 'data-pick': anchor, ...mark, 'data-desk-into': into ? '' : undefined }
}

export const useInListDetail = () => !!useContext(PickContext)

// The desk that draws this list, null on a page: `beside` while a record stands on its right.
export function useListDesk(): { wide: boolean; beside: boolean } | null {
  const ctx = useContext(PickContext)
  return ctx?.desk ? { wide: ctx.desk.wide, beside: !!ctx.picked } : null
}

// Tells the list in a desk whether its record has its content, whose first stop then takes the focus.
export function useRecordDrawn(ready: boolean) {
  const drawn = useContext(PickContext)?.desk?.drawn
  useLayoutEffect(() => {
    drawn?.(ready)
    return () => drawn?.(false)
  }, [drawn, ready])
}

const rowsIn = (list: HTMLElement | null) => [...(list?.querySelectorAll<HTMLElement>('[data-pick]') ?? [])]

function focusShown(el?: HTMLElement) {
  el?.focus({ preventScroll: true })
  el?.scrollIntoView?.({ block: 'nearest' })
}

// Hands the focus of a row that leaves the list to the one now at its place, once an emptied list has rows again.
function useHeldFocus(list: { readonly current: HTMLElement | null }, on: boolean) {
  const held = useRef<{ row: HTMLElement; at: number }>(undefined)
  useEffect(() => {
    const el = list.current
    if (!on || !el) return
    const take = (e: FocusEvent) => {
      const row = e.target instanceof Element ? e.target.closest<HTMLElement>('[data-pick]') : null
      // A box that took a lost focus over leaves the row held.
      if (!row && e.target instanceof Element && e.target.hasAttribute('data-focus-held')) return
      held.current = row && el.contains(row) ? { row, at: rowsIn(el).indexOf(row) } : undefined
    }
    // A row being removed may blur first; one still drawn after that was left.
    const drop = () =>
      queueMicrotask(() => {
        if (!el.contains(document.activeElement) && held.current?.row.isConnected) held.current = undefined
      })
    document.addEventListener('focusin', take)
    el.addEventListener('focusout', drop)
    return () => {
      document.removeEventListener('focusin', take)
      el.removeEventListener('focusout', drop)
    }
  }, [list, on])
  useLayoutEffect(() => {
    const was = held.current
    if (!was) return
    const rows = rowsIn(list.current)
    const at = rows.indexOf(was.row)
    if (at >= 0) was.at = at
    if (was.row.isConnected) return
    const on = document.activeElement
    const loose = on === document.body || !!on?.hasAttribute('data-focus-held')
    if (loose && !rows.length) return
    held.current = undefined
    if (loose) focusShown(rows[Math.min(was.at, rows.length - 1)])
  })
}

// Children only in Lookout; in Bridge a pick, the hash anchor or `fixed`, puts a 34rem list beside `detail(anchor, gone)`.
// `route` is the address picks are written on. In a `desk` both columns scroll inside its record and take its keys.
export function ListDetail({
  children,
  detail,
  fixed,
  desk,
  route,
}: {
  children: ReactNode
  detail: (anchor: string, gone: boolean) => ReactNode | undefined
  fixed?: { anchor: string; gone?: boolean }
  desk?: ListDesk
  route?: string[]
}) {
  const panel = usePanel()
  const hashAnchor = useAnchor()
  const anchor = fixed ? fixed.anchor : hashAnchor
  const [live, setLive] = useState<ReadonlySet<string>>(new Set())
  const [seen, setSeen] = useState<ReadonlySet<string>>(new Set())
  const root = useRef<HTMLDivElement>(null)
  const list = useRef<HTMLDivElement>(null)
  const record = useRef<HTMLDivElement>(null)
  const register = useMemo(
    () => (a: string) => {
      noteUpdate('ListDetail.register')
      setSeen(s => (s.has(a) ? s : new Set(s).add(a)))
      setLive(s => new Set(s).add(a))
      return () => {
        noteUpdate('ListDetail.register')
        setLive(s => {
          const n = new Set(s)
          n.delete(a)
          return n
        })
      }
    },
    [],
  )
  const gone = fixed ? !!fixed.gone : !!anchor && seen.has(anchor) && !live.has(anchor)
  const node = !panel && anchor ? detail(anchor, gone) : undefined
  const picked = node ? anchor : ''
  const held = !!picked && live.has(picked)
  const base = route && href(...route)
  const still = !!fixed // no pick of its own to write
  const inDesk = !!desk
  const wide = !!desk?.wide

  const entering = useRef('') // the pick whose record takes the focus once drawn
  const ready = useRef(false)
  // The record's first stop takes the focus over from its box.
  const settle = useCallback(() => {
    const box = record.current
    if (box && ready.current && document.activeElement === box) firstStop(box)?.focus({ preventScroll: true })
  }, [])
  const drawn = useCallback(
    (now: boolean) => {
      ready.current = now
      settle()
    },
    [settle],
  )
  const enterRecord = useCallback(() => {
    entering.current = ''
    record.current?.focus({ preventScroll: true })
    settle()
  }, [settle])
  const open = useCallback(
    (to: string) => {
      if (to === picked) return enterRecord()
      if (still) return
      entering.current = to
      location.assign(hashOf(to, base))
    },
    [picked, still, base, enterRecord],
  )
  const ctx = useMemo<Pick>(
    () => ({ picked, held, register, base, desk: inDesk ? { wide, open, drawn } : undefined }),
    [picked, held, register, base, inDesk, wide, open, drawn],
  )

  const pickedRow = () => rowsIn(list.current).find(r => r.dataset.pick === picked)
  const show = useEffectEvent(() => {
    const row = pickedRow()
    row?.scrollIntoView?.({ block: 'nearest' })
    // A link to a record with no row redraws the desk and leaves the focus nowhere.
    const lost = !still && !row && document.activeElement === document.body
    if (entering.current === picked || lost) enterRecord()
  })
  useLayoutEffect(() => {
    if (picked && inDesk) show()
  }, [picked, inDesk])
  const level = useDeskLevel(
    desk && node
      ? {
          changed: false,
          to: 'close record',
          row: () => (list.current?.contains(document.activeElement) ? undefined : pickedRow()),
          close: () => {
            const row = pickedRow() ?? rowsIn(list.current).at(0)
            if (!still) location.replace(hashOf('', base))
            focusShown(row)
          },
        }
      : undefined,
  )
  useHeldFocus(list, inDesk && !panel)

  const keyed = !panel && !still && !inDesk && !!picked
  useEffect(() => {
    if (!keyed) return
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return
      if (e.target instanceof HTMLElement && e.target.matches('input, textarea, select, [contenteditable]')) return
      if (document.activeElement?.hasAttribute('data-framed')) return
      if (e.key === 'Escape') {
        e.preventDefault()
        location.replace(hashOf('', base))
        return
      }
      const letter = e.code === 'KeyJ' || e.code === 'KeyK'
      if (letter && document.querySelector('[role="dialog"], [role="menu"]')) return
      let step = 0
      if (e.key === 'ArrowDown' || e.code === 'KeyJ') step = 1
      else if (e.key === 'ArrowUp' || e.code === 'KeyK') step = -1
      if (!step || !root.current) return
      // The arrows move the pick from the list alone: a control elsewhere keeps the page's.
      const on = document.activeElement
      if (!letter && on && on !== document.body && !list.current?.contains(on)) return
      const rows = rowsIn(root.current)
      const at = rows.findIndex(r => r.dataset.pick === picked)
      const next = rows[at + step]
      if (at < 0) return
      // Unprevented at either end, j/k would reach the shell and jump into the record column.
      if (letter) e.preventDefault()
      if (!next?.dataset.pick) return
      e.preventDefault()
      location.replace(hashOf(next.dataset.pick, base))
      next.scrollIntoView({ block: 'nearest' })
      if (!letter) return
      const row = next.matches('[data-list-row]') ? next : next.querySelector<HTMLElement>('[data-list-row]')
      if (row) focusRow(row, { preventScroll: true })
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [keyed, picked, base])

  const clicks = !panel && !still
  // In a desk a row's own link opens the record as Enter does.
  const onClick = useEffectEvent((e: MouseEvent) => {
    if (!(e.target instanceof Element)) return
    const to = e.target.closest<HTMLElement>('[data-pick]')?.dataset.pick
    const control = e.target.closest(INTERACTIVE)
    const own = inDesk && !!control?.matches('a[data-list-row]') && !(e.metaKey || e.ctrlKey || e.shiftKey)
    if (!to || (control && !own)) return
    if (!inDesk) return location.assign(hashOf(to, base))
    e.preventDefault()
    open(to)
  })
  // A passive effect runs after the rows show, and a click in between is lost.
  useLayoutEffect(() => {
    const el = list.current
    if (!clicks || !el) return
    const press = (e: MouseEvent) => onClick(e)
    el.addEventListener('click', press)
    return () => el.removeEventListener('click', press)
  }, [clicks])

  if (panel) return <>{children}</>
  if (desk)
    return (
      <PickContext.Provider value={ctx}>
        <div {...level} className="flex min-h-0 flex-1 overflow-hidden border-t border-line">
          <div
            ref={list}
            data-desk-body
            className={clsx(
              '@container min-h-0 overflow-y-auto',
              node
                ? ['flex-none border-r border-line', wide ? 'w-[25rem]' : 'w-[clamp(16.25rem,35%,25rem)]']
                : 'min-w-0 flex-1',
            )}
          >
            {children}
          </div>
          {node && (
            <div
              ref={record}
              data-desk-body
              tabIndex={-1}
              className="min-h-0 min-w-0 flex-1 overflow-y-auto px-2 pb-2 outline-none"
            >
              {node}
            </div>
          )}
        </div>
      </PickContext.Provider>
    )
  return (
    <PickContext.Provider value={ctx}>
      <div ref={root} className="@container min-w-0">
        <div className={clsx('min-w-0', node && 'grid grid-cols-[34rem_minmax(0,1fr)] items-start gap-3')}>
          <div
            ref={list}
            data-sub-block="List"
            className={clsx('min-w-0', node && 'max-h-[calc(100dvh-10rem)] overflow-y-auto')}
          >
            {children}
          </div>
          {node && (
            <div data-sub-block="Record" className="card max-h-[calc(100dvh-10rem)] min-w-0 overflow-y-auto">
              {node}
            </div>
          )}
        </div>
      </div>
    </PickContext.Provider>
  )
}
