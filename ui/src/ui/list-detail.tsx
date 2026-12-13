import clsx from 'clsx'
import { createContext, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'

import { splitHash } from '../lib/hash'
import { useAnchor, usePanel } from '../lib/route'
import { noteUpdate } from '../lib/update-trail'

type Pick = {
  picked: string
  pickHref?: (anchor: string) => string // unset below @5xl, where no record column is drawn
  register: (anchor: string) => () => void
}

const PickContext = createContext<Pick | null>(null)

const INTERACTIVE = 'a, button, input, textarea, [role="menuitem"], [role="link"]'

// The picked row: an accent bar on its left edge and a tint, with no layout shift.
export const PICKED = 'shadow-[inset_2px_0_0_var(--color-accent)] bg-hover/60'

// The line a record head shows on its right beside a ListDetail.
export function PickHint() {
  return <span className="text-[11.5px] whitespace-nowrap text-mute">↑↓ move · Esc clears</span>
}

const hashOf = (anchor: string) => '#' + splitHash(location.hash)[0] + (anchor ? '#' + anchor : '')

// Whether the row `anchor` is the picked one; also tells the list the row exists, so a vanished one reads as gone.
export function usePick(anchor: string): boolean {
  const ctx = useContext(PickContext)
  const register = ctx?.register
  useEffect(() => register?.(anchor), [register, anchor])
  return !!ctx?.pickHref && ctx.picked === anchor
}

// Where a row's link goes: the pick of its anchor inside a ListDetail, else `fallback`.
export function usePickHref(anchor: string, fallback: string): string {
  const ctx = useContext(PickContext)
  return ctx?.pickHref ? ctx.pickHref(anchor) : fallback
}

// False in the panel and below @5xl, where no record column is drawn and nothing picks.
export const useInListDetail = () => !!useContext(PickContext)?.pickHref

// A record list with its record beside it: children only in the panel; at wide the full width until a row is picked,
// then a 34rem column from @5xl beside `detail(anchor, gone)`. The pick is the hash anchor; `fixed` stands in for it.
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
  const [split, setSplit] = useState(true)
  const node = !panel && split && anchor ? detail(anchor, gone) : undefined
  const picked = node ? anchor : ''
  const sized = !panel && !fixed
  const measured = useRef(true)
  useEffect(() => {
    const el = root.current
    if (!sized || !el || typeof ResizeObserver === 'undefined') return
    const rem = parseFloat(getComputedStyle(document.documentElement).fontSize) || 16
    const ro = new ResizeObserver(([entry]) => {
      const next = entry.contentRect.width >= 64 * rem
      if (next !== measured.current) noteUpdate('ListDetail.split')
      measured.current = next
      setSplit(next)
    })
    ro.observe(el)
    return () => ro.disconnect()
  }, [sized])
  const ctx = useMemo<Pick>(
    () => ({ picked, pickHref: split ? hashOf : undefined, register }),
    [picked, split, register],
  )

  const keyed = !panel && !fixed && !!picked && split
  useEffect(() => {
    if (!keyed) return
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return
      if (e.target instanceof HTMLElement && e.target.matches('input, textarea, [contenteditable]')) return
      if (e.key === 'Escape') {
        location.replace(hashOf(''))
        return
      }
      let step = 0
      if (e.key === 'ArrowDown') step = 1
      else if (e.key === 'ArrowUp') step = -1
      if (!step || !root.current) return
      const rows = [...root.current.querySelectorAll<HTMLElement>('[data-pick]')]
      const at = rows.findIndex(r => r.dataset.pick === picked)
      const next = rows[at + step]
      if (at < 0 || !next?.dataset.pick) return
      e.preventDefault()
      location.replace(hashOf(next.dataset.pick))
      next.scrollIntoView({ block: 'nearest' })
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [keyed, picked])

  const clicks = !panel && !fixed && split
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
        <div className={clsx('min-w-0', node && 'grid items-start gap-3 @5xl:grid-cols-[34rem_minmax(0,1fr)]')}>
          <div className={clsx('min-w-0', node && '@5xl:max-h-[calc(100dvh-10rem)] @5xl:overflow-y-auto')}>
            {children}
          </div>
          {node && (
            <div className="card hidden max-h-[calc(100dvh-10rem)] min-w-0 overflow-y-auto @5xl:block">{node}</div>
          )}
        </div>
      </div>
    </PickContext.Provider>
  )
}
