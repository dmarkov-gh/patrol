import { createContext } from 'react'

import { taskStats, type Totals } from '../../lib/cards'
import { useNow } from '../../lib/store'

import type { Event } from '../../api/journal'
import type { Board, Diff, TaskDetail, TaskRow, WorktreeRow } from '../../lib/types'

export type Open = (id: string, ...r: string[]) => void
export type Sessions = NonNullable<Board['sessions']>

export type TaskData = {
  detail: TaskDetail | null
  err?: string
  files?: Record<string, string>
  diff?: Diff
  events?: Event[]
}

// What the UI kit's task demos read instead of the API.
export const TaskFixture = createContext<TaskData | null>(null)

// The task's totals for the page head and the wide tab, with the clock their open asks run on.
export function useTaskTotals(detail: TaskDetail | null): { stats: Totals | undefined; now: number } {
  const now = useNow(5000) / 1000
  return { stats: taskStats(detail?.parts ?? [], detail?.planner, detail?.experts), now }
}

// The task's worktrees, plus any the desk counted that the board row lacks.
export function treesOf(t?: TaskRow, detail?: TaskDetail | null): Pick<WorktreeRow, 'repo' | 'dir' | 'branch'>[] {
  const rows = (t?.worktrees ?? []).map(({ repo, dir, branch }) => ({ repo, dir, branch }))
  for (const c of detail?.trees ?? []) {
    if (rows.some(r => r.dir === c.dir && r.branch === c.branch)) continue
    rows.push({ repo: c.dir.slice(c.dir.lastIndexOf('/') + 1), dir: c.dir, branch: c.branch })
  }
  return rows
}
