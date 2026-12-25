import { RefProposals, WaitDeferred, WaitDevkube, WaitFeature, WaitUserAction } from '../../api/tracker'
import { blockersOf, openAsk, type ItemView, type Step } from '../../lib/cards'
import { href } from '../../lib/route'

import type { FeatureRow, MRRow } from '../../api/web'
import type { Tone } from '../../lib/types'

export const TASK_STAGES = ['research', 'design', 'parts', 'release', 'done']

export const repoName = (c: ItemView) => c.repo?.split('/').at(-1) ?? ''

export const partLabel = (c: ItemView) => c.name || repoName(c) || '#' + c.id

export const partTo = (task: string, c: ItemView) => href('task', task, 'part', String(c.id))

export const partOpen = (c: ItemView) => !['done', 'wontfix', 'merged'].includes(c.state)

// The part's route step that runs or waits now; '' once settled.
export const currentStep = (c: ItemView) => c.route?.find(s => s.status === 'current')?.step ?? ''

// The step session that runs now, if any.
export const runningStep = (c: ItemView) => (c.steps ?? []).filter(s => s.attempt === c.attempt && !s.ended).at(-1)

// The step patrol itself waits in for people: its open row is no work.
const waitingStep = (step: string) => step === 'team-review' || step === 'merged'

// The step session that works now: any running step but the open team-review and merged waits.
export function workingStep(c: ItemView) {
  const run = runningStep(c)
  return run && !waitingStep(run.step) ? run : undefined
}

// The steps patrol only waits in; its make, ship and post run something.
const PATROL_WAITS = ['ci', 'team-review', 'merged', 'rollout']

// The open step that runs something. A review card of the Board carries its steps as `trail`.
export const busyStep = (c: ItemView) =>
  (c.steps ?? c.trail ?? []).findLast(s => s.attempt === c.attempt && !s.ended && !PATROL_WAITS.includes(s.step))

// An open part whose current step waits for people: its doer row stays so the robot's visit shifts nothing.
export const waitsOnPeople = (c: ItemView) => partOpen(c) && waitingStep(currentStep(c))

// What an open part says while it waits for people: `Waits for team review`, `Waits for the merge`; none otherwise.
export function waitSay(c: ItemView, mrs?: MRRow[]): string | undefined {
  if (!waitsOnPeople(c)) return undefined
  if (currentStep(c) !== 'merged')
    return approvalResetOf(c, mrs) ? `Waits for team review · ${APPROVAL_RESET}` : 'Waits for team review'
  const blocked = mergeBlockOf(c, mrs)
  return blocked ? `Waits for the merge · ${blocked}` : 'Waits for the merge'
}

// Why the part's open MR cannot merge yet, on the MR rows of the board.
const mergeBlockOf = (c: ItemView, mrs: MRRow[] = []) => mrs.find(m => m.url === c.mr)?.blocked

// Whether the part's team review reads the lost approval, worded as app/internal/dashboard/attention.go words it.
const approvalResetOf = (c: ItemView, mrs: MRRow[] = []) => mrs.find(m => m.url === c.mr)?.approval_reset
const APPROVAL_RESET = 'approval reset'

// At least a second on screen despite whole-second `ended` and board lag.
const NEWS_MS = 3000

const NEWS_RESULTS: Record<string, string[]> = { 'team-review': ['approved', 'threads'], merged: ['merged', 'closed'] }

// The step whose doer is drawn: the working one, else on an open part the MR news or failed step that ended just now.
export function doerStep(c: ItemView, now: number) {
  const work = workingStep(c)
  if (work || !partOpen(c)) return work
  const last = (c.steps ?? []).filter(s => s.attempt === c.attempt && !!s.ended).at(-1)
  if (!last?.ended) return undefined
  if (!NEWS_RESULTS[last.step]?.includes(last.result ?? '') && doerTone(last) !== 'fail') return undefined
  return now - last.ended * 1000 < NEWS_MS ? last : undefined
}

