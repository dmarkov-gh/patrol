import {
  askSay,
  ColAuthor,
  ColCommented,
  ColNew,
  ColPick,
  ColReviewing,
  ColVerdict,
  COLUMNS,
  gateWord,
  openAsk,
  ranStep,
  ranWord,
  saidOf,
  STAGES,
  stateWord,
  StepCard,
  type ItemView,
  WaitFeature,
  WaitUserAction,
} from '../../sdk'

// The agent steps of a column; the others have none.
const COLUMN_STEPS: Record<string, string[]> = {
  [ColReviewing]: ['review', 'refute'],
  [ColCommented]: ['edit', 'post'],
  [ColAuthor]: ['answer', 'answer-edit'],
}

const columnAt = (id?: string) => COLUMNS.findIndex(([c]) => c === id)

// Who moves at a column with no run; `past` is a column behind the review's own.
function idleSay(c: ItemView, column: string, past: boolean) {
  if (column === ColPick) return 'your move; no agent works here'
  if (column === ColAuthor) return `${c.extra?.author || 'the author'}’s move; no agent has worked here`
  return past ? 'no agent worked here' : 'no agent has worked here yet'
}

// What a waiting review names in its ref; the refs of the other reasons are MR links.
function heldSay({ state, waiting }: ItemView) {
  if (state !== 'waiting' || !waiting.ref) return undefined
  if (waiting.reason === WaitFeature) return `waits for ${waiting.ref}`
  return waiting.reason === WaitUserAction ? waiting.ref : undefined
}

// The card of one column of a review, over the runs of its current attempt; `line` is what the review does or waits for.
export function ReviewStepCard({ c, column, line }: { c: ItemView; column: string; line?: string }) {
  const at = Math.max(columnAt(c.column), 0)
  const n = columnAt(column)
  const settled = n === at && c.column === ColVerdict && (c.state === 'done' || c.state === 'wontfix')
  const current = n === at && !settled
  const past = n < at || settled
  const steps = COLUMN_STEPS[column] ?? []
  const runs = (c.steps ?? c.trail ?? []).filter(s => s.attempt === c.attempt && steps.includes(s.step))
  const last = runs.at(-1)
  const ask = current && c.state === 'asking' ? (openAsk(c) ?? c.ask) : undefined

  let state: { word: string; tone?: string }
  if (ask) state = { word: 'asks you', tone: 'text-you' }
  else if (last) state = ranWord(last, c.trail)
  else if (current && (c.state === 'new' || c.state === 'waiting')) state = { word: c.state }
  else if (current) state = { word: 'current' }
  else if (settled) state = { word: stateWord(c)?.text ?? 'passed' }
  else state = { word: past ? 'passed' : 'not started' }

  let now: string | undefined
  if (ask) now = askSay(ask.question)
  else if (current) now = line ?? heldSay(c) ?? (column === ColNew ? (gateWord(c) ?? 'not taken') : stateWord(c)?.text)
  const fresh = current && column === ColNew
  const status = [now, !last && !fresh && idleSay(c, column, past)].filter(Boolean).join('\n')

  return (
    <StepCard
      name={STAGES[n]}
      {...state}
      run={last && ranStep(runs)}
      live={!!last && !last.ended}
      status={status}
      said={last && saidOf(last, c.trail)}
    />
  )
}
