import type { Cause, MechanicRun, MechanicTake } from '../api/web'
import type { Board, Tone } from './types'

export type Kind = 'broken' | 'running' | 'new' | 'issue' | 'fix' | 'fine'

export const KINDS: Kind[] = ['broken', 'running', 'new', 'issue', 'fix', 'fine']
export const TONE: Record<Kind, Tone> = {
  broken: 'fail',
  running: 'work',
  new: 'idle',
  issue: 'accent',
  fix: 'you',
  fine: 'done',
}

// The kinds in the order the badge, the header count and the sidebar dot take their tone from; same order as cmux/patrol.js GARAGE_SENIOR.
export const SENIOR: Kind[] = ['broken', 'issue', 'fix', 'running', 'new']

export type Take = { state: 'unsent' | 'queued' | 'running' | 'done'; take?: MechanicTake }

// Where the mechanic stands with a row: not sent, queued, working on it in the open run, or done.
export function takeOf(c: Cause, run?: MechanicRun): Take {
  const take = c.mechanic
  if (!take) return { state: 'unsent' }
  if (take.ended) return { state: 'done', take }
  if (take.run || (c.journal && run?.errors?.includes(c.journal))) return { state: 'running', take }
  return { state: take.delivery ? 'queued' : 'unsent', take }
}

export function kindOf(c: Cause, run?: MechanicRun): Kind {
  if (c.group === 'pending') return takeOf(c, run).state === 'running' ? 'running' : 'new'
  if (c.group === 'broken' || c.group === 'issue' || c.group === 'fix' || c.group === 'fine') return c.group
  return 'new'
}

// The rows counted by kind.
export function garageKinds(rows: Cause[], run?: MechanicRun): Map<Kind, number> {
  const n = new Map<Kind, number>()
  for (const c of rows) {
    const k = kindOf(c, run)
    n.set(k, (n.get(k) ?? 0) + 1)
  }
  return n
}

// The header badge: the rows that are not fine, in the tone of the most senior kind among them.
export function garageMark(b: Board): { count: number; tone?: Tone } {
  const n = garageKinds([...b.causes, ...(b.errors ?? [])], b.mechanic_run)
  const count = KINDS.reduce((sum, k) => sum + (k === 'fine' ? 0 : (n.get(k) ?? 0)), 0)
  const senior = SENIOR.find(k => n.get(k))
  return senior ? { count, tone: TONE[senior] } : { count }
}
