import { roleInfo } from '../../lib/registry'
import { blockersOf, openAsk, statusLine, totalsOf } from '../../lib/cards'
import { href, usePanel } from '../../lib/route'
import { useBoard, useLoadedBoard, useNow } from '../../lib/store'
import { byModel, Critter } from '../../scene/critter'
import { Empty } from '../../ui/section'
import { StageTrack } from '../leader/compact'
import { MiniBoard } from '../leader/mini-board'
import { FOREMAN } from '../leader/leader'
import { StepCard } from '../leader/step-card'
import { StageLanes, trackOf, useDoerSize, type CellStatus, type StageLane } from '../leader/lanes'
import { ToolMark } from '../steward/lanes'
import { excerpt, stepSaid } from '../steward/shared'
import {
  currentStep,
  deferred,
  deferredSay,
  depNames,
  doerStep,
  doerTone,
  partLabel,
  partOpen,
  partStep,
  partTo,
  partTone,
  routeSteps,
  stepFailed,
  stepName,
  waitSay,
  waitsFor,
  waitsOnPeople,
} from './part-route'

import type { StepHead } from '../../api/tracker'
import type { MRRow } from '../../api/web'
import type { ItemView, Step } from '../../lib/cards'

const BOARD_TILE = 14 // the foreman board's tile size: critter only, as on the issues board

export function Doer({ s, size }: { s: Step; size: number }) {
  const info = roleInfo(s.role)
  const kind = info?.critter ?? 'kitten'
  const tip = [info?.name || s.role, s.step, s.model].filter(Boolean).join(' · ')
  return (
    <span title={tip} className="relative flex">
      <Critter
        kind={kind}
        name={byModel(kind) ? s.model || 'sonnet' : s.role}
        mood="busy"
        tone={doerTone(s)}
        size={size}
      />
      {size > BOARD_TILE && <ToolMark kind={kind} />}
    </span>
  )
}

type Cell = { step: string; status: string }

const cellStatus = (c: Cell): CellStatus =>
  c.status === 'current' || c.status === 'done' || c.status === 'skipped' ? c.status : 'todo'

const skipTip = (step: string) => `no ${step} step for this part`

// A step's tip: the open ask, its status line over the current attempt, what its last run said.
function stepTip(part: ItemView, c: Cell, mrs?: MRRow[]) {
  const runs = (part.steps ?? []).filter(s => s.step === c.step && s.attempt === part.attempt)
  const last = runs.at(-1)
  const why = part.extra?.skips?.[c.step]
  if (why && (c.status === 'skipped' || last?.result === 'skipped')) return `skipped by you: ${why}`
  if (c.status === 'skipped') return skipTip(c.step)
  const said = last ? stepSaid(last.output) || excerpt(part.trail?.find(h => h.id === last.id)?.said ?? '') : ''
  const name = c.status === 'current' ? partStep(part, mrs) : c.step
  const status = last ? statusLine(name, runs) : `${name} · ${c.status}`
  const line = said ? `${status}\n\n${said}` : status
  const ask = c.status === 'current' && part.state === 'asking' ? openAsk(part) : undefined
  return ask ? `asks you · ${excerpt(ask.question)}\n\n${line}` : line
}

type Run = Step | StepHead

// The who line of a step card: the last run's role and model, the tokens and minutes of all of them.
export function ranStep(runs: Run[]) {
  const last = runs[runs.length - 1]
  const minutes = (s: Run) => s.minutes || (s.ended ? Math.ceil((s.ended - s.started) / 60) : 0)
  return {
    role: last.role,
    model: last.model,
    started: last.started,
    tokens: runs.reduce((n, s) => n + (s.tokens ?? 0), 0),
    minutes: runs.reduce((n, s) => n + minutes(s), 0),
  }
}

// A run's state word and tone; `trail` holds the blockers of a full record's step.
export function ranWord(run: Run, trail?: StepHead[]) {
  const head = trail?.find(h => h.id === run.id)
  const blockers = ('output' in run ? blockersOf(run.output).length : 0) || (head?.blockers ?? 0)
  const failed = ['failed', 'blocked', 'lost'].includes(run.result ?? '') || blockers > 0
  const round = run.round > 1 ? ` · round ${run.round}` : ''
  if (!run.ended) return { word: 'running' + round, tone: 'text-work' }
  return { word: (run.result || 'done') + round, tone: failed ? 'text-fail' : 'text-done' }
}

