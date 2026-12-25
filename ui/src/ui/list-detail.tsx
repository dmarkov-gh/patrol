import clsx from 'clsx'
import { createContext, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'

import { splitHash } from '../lib/hash'
import { useAnchor, usePanel } from '../lib/route'
import { noteUpdate } from '../lib/update-trail'
import { focusRow } from './peek'

type Pick = {
  picked: string
  register: (anchor: string) => () => void
}

// Null in Lookout, where no record column is drawn and nothing picks.
const PickContext = createContext<Pick | null>(null)

const INTERACTIVE = 'a, button, input, textarea, [role="menuitem"], [role="link"]'

// The picked row: an accent bar on its left edge and a tint, with no layout shift.
export const PICKED = 'shadow-[inset_2px_0_0_var(--color-accent)] bg-hover/60'

// The line a record head shows on its right beside a ListDetail.
export function PickHint() {
  return <span className="text-meta whitespace-nowrap text-mute">↑↓ move · Esc clears</span>
}

const hashOf = (anchor: string) => '#' + splitHash(location.hash)[0] + (anchor ? '#' + anchor : '')

// Whether the row `anchor` is the picked one; also tells the list the row exists, so a vanished one reads as gone.
export function usePick(anchor: string): boolean {
  const ctx = useContext(PickContext)
  const register = ctx?.register
  useEffect(() => register?.(anchor), [register, anchor])
  return ctx?.picked === anchor
}

// Where a row's link goes: the pick of its anchor inside a ListDetail, else `fallback`.
export const usePickHref = (anchor: string, fallback: string): string =>
  useContext(PickContext) ? hashOf(anchor) : fallback

export const useInListDetail = () => !!useContext(PickContext)

// Children only in Lookout; in Bridge a pick puts a 34rem list beside `detail(anchor, gone)`.
// The pick is the hash anchor; `fixed` stands in for it.
export function ListDetail({
  children,
  detail,
  fixed,
}: {
  children: ReactNode
  detail: (anchor: string, gone: boolean) => ReactNode | undefined
  fixed?: { anchor: string; gone?: boolean }
}) {
  const panel = usePanel()
  const hashAnchor = useAnchor()
  const anchor = fixed ? fixed.anchor : hashAnchor
  const [live, setLive] = useState<ReadonlySet<string>>(new Set())
  const [seen, setSeen] = useState<ReadonlySet<string>>(new Set())
  const root = useRef<HTMLDivElement>(null)
  const list = useRef<HTMLDivElement>(null)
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
  const ctx = useMemo<Pick>(() => ({ picked, register }), [picked, register])

  const keyed = !panel && !fixed && !!picked
  useEffect(() => {
    if (!keyed) return
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return
      if (e.target instanceof HTMLElement && e.target.matches('input, textarea, select, [contenteditable]')) return
      if (document.activeElement?.hasAttribute('data-framed')) return
      if (e.key === 'Escape') {
        e.preventDefault()
        location.replace(hashOf(''))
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
      const rows = [...root.current.querySelectorAll<HTMLElement>('[data-pick]')]
      const at = rows.findIndex(r => r.dataset.pick === picked)
      const next = rows[at + step]
      if (at < 0) return
      // Unprevented at either end, j/k would reach the shell and jump into the record column.
      if (letter) e.preventDefault()
      if (!next?.dataset.pick) return
      e.preventDefault()
      location.replace(hashOf(next.dataset.pick))
      next.scrollIntoView({ block: 'nearest' })
      if (!letter) return
      const row = next.matches('[data-list-row]') ? next : next.querySelector<HTMLElement>('[data-list-row]')
      if (row) focusRow(row, { preventScroll: true })
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [keyed, picked])

  const clicks = !panel && !fixed
  useEffect(() => {
    const el = root.current
    if (!clicks || !el) return
    const onClick = (e: MouseEvent) => {
      if (!(e.target instanceof Element) || e.target.closest(INTERACTIVE)) return
      const row = e.target.closest<HTMLElement>('[data-pick]')
      if (row?.dataset.pick) location.assign(hashOf(row.dataset.pick))
    }
    el.addEventListener('click', onClick)
    return () => el.removeEventListener('click', onClick)
  }, [clicks])

  if (panel) return <>{children}</>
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
