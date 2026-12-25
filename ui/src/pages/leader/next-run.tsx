import { useContext, useEffect, useMemo, useState } from 'react'
import { Loader2, Timer } from 'lucide-react'

import { spotOf } from '../../scene/spot-kinds'
import { Spot, SpotCell, useSpotRoom, type GridSpot } from '../../scene/spots'
import { leaderOf } from './leader'

import type { NextRun } from '../../api/web'
import type { Board } from '../../lib/types'

// The block shows this long before a planned start, and a run that ends sooner than this after its start keeps it.
export const LEAD_S = 30
export const HOLD_S = 5
// A planned start that has passed keeps the block this long while its run is about to show on the board.
const LATE_S = 15

type NextState = 'counting' | 'starting' | 'running' | 'done'
export type NextView = { run: NextRun; state: NextState; left: number }

// The entries to draw at `now`: a run going, a start within 30 s (or just past), a run that ended or started under
// 5 s ago. A leader with none draws no block.
export function viewsOf(list: NextRun[] | undefined, now: number): NextView[] {
  const out: NextView[] = []
  for (const run of list ?? []) {
    const left = (run.at ?? 0) - now
    if (run.start && !run.ended) out.push({ run, state: 'running', left: now - run.start })
    else if (run.at && left > 0 && left <= LEAD_S) out.push({ run, state: 'counting', left })
    else if (run.at && left <= 0 && left > -LATE_S) out.push({ run, state: 'starting', left: 0 })
    else if (run.ended && now < Math.max(run.ended, (run.start ?? 0) + HOLD_S))
      out.push({ run, state: 'done', left: 0 })
  }
  const rank: Record<NextState, number> = { running: 0, starting: 1, counting: 2, done: 3 }
  return out.sort((a, b) => rank[a.state] - rank[b.state] || a.left - b.left)
}

export const working = (list: NextRun[] | undefined) => (list ?? []).some(r => r.start && !r.ended)

const clock = (s: number) => `${Math.floor(s / 60)}:${String(Math.floor(s) % 60).padStart(2, '0')}`

const LONG_COLS = 4

// The head line's tail: the clock while counting, else the state word (with the clock for starting and running).
function whenOf({ state, left }: NextView) {
  if (state === 'counting') return clock(left)
  return state === 'done' ? state : `${state} ${clock(left)}`
}

const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1)

// The next run as a spot. Wide (the hover card): head «Stuck • Next run 0:23», «kind · name» (the name once when equal)
// and what it does. Narrow (the grid): head «Stuck», the clock on its own first row; in one row the head is the clock.
export function NextCards({ views }: { views: NextView[] }) {
  const cell = useContext(SpotCell)
  const room = useSpotRoom(16)
  const [first] = views
  const when = whenOf(first)
  const narrow = !!cell && cell.cols < LONG_COLS
  let label = `${cap(first.run.name)} • Next run ${when}`
  if (narrow) label = cell.rows === 1 ? when : cap(first.run.name)
  const clockRow = narrow && cell.rows > 1 && (
    <span key="when" className="shrink-0 text-meta font-medium whitespace-nowrap">
      {when}
    </span>
  )
  const rows = views.flatMap(v => [
    <span key={v.run.kind + v.run.name} className="truncate text-meta font-medium">
      {v.run.kind === v.run.name ? v.run.name : `${v.run.kind} · ${v.run.name}`}
    </span>,
    <span key={v.run.kind + v.run.name + 'does'} className="truncate text-time text-mute" title={v.run.does}>
      {v.run.does}
    </span>,
  ])
  const body = clockRow ? [clockRow, ...rows] : rows
  const shown = body.slice(0, room === undefined ? body.length : Math.max(1, room))
  if (first.state === 'running' && shown.length > 0)
    shown[0] = (
      <span key="spin" className="flex min-w-0 items-center gap-1.5">
        <Loader2 className="size-3 flex-none animate-spin self-center text-accent" />
        {shown[0]}
      </span>
    )
  return (
    <Spot anchor="next" icon={Timer} label={label} role="status" aria-label="Next run">
      <span data-next={first.run.kind} className="flex min-w-0 flex-1 flex-col">
        {shown}
      </span>
    </Spot>
  )
}

export const nextSpotOf = (views: NextView[]): GridSpot =>
  spotOf('next', <NextCards key="next" views={views} />, {
    busy: views.some(v => v.state === 'running'),
    chip: { text: views[0].state === 'counting' ? clock(views[0].left) : views[0].state },
  })

// The leader's next run: none while nothing is near.
export function leaderNextSpot(b: Board, role: string, now: number): GridSpot | false {
  const views = viewsOf(leaderOf(b, role)?.next, now)
  return views.length > 0 && nextSpotOf(views)
}

const nowMs = () => Date.now()

// The clock of a leader's runs in epoch seconds, read fresh when the runs change: it ticks each second only while a run
// shows, else it sleeps until the nearest planned start comes within LEAD_S, so a page that draws no run stays still.
export function useNextClock(list: NextRun[] | undefined): number {
  const [now, setNow] = useState(Date.now)
  // eslint-disable-next-line react-hooks/exhaustive-deps -- `list` only marks when the time is read again
  const seen = useMemo(() => nowMs(), [list])
  const cur = Math.max(now, seen)
  const showing = viewsOf(list, cur / 1000).length > 0
  useEffect(() => {
    if (showing) {
      const t = setInterval(() => setNow(Date.now()), 1000)
      return () => clearInterval(t)
    }
    const fresh = Date.now() / 1000
    const ahead = (list ?? []).flatMap(r => (r.at ? [r.at - LEAD_S - fresh] : [])).filter(s => s > 0)
    const wait = viewsOf(list, fresh).length > 0 ? 0 : Math.min(...ahead)
    if (!Number.isFinite(wait)) return
    const t = setTimeout(() => setNow(Date.now()), wait * 1000)
    return () => clearTimeout(t)
  }, [list, showing])
  return cur / 1000
}

export function useNextSpot(b: Board, role: string): GridSpot | false {
  const list = leaderOf(b, role)?.next
  const now = useNextClock(list)
  return leaderNextSpot(b, role, now)
}