export function saidOf(run: Run, trail?: StepHead[]) {
  const own = 'output' in run ? stepSaid(run.output) : ''
  return own || excerpt(trail?.find(h => h.id === run.id)?.said ?? '')
}

export const askSay = (question: string) => `asks you · ${excerpt(question)}`

// What the part's current step waits for; none while nothing holds it.
function waitingFor(part: ItemView, parts: ItemView[], mrs?: MRRow[]) {
  const say = waitSay(part, mrs)
  if (say || part.state !== 'waiting') return say
  if (deferred(part)) return deferredSay(part)
  if (part.waiting.reason === 'dep') return waitsFor(part, parts)
  return part.waiting.ref || part.waiting.reason || 'waits'
}

// The card of one step of a part's route, over the runs of its current attempt.
export function PartStepCard({
  part,
  step,
  parts = [],
  mrs,
}: {
  part: ItemView
  step: string
  parts?: ItemView[]
  mrs?: MRRow[]
}) {
  const cell = part.route?.find(r => r.step === step)
  const all: Run[] = part.steps ?? part.trail ?? []
  const runs = all.filter(s => s.step === step && s.attempt === part.attempt)
  const last = runs.at(-1)
  const current = cell?.status === 'current'
  const name = current ? partStep(part, mrs) : stepName(step)
  const why = part.extra?.skips?.[step]
  if (why && (!cell || cell.status === 'skipped' || last?.result === 'skipped'))
    return <StepCard name={name} word="skipped" status={`skipped by you: ${why}`} />
  if (!cell || cell.status === 'skipped') return <StepCard name={name} word="skipped" status={skipTip(step)} />

  const ask = current && part.state === 'asking' ? openAsk(part) : undefined
  const wait = current ? waitingFor(part, parts, mrs) : undefined
  const live = !!last && !last.ended
  const passed = cell.status === 'done'
  let state: { word: string; tone?: string }
  if (ask) state = { word: 'asks you', tone: 'text-you' }
  else if (wait) state = { word: 'waiting' }
  else if (last) state = ranWord(last, part.trail)
  else if (current) state = { word: part.state === 'new' ? 'not started' : 'current' }
  else state = { word: passed ? 'passed' : 'not started' }

  let status: string | undefined
  if (ask) status = askSay(ask.question)
  else if (wait) status = wait
  else if (live) status = `${last.role} at work`
  else if (current) status = last ? 'waits for the next run' : 'no agent has run here yet'
  else if (passed) status = last ? undefined : 'no agent worked here this attempt'
  else status = last ? 'runs again after the steps before it' : 'no agent has worked here yet'

  return (
    <StepCard
      name={name}
      {...state}
      run={last && ranStep(runs)}
      live={live}
      status={status}
      said={last && saidOf(last, part.trail)}
    />
  )
}

// How a part's route draws: the status of each step and the failed ones.
export const partMarks = (p: ItemView): Pick<StageLane, 'status' | 'failed'> => ({
  status: st => {
    const c = p.route?.find(r => r.step === st)
    return c ? cellStatus(c) : 'skipped'
  },
  failed: st => stepFailed(p, st),
})

// A part's lane over `steps`: the doer over the step it runs, a doer's head for the track.
function partLane(p: ItemView, steps: string[], size: number, clock: number, mrs?: MRRow[]): StageLane {
  const run = doerStep(p, clock)
  const now = clock / 1000
  return {
    key: String(p.id),
    refText: partLabel(p),
    title: [
      [partLabel(p), p.repo, p.title].filter(Boolean).join(' · '),
      totalsOf(p.stats, now).filter(Boolean).join(' · '),
    ]
      .filter(Boolean)
      .join('\n\n'),
    to: partTo(p.task ?? '', p),
    at: steps.indexOf(currentStep(p)),
    label: partStep(p, mrs),
    tone: partTone(p),
    asks: p.state === 'asking',
    doers: run && <Doer s={run} size={size} />,
    head: run && <Doer s={run} size={22} />,
    reserve: waitsOnPeople(p),
    ...partMarks(p),
    tips: st => {
      const c = p.route?.find(r => r.step === st)
      return c ? stepTip(p, c, mrs) : skipTip(st)
    },
  }
}

