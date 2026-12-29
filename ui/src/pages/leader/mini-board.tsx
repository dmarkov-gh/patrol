import clsx from 'clsx'
import { Check, Clock, Hand, Hourglass, Play, type LucideIcon } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'

import { href } from '../../lib/route'
import { LEADER_PAGE } from './leader'

import type { Tone } from '../../lib/types'
import type { StepperGroup } from './board'

// One fact of the mini board: a group's count and its note, shown on hover.
export type MiniRow = { id?: StepperGroup['id']; label: string; n: number; tone?: Tone; note?: string }

const GROUP_ICON: Record<StepperGroup['id'], LucideIcon> = {
  yours: Hand,
  work: Play,
  queued: Clock,
  landed: Hourglass,
  closed: Check,
}

export const capCount = (n: number): string => (n > 99 ? '99+' : String(n))

const GROUP_TONE: Record<StepperGroup['id'], Tone | undefined> = {
  yours: 'you',
  work: 'work',
  queued: undefined,
  landed: 'work',
  closed: 'done',
}

// The Board's groups as the mini board's rows.
export const rowsOf = (groups: StepperGroup[]): MiniRow[] =>
  groups.map(g => ({
    id: g.id,
    label: g.title,
    n: g.n,
    tone: g.tone ?? GROUP_TONE[g.id],
    note: typeof g.count === 'string' ? g.count : undefined,
  }))

const FLASH_MS = 800

type FlashTone = 'you' | 'done' | 'work' | 'idle'

const grewTone = (was: MiniRow[], rows: MiniRow[]): FlashTone => {
  const n = (of: MiniRow[], id: StepperGroup['id']) => of.find(r => r.id === id)?.n ?? 0
  const grew = (id: StepperGroup['id']) => n(rows, id) > n(was, id)
  if (grew('yours')) return 'you'
  if (grew('closed')) return 'done'
  return grew('work') ? 'work' : 'idle'
}

// A tone for FLASH_MS after the counts change on the same `board`; a first fill from no rows is no change.
function useCountsFlash(board: string, rows: MiniRow[]) {
  const counts = rows.map(r => `${r.label}:${r.n}`).join()
  const prev = useRef({ board, counts, rows })
  const [tone, setTone] = useState<FlashTone>()
  useEffect(() => {
    const was = prev.current
    prev.current = { board, counts, rows }
    if (was.board !== board) setTone(undefined)
    else if (was.counts !== counts) setTone(was.counts === '' ? undefined : grewTone(was.rows, rows))
  }, [board, counts, rows])
  useEffect(() => {
    if (!tone) return
    const t = setTimeout(() => setTone(undefined), FLASH_MS)
    return () => clearTimeout(t)
  }, [tone, counts])
  return tone
}

// The hero's miniature Board: one link of the leader's groups with their counts, and on hover each group's note.
// It opens `to`, else the leader's Board.
export function MiniBoard({ role, rows = [], to }: { role: string; rows?: MiniRow[]; to?: string }) {
  const any = rows.some(r => r.n > 0)
  const flash = useCountsFlash(`${role} ${to ?? ''}`, rows)
  return (
    <a
      href={to ?? href(LEADER_PAGE[role] ?? role, 'board')}
      aria-label="Open the Board"
      data-miniboard
      data-flash={flash}
      className="group relative mt-2 flex w-30 max-w-full flex-none flex-col gap-1 rounded-xl border border-line bg-bg/60 px-3 py-2 text-12 transition-[color,background-color,border-color,box-shadow] hover:border-accent/50 hover:bg-hover/60 focus-visible:ring-2 focus-visible:ring-accent/60 focus-visible:outline-none data-[flash]:ring-2 motion-reduce:transition-none @max-[480px]:w-full @max-[480px]:flex-row @max-[480px]:flex-wrap @max-[480px]:items-center @max-[480px]:gap-4 phone:min-h-[44px] phone:w-full phone:flex-row phone:flex-wrap phone:items-center phone:gap-4"
    >
      <span className="text-10 font-semibold tracking-wide text-faint uppercase">Board</span>
      {any ? (
        rows.map(r => {
          const Icon = r.id ? GROUP_ICON[r.id] : undefined
          return (
            <span
              key={r.label}
              title={Icon ? r.label : undefined}
              aria-label={Icon ? r.label : undefined}
              className="flex items-center justify-between gap-2"
            >
              {Icon ? (
                <Icon size={13} className="flex-none text-mute" />
              ) : (
                <span className="min-w-0 truncate text-mute">{r.label}</span>
              )}
              <span className={clsx('font-mono tabular-nums', r.tone ? ['t-' + r.tone, 'tone'] : 'text-fg')}>
                {capCount(r.n)}
              </span>
            </span>
          )
        })
      ) : (
        <span className="text-faint">Nothing on the Board</span>
      )}
      <span
        role="tooltip"
        className="pointer-events-none absolute top-0 right-full z-30 mr-1 hidden w-max max-w-[80vw] flex-col gap-1 rounded-lg border border-line bg-panel p-2.5 text-meta shadow-lg shadow-black/30 group-hover:flex group-focus-visible:flex @max-[480px]:top-auto @max-[480px]:right-auto @max-[480px]:bottom-full @max-[480px]:left-0 @max-[480px]:mr-0 @max-[480px]:mb-1"
      >
        {rows.map(r => (
          <span key={r.label} className="flex flex-col">
            <span className="text-fg">
              {r.label} · {capCount(r.n)}
              {r.note ? ` · ${r.note}` : ''}
            </span>
          </span>
        ))}
        {!any && <span className="text-faint">No item to show</span>}
      </span>
    </a>
  )
}