// The tone a step's doer poses by: a failed, blocked or lost result slumps, a merged or approved one cheers.
export function doerTone(s: Pick<Step, 'result'>): Tone {
  if (['failed', 'blocked', 'lost'].includes(s.result ?? '')) return 'fail'
  if (['merged', 'approved'].includes(s.result ?? '')) return 'done'
  return 'work'
}

// An open part with no step running whose last ended step, of any attempt, is a failed rollout: the user may accept it.
export function rolloutAcceptable(c: ItemView) {
  const steps = c.steps ?? []
  if (!partOpen(c) || steps.some(s => !s.ended)) return false
  const last = steps.findLast(s => !!s.ended)
  return last?.step === 'rollout' && last.result === 'failed'
}

// A step's name for a reader: the open `merged` step is a wait for the merge.
export const stepName = (step: string) => (step === 'merged' ? 'awaits merge' : step)

// A step name as words: team-review reads "team review".
export const stepLabel = (step: string) => stepName(step).replaceAll('-', ' ')

// The part's current step for a reader: at `merged`, what keeps its MR from merging, if anything does.
export function partStep(c: ItemView, mrs?: MRRow[]): string {
  const step = currentStep(c)
  if (step === 'team-review' && approvalResetOf(c, mrs)) return APPROVAL_RESET
  return (step === 'merged' && mergeBlockOf(c, mrs)) || stepName(step)
}

export const partStepLabel = (c: ItemView, mrs?: MRRow[]) => partStep(c, mrs).replaceAll('-', ' ')

const SKIPPABLE = ['review', 'test', 'make', 'ci', 'team-review', 'rollout']

// The step the user may skip: the route's current one when skippable, ci only while it waits; none once settled.
export function skippableSteps(c: ItemView): string[] {
  if (!partOpen(c)) return []
  const step = currentStep(c)
  if (!SKIPPABLE.includes(step)) return []
  if (step === 'ci' && runningStep(c)?.step !== 'ci') return []
  return [step]
}

// Whether the step's last run in the current attempt failed, was blocked or lost, or found blockers.
export function stepFailed(c: ItemView, step: string) {
  const last = (c.steps ?? []).filter(s => s.step === step && s.attempt === c.attempt).at(-1)
  if (!last) return false
  const blockers = blockersOf(last.output).length || (c.trail?.find(h => h.id === last.id)?.blockers ?? 0)
  return ['failed', 'blocked', 'lost'].includes(last.result ?? '') || blockers > 0
}

// A part only the user's Resume puts back into its flow.
export const resumable = (c: ItemView) => c.state === 'waiting' && c.waiting?.reason === WaitUserAction

// A part the user deferred on its Ship ask: Resume lifts it, but it is not their move.
export const deferred = (c: ItemView) => c.state === 'waiting' && c.waiting?.reason === WaitDeferred

export const deferredSay = (c: ItemView) => (c.waiting.ref ? `deferred · ${c.waiting.ref}` : 'deferred until Resume')

// The part waits for the user: an open ask or a Resume.
export const waitsForYou = (c: ItemView) => (c.state === 'asking' && !!openAsk(c)) || resumable(c)

export function partTone(c: ItemView): Tone {
  if (c.state === 'asking' || resumable(c)) return 'you'
  if (c.state === 'waiting' || c.state === 'new') return 'idle'
  if (c.state === 'done') return 'done'
  if (c.state === 'wontfix') return 'idle'
  return 'work'
}

type PartAction = 'ship' | 'post' | 'resume' | 'apply proposals' | ''

// The user's move on a part: ship or post when its open ask offers them, else resume or apply proposals while it waits.
export function askAction(c: ItemView): PartAction {
  if (resumable(c)) return c.waiting?.ref === RefProposals ? 'apply proposals' : 'resume'
  const a = openAsk(c)
  if (!a) return ''
  if (a.options.some(o => o.action === 'ship')) return 'ship'
  if (a.options.some(o => o.action === 'post')) return 'post'
  return ''
}