// One part's route as the Board's track: done steps checked, the current one named under its doer, skipped ones
// struck, each step's card in its peek.
export function RouteStepper({ part }: { part: ItemView }) {
  const route = part.route ?? []
  const steps = route.map(c => c.step)
  const mrs = useBoard()?.mrs
  const l = partLane(part, steps, 22, useNow(1000), mrs)
  return (
    <StageTrack
      t={{
        ...trackOf({ ...l, card: st => <PartStepCard part={part} step={st} mrs={mrs} /> }, steps),
        done: n => route[n].status === 'done',
      }}
      head={l.head}
    />
  )
}

// A lane per part over the steps any part's route draws, the doer over the step it runs.
export function PartLanes({ parts, taskKey }: { parts: ItemView[]; taskKey: string }) {
  const b = useLoadedBoard()
  const size = useDoerSize()
  const clock = useNow(1000)
  const order = b.registry.routes.find(r => r.kind === 'part')?.steps ?? []
  const steps = routeSteps(parts, order)
  const lanes = parts.map(p => ({ ...partLane(p, steps, size, clock, b.mrs), to: partTo(taskKey, p) }))
  return <StageLanes lanes={lanes} stages={steps} max={lanes.length} />
}

// The hero's open parts as mini lanes, and the link to the task's parts page.
export function PartMiniLanes({ parts, taskKey }: { parts: ItemView[]; taskKey: string }) {
  const b = useLoadedBoard()
  const size = useDoerSize()
  const clock = useNow(1000)
  if (!parts.length) return null
  const order = b.registry.routes.find(r => r.kind === 'part')?.steps ?? []
  const open = parts.filter(partOpen)
  const steps = routeSteps(open, order)
  const lanes = open.map(p => ({ ...partLane(p, steps, size, clock, b.mrs), to: partTo(taskKey, p) }))
  return (
    <div className="flex min-w-0 flex-wrap items-start justify-end gap-3 phone:flex-col phone:flex-nowrap phone:items-stretch">
      {/* No min-w-0: the lanes' content width is what sends the board below them; a ref cuts only past a full line. */}
      <div className="max-w-full flex-1 [&_a]:shrink">
        <StageLanes mini lanes={lanes} stages={steps} />
      </div>
      <MiniBoard
        role={FOREMAN}
        to={href('task', taskKey, 'parts')}
        rows={[
          { id: 'work', label: 'In work', n: open.length, tone: 'work' },
          { id: 'closed', label: 'Merged', n: parts.filter(p => p.state === 'merged').length, tone: 'done' },
        ]}
      />
    </div>
  )
}

// Of the open parts, those waiting on another: the section's exception.
function waitNote(parts: ItemView[]) {
  const waits = parts.filter(p => p.state === 'waiting' && p.waiting.reason === 'dep')
  if (!waits.length) return undefined
  const deps = depNames(
    waits.map(p => p.waiting.ref ?? ''),
    parts,
  )
  return waits.length === 1 ? `1 waits for ${deps} to merge` : `${waits.length} wait for ${deps} to merge`
}

// The parts page's two head chips: the state, then the count.
export function partsChips(parts: ItemView[]) {
  const open = parts.filter(partOpen).length
  const state = open ? `${open} in work` : 'none open'
  return [state, `${parts.length} total`]
}

// The parts page's only list: a card without a header at wide, bare rows in the panel.
export function PartsSection({ parts, taskKey }: { parts: ItemView[]; taskKey: string }) {
  const panel = usePanel()
  const note = waitNote(parts)
  return (
    <section id="t-parts" className={panel ? undefined : 'card overflow-hidden'}>
      {parts.length ? (
        <div className="py-2.5">
          {note && <p className="px-3 pb-2 text-meta text-mute">{note}</p>}
          <div className="px-3">
            <PartLanes parts={parts} taskKey={taskKey} />
          </div>
        </div>
      ) : (
        <Empty>No parts yet: the approved design files them.</Empty>
      )}
    </section>
  )
}
