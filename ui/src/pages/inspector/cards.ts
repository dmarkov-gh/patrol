import { ColAuthor, ColCommented, ColNew, ColPick, ColReviewing, ColVerdict, LevelReview } from '../../api/tracker'
import { stepOf } from '../../scene/critter'

import type { ItemView } from '../../api/tracker'
import type { Board, SessionRow, Tone } from '../../lib/types'

// The review columns in their order.
export const COLUMNS: [string, string][] = [
  [ColNew, 'New'],
  [ColReviewing, 'Reviewing'],
  [ColPick, 'Your pick'],
  [ColCommented, 'Commented'],
  [ColAuthor, "Author's move"],
  [ColVerdict, 'Verdict'],
]

export const STAGES = COLUMNS.map(([, title]) => title.toLowerCase())

export const mrIid = (mr?: string) => /merge_requests\/(\d+)/.exec(mr ?? '')?.[1]

export const mrRef = (c: ItemView) => '!' + (mrIid(c.mr) ?? c.id)

export const shortRepo = (repo?: string) => repo?.split('/').pop() ?? ''

export const reviewCards = (b: Board): ItemView[] => b.leaders?.find(l => l.role === 'inspector')?.cards ?? []

export const reviewCard = (b: Board, id: string | number) => reviewCards(b).find(c => String(c.id) === String(id))

// A rule approved the review or posted on it without the user.
export const ruleActed = (c: ItemView): boolean => !!c.extra?.auto || !!c.extra?.commented

// The closed reviews, newest first by close time, then id.
export const closedCards = (b: Board): ItemView[] =>
  reviewCards(b)
    .filter(c => c.column === ColVerdict)
    .sort((x, y) => (y.closed ?? y.created) - (x.closed ?? x.created) || y.id - x.id)

export const levelOf = (c?: ItemView) => c?.shape.level || LevelReview

// The step sessions running on the review.
export const doersOf = (b: Board, id: number): SessionRow[] =>
  (b.sessions ?? []).filter(s => stepOf(s)?.item === String(id))

const SEVERITIES = ['blocker', 'should', 'question', 'nit']

// `1 blocker · 2 should · 2 nits`, from the card's counts by severity.
export function findingCounts(c?: ItemView): string {
  const f = c?.findings ?? {}
  return SEVERITIES.filter(s => f[s])
    .map(s => `${f[s]} ${s}${f[s] > 1 && s !== 'should' ? 's' : ''}`)
    .join(' · ')
}

// A head pipeline's status as a word and tone; none for a review without one.
export function pipelineWord(status?: string): { text: string; tone: Tone } | undefined {
  switch (status) {
    case undefined:
    case '':
      return undefined
    case 'success':
      return { text: 'passed', tone: 'done' }
    case 'failed':
      return { text: 'failed', tone: 'fail' }
    case 'canceled':
    case 'skipped':
    case 'manual':
      return { text: status, tone: 'idle' }
  }
  return { text: status, tone: 'work' }
}

const PIPELINE_DONE = ['success', 'failed', 'canceled', 'skipped', 'manual']

// Why a review waits on its MR: `draft`, `pipeline running`, `pipeline failed`, or nothing.
export function gateWord(c?: ItemView): string | undefined {
  if (c?.extra?.draft) return 'draft'
  const p = c?.extra?.pipeline
  return p && (p === 'failed' || !PIPELINE_DONE.includes(p)) ? `pipeline ${p}` : undefined
}

// How a settled review ended: approved by a rule, done, or closed without a verdict.
export function outcome(c: ItemView): { text: string; tone: Tone } | undefined {
  if (c.column !== ColVerdict) return undefined
  if (c.state === 'wontfix') return { text: 'closed', tone: 'idle' }
  return c.extra?.auto ? { text: 'approved', tone: 'done' } : { text: 'done', tone: 'done' }
}

// The state word of a review past its run, the same on a tile and in a list row; none for a column that has none.
export function stateWord(c: ItemView): { text: string; tone: Tone } | undefined {
  switch (c.column) {
    case ColCommented:
      return { text: 'needs work', tone: 'idle' }
    case ColAuthor:
      return { text: `waits for ${c.extra?.author || 'the author'}`, tone: 'idle' }
    case ColVerdict:
      return outcome(c)
  }
  return undefined
}