const ASK_TEXT: Record<string, string> = {
  ship: 'ship the MR?',
  post: 'post the replies?',
  resume: 'resume?',
  'apply proposals': 'apply proposals',
}

const NEXT_REF = 'next:'

const tokensOf = (refs: string[]) => refs.flatMap(r => r.split(/\s+/)).filter(Boolean)

const joined = (xs: string[]) => (xs.length === 1 ? xs[0] : `${xs.slice(0, -1).join(', ')} and ${xs[xs.length - 1]}`)

// The names of the parts the dep refs (`#id`, several joined by a space) point at: `a`, `a and b`, `a, b and c`.
export function depNames(refs: string[], parts: ItemView[]): string {
  const ids = new Set(tokensOf(refs))
  const names = parts.filter(p => ids.has('#' + p.id)).map(partLabel)
  return names.length ? joined(names) : 'a part'
}

// What a dep-waiting part waits for: `waits for pictures to merge and Next #3 to close`.
export function waitsFor(c: ItemView, parts: ItemView[]): string {
  const refs = [c.waiting.ref ?? '']
  const tokens = tokensOf(refs)
  const next = tokens.filter(r => r.startsWith(NEXT_REF)).map(r => '#' + r.slice(NEXT_REF.length))
  const out: string[] = []
  if (tokens.length > next.length || !next.length) out.push(`${depNames(refs, parts)} to merge`)
  if (next.length) out.push(`Next ${joined(next)} to close`)
  return `waits for ${out.join(' and ')}`
}

// The names of the features asleep on the board.
export const asleepOf = (features: FeatureRow[] = []) => features.filter(f => f.asleep).map(f => f.name)

// A part waiting for a feature that is asleep: its need wakes the feature.
const wakesFeature = (c: ItemView, asleep: string[]) =>
  c.state === 'waiting' && c.waiting.reason === WaitFeature && asleep.includes(c.waiting.ref ?? '')

// What a part does now, as an act line item: `pictures: code`, `lesson waits for pictures to merge`, `posters asks you`.
export function partNow(c: ItemView, parts: ItemView[] = [], asleep: string[] = [], mrs?: MRRow[]): string {
  const name = partLabel(c)
  if (c.state === 'asking' || resumable(c)) return `${name}: ${ASK_TEXT[askAction(c)] ?? 'asks you'}`
  if (c.state === 'waiting' && c.waiting.reason === 'dep') return `${name} ${waitsFor(c, parts)}`
  if (deferred(c)) return `${name} ${deferredSay(c)}`
  if (wakesFeature(c, asleep)) return `${name} wakes · ${c.waiting.ref}`
  if (c.state === 'waiting' && (c.waiting.reason === WaitFeature || c.waiting.reason === WaitDevkube))
    return `${name} waits · ${c.waiting.ref}`
  if (c.state === 'waiting') return `${name} waits${c.waiting.reason ? ' · ' + c.waiting.reason : ''}`
  return `${name}: ${partStep(c, mrs) || c.state}`
}

// The task's act line from its open parts.
export const partsLine = (parts: ItemView[], asleep: string[] = [], mrs?: MRRow[]) =>
  parts
    .filter(partOpen)
    .map(c => partNow(c, parts, asleep, mrs))
    .join(' · ')

// The steps any part draws, in route order: the column tracks the lanes share.
export function routeSteps(parts: ItemView[], order: string[] = []): string[] {
  const seen = new Set(parts.flatMap(c => (c.route ?? []).map(s => s.step)))
  const known = order.filter(s => seen.has(s))
  const rest = parts.flatMap(c => (c.route ?? []).map(s => s.step)).filter(s => !order.includes(s))
  return [...new Set([...known, ...rest])]
}
