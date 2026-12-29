import { partLabel, partOpen, partStep, StepCard, TASK_STAGES, type ShipTask } from '../../sdk'
import { tileLine, waitsOnUser } from './foreman'

// What a stage the task is past closed, as far as the card's data tells; `shipped`: some part was merged.
function closedSay(stage: string, shipped: boolean) {
  if (stage === 'research') return 'the task is researched'
  if (stage === 'design') return 'no design is pending'
  if (stage === 'parts') return 'no part is open'
  if (stage === 'release') return shipped ? 'the release is out' : 'nothing is left to release'
  return 'the task is closed'
}

const OPEN: Record<string, string> = {
  research: 'research the task',
  design: 'get the design approved',
  parts: 'merge every part',
  release: 'release',
  done: 'close the task',
}

const listed = (stages: string[]) =>
  stages.length > 1 ? `${stages.slice(0, -1).join(', ')} and ${stages[stages.length - 1]}` : stages.join('')

const Line = ({ label, text }: { label: string; text: string }) => (
  <span className="leading-snug whitespace-pre-line text-fg/90">
    <span className="text-mute">{label} </span>
    {text}
  </span>
)

// The card of one stage of a task: its state, what is done there and what is left.
export function TaskStageCard({ t, stage }: { t: ShipTask; stage: string }) {
  const n = TASK_STAGES.indexOf(stage)
  const at = t.stage ? Math.max(TASK_STAGES.indexOf(t.stage), 0) : -1
  const current = n === at
  const passed = n < at
  const dropped = t.parts.filter(p => p.state === 'wontfix').length
  const merged = t.parts.filter(p => p.state !== 'wontfix' && (!partOpen(p) || !!p.sha)).length
  const open = t.parts.filter(p => partOpen(p) && !p.sha)
  const line = tileLine(t)
  const counted = stage === 'parts' && t.parts.length > 0

  let word = 'not started'
  if (passed) word = 'passed'
  if (current) word = stage === 'done' ? 'done' : 'current'

  let status: string | undefined
  if (current) {
    const now = stage === 'release' ? t.row?.line || line?.text : line?.text
    status = [now, waitsOnUser(t) && 'your move'].filter(Boolean).join(' · ')
  } else if (!passed) {
    status = n > 0 ? `starts after ${TASK_STAGES[n - 1]}` : 'starts with the planner'
  }

  let done: string | undefined
  if (counted) done = `${merged}/${t.parts.length} parts merged${dropped ? `, ${dropped} dropped` : ''}`
  else if (passed || (current && stage === 'done')) done = closedSay(stage, merged > 0)

  let left: string | undefined
  if (counted && open.length) left = open.map(p => `${partLabel(p)}: ${partStep(p, t.mrs) || p.state}`).join('\n')
  else if (passed) left = t.stage === 'done' ? undefined : listed(TASK_STAGES.slice(at))
  else if (!counted && stage !== 'done') left = OPEN[stage]

  return (
    <StepCard name={stage} word={word} tone={current ? 'text-work' : undefined} status={status}>
      {done && <Line label="Done" text={done} />}
      {left && <Line label="Left" text={left} />}
    </StepCard>
  )
}
