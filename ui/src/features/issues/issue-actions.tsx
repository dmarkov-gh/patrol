import { PencilRuler, Play, RefreshCw, RotateCcw, SkipForward, Square, X } from 'lucide-react'
import { useRef, useState, type ReactNode } from 'react'

import {
  Actions,
  actKey,
  Age,
  ChatLaunch,
  Cmd,
  controlTip,
  heldForReason,
  kilo,
  livePageAct,
  memberOf,
  RETRY_STEPS,
  retryStep,
  RunControl,
  span,
  stepActs,
  StepNote,
  Tag,
  tipped,
  ToneText,
  useBoard,
  type Act,
  type MenuItem,
  type StepAct,
} from '../../sdk'

import type { IssueRow, StepHead } from '../../sdk'

const CHECKS = ['review', 'design'] as const
const RERUNS = ['groom', 'plan', 'code', 'checks', 'review', 'design']
const PULL_RERUNS = ['checks', 'review'] // the steps the server reruns on an issue that lands a pull request

const slotWaits = (i: IssueRow) => i.flow?.state === 'waiting' && i.flow.waiting?.reason === 'slot'

// The run control shows Start: the next step waits for the intake or the user's Stop, or a slot waiter or groomed
// issue is not started.
export const runHeld = (i: IssueRow) =>
  !!i.flow?.frozen ||
  i.flow?.run === 'stop' ||
  ((slotWaits(i) || i.flow?.state === 'groomed') && i.flow?.run !== 'start')

const open = (i: IssueRow) => !['landed', 'done', 'wontfix', 'merged'].includes(i.flow?.state ?? '')
const running = (i: IssueRow) => i.flow?.trail?.findLast(s => !s.ended)

// The earlier steps of the attempt a failed, stopped, lost or asking newest step may go back to; the step itself is Retry's.
function backSteps(i: IssueRow): string[] {
  const f = i.flow
  const failed = f && retryStep(f, RETRY_STEPS.issue)
  if (!f || !failed) return []
  const ran = new Set((f.trail ?? []).filter(s => s.attempt === f.attempt).map(s => s.step))
  const groom = !['triage', 'groom'].includes(failed)
  return (f.shape.pull ? PULL_RERUNS : RERUNS).filter(s => s !== failed && (ran.has(s) || (s === 'groom' && groom)))
}

// The check the user may skip: the attempt's current step when it is a review or design, not skipped or passed.
function skippableCheck(i: IssueRow): string | undefined {
  const f = i.flow
  if (!f || !open(i) || i.stage === 'land') return undefined
  const steps = (f.trail ?? []).filter(s => s.attempt === f.attempt)
  const now = steps.findLast(s => !s.ended) ?? steps.at(-1)
  const check = CHECKS.find(s => s === now?.step)
  if (!now || !check || f.extra?.skips?.[check]) return undefined
  return now.result === 'done' && !now.blockers ? undefined : check
}

// The issue's Stop, Retry, Skip and Reset acts; a Retry after a step's question takes the user's answer as its note.
export function issueActs(i: IssueRow): StepAct[] {
  const f = i.flow
  if (!f || !open(i)) return []
  const run = running(i)
  const last = (f.trail ?? []).reduce<StepHead | undefined>((a, s) => (a && a.id > s.id ? a : s), undefined)
  return stepActs('issue', i.id, {
    stop: !!run && run.role !== 'patrol',
    retry: retryStep(f, f.shape.pull ? PULL_RERUNS : RETRY_STEPS.issue),
    retryRequired: last?.result === 'question',
    skip: skippableCheck(i),
    reset: !f.shape.pull && ['working', 'asking', 'waiting'].includes(f.state),
  }).map(a => (a.cmd === 'issue-reset' ? { ...a, required: true } : a))
}

const SKETCH_TITLES: Record<string, string> = {
  due: "Draw the mockup with the designer in a chat on the issue's worktree and its live page",
  busy: 'The designer has another run open; sketch once it ends',
  open: "The designer's chat on this issue is open; the issue launches no step until it closes",
}

const CLOSE: Omit<StepAct, 'args'> = { cmd: 'issue-close', label: 'Close as wontfix', required: true, tone: 'fail' }

const BUTTONS = 2
const ACCEPT_TITLE = 'Stop review and design: their findings go to a new issue, you tap Land, then the full checks run'

export const RESUME_TITLE = 'Put it back to work while a slot is free, else into the queue'

const ICON_ONLY = 'size-7 justify-center !px-0'

// The issue's offers as acts: two text or icon-only buttons, the run control, the live page, then `⋯` rows; none once it is closed.
export function useIssueActions(
  i: IssueRow | undefined,
  accept: boolean | undefined,
  onAct: (a: StepAct) => void,
  iconOnly?: boolean,
): Act[] {
  const board = useBoard()
  const tip = (cmd: string) => controlTip(board?.controls, cmd)
  const [sketching, setSketching] = useState<number>()
  // The desk's pick may move to another issue under an open Sketch.
  if (sketching !== undefined && sketching !== i?.id) setSketching(undefined)
  const f = i?.flow
  if (!i || !f || !open(i)) return []
  const id = i.id
  const acts = issueActs(i)
  const retry = acts.find(a => a.cmd === 'issue-retry')
  const stopStep = acts.find(a => a.cmd === 'issue-stop')
  const only = (label: string) => (iconOnly ? { className: ICON_ONLY, ariaLabel: label } : { label })
  const pick = (a: StepAct) => () => onAct(a)
  const row = (a: StepAct | undefined, icon: ReactNode): MenuItem[] =>
    a ? [{ label: a.label, icon, tone: a.tone, onSelect: pick(a), title: tip(a.cmd) }] : []
  const lifts = f.state === 'waiting' && ['dep', 'overlap', 'reload'].includes(f.waiting?.reason ?? '')
  const barred = f.held_for?.length ? heldForReason(f.held_for) : undefined
  const offers: Act[] = [
    ...(retry
      ? [
          {
            label: retry.label,
            icon: <RefreshCw className="size-3.5" />,
            tone: retry.tone,
            onSelect: pick(retry),
            title: tip('issue-retry'),
            button: (
              <Cmd
                cmd=""
                icon={<RefreshCw className="size-3.5" />}
                {...only(retry.label)}
                title={tipped(`Run the ${retry.label.slice('Retry '.length)} step again`, tip('issue-retry'))}
                onPress={pick(retry)}
                local
              />
            ),
          },
        ]
      : []),
    ...(f.sketch
      ? [
          {
            label: 'Sketch',
            icon: <PencilRuler className="size-3.5" />,
            onSelect: () => setSketching(id),
            title: tip('issue-sketch'),
            disabled: f.sketch === 'due' ? undefined : (SKETCH_TITLES[f.sketch] ?? SKETCH_TITLES.due),
            opens: true,
            button: (
              <ChatLaunch
                open={sketching === id}
                onOpenChange={on => setSketching(on ? id : undefined)}
                cmd="issue-sketch"
                args={{ id }}
                icon={<PencilRuler className="size-3.5" />}
                label="Sketch"
                iconOnly={iconOnly}
                launch={memberOf('designer')?.chat}
                resume={!!board?.agent_chats?.includes('designer')}
                files={f.files}
                title={tipped(SKETCH_TITLES[f.sketch] ?? SKETCH_TITLES.due, tip('issue-sketch'))}
                inert={f.sketch !== 'due'}
              />
            ),
          },
        ]
      : []),
    ...(accept && !f.shape.pull
      ? [
          {
            label: 'Skip to Land',
            icon: <SkipForward className="size-3.5" />,
            cmd: 'item-accept' as const,
            args: { id },
            confirm: 'Skip to Land?',
            tone: 'done' as const,
            title: tip('item-accept'),
            button: (
              <Cmd
                cmd="item-accept"
                args={{ id }}
                icon={iconOnly ? <SkipForward className="size-3.5" /> : undefined}
                {...only('Skip to Land')}
                confirm="Skip to Land?"
                tone="done"
                title={tipped(ACCEPT_TITLE, tip('item-accept'))}
              />
            ),
          },
        ]
      : []),
  ]
  const held = runHeld(i)
  const live = livePageAct(id, f.live_page, iconOnly)
  const rows: Act[] = [
    ...offers.slice(0, BUTTONS),
    {
      id: 'run',
      label: held ? 'Start' : 'Stop',
      icon: held ? <Play className="size-3.5" /> : <Square className="size-3.5" />,
      cmd: held ? 'item-start' : 'item-stop',
      args: { item: id },
      title: tip('item-start'),
      disabled: held ? barred : undefined,
      button: <RunControl target={id} run={f.run} held={held} blocked={barred} issue />,
    },
    ...(live ? [live] : []),
    ...offers.slice(BUTTONS).map(o => ({ ...o, button: undefined })),
    ...(lifts
      ? [
          {
            label: 'Stop waiting: back to work or the queue',
            icon: <Play className="size-3.5" />,
            cmd: 'item-resume' as const,
            args: { id },
          },
        ]
      : []),
    ...row(stopStep && { ...stopStep, label: 'Stop step' }, <Square className="size-3.5" />),
    ...backSteps(i).flatMap(s =>
      row({ cmd: 'issue-retry', args: { id, step: s }, label: `Back to ${s}` }, <RefreshCw className="size-3.5" />),
    ),
    ...row(
      acts.find(a => a.cmd === 'issue-skip'),
      <SkipForward className="size-3.5" />,
    ),
    ...row(
      acts.find(a => a.cmd === 'issue-reset'),
      <RotateCcw className="size-3.5" />,
    ),
    ...row({ ...CLOSE, args: { id } }, <X className="size-3.5" />),
  ]
  return rows
}

// One wrapping row: two text buttons, the run control, the more-menu; `onAct` hands the comment box to the parent.
export function IssueActions({ i, accept, onAct }: { i: IssueRow; accept?: boolean; onAct?: (a: StepAct) => void }) {
  const [box, setBox] = useState<StepAct | null>(null)
  const picked = useRef(false)
  const acts = useIssueActions(i, accept, a => {
    picked.current = true
    if (onAct) onAct(a)
    else setBox(a)
  })
  if (!i.flow || !open(i)) return null
  const row = (
    <div className="flex min-w-0 flex-wrap items-center justify-end gap-1.5">
      <Actions
        acts={acts}
        onMenuClose={e => {
          if (picked.current) e.preventDefault()
          picked.current = false
        }}
      />
    </div>
  )
  if (onAct) return row
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      {row}
      {box && <StepNote key={actKey(box)} act={box} onClose={() => setBox(null)} />}
    </div>
  )
}

// The issue's facts beside its state: hold, level, lane, round against its cap, main moves, time and live tokens.
export function issueFacts(i: IssueRow, now: number): (string | false | undefined)[] {
  const f = i.flow
  if (!f || !open(i)) return []
  const step = running(i)
  const check = (f.trail ?? []).findLast(s => s.attempt === f.attempt && (s.step === 'review' || s.step === 'design'))
  const queued = f.state === 'groomed' && f.stats?.current === 'groomed' && f.stats.since
  return [
    f.lane,
    check && f.round_cap ? `${check.step} round ${check.round} of ${f.round_cap}` : undefined,
    !!f.rebases && `${f.rebases} rebase${f.rebases > 1 ? 's' : ''}`,
    f.behind && 'behind main',
    step && `${step.step} for ${span(Math.max(0, now - step.started))}`,
    !!queued && `queued ${span(Math.max(0, now - queued))}`,
    step && !!f.live_tokens && `${kilo(f.live_tokens)} tokens so far`,
  ]
}

// Why the issue does not move now, as the board saw it.
export function WaitLine({ i }: { i: IssueRow }) {
  const stalled = open(i) ? i.flow?.stalled : undefined
  if (stalled)
    return (
      <div className="text-12h break-words">
        <ToneText tone="fail">
          {stalled.reason}
          {' · '}
          <Age epoch={stalled.since} />
        </ToneText>
      </div>
    )
  const wait = open(i) ? i.flow?.wait : undefined
  if (!wait) return null
  const decided = i.flow?.decided
  return (
    <div className="text-12h">
      <ToneText tone="idle">
        {wait}
        {decided?.reason === wait && decided.at > 0 && (
          <>
            {' · '}
            <Age epoch={decided.at} />
          </>
        )}
      </ToneText>
    </div>
  )
}

// The mark of a stalled issue, its reason in the tip.
export function stallChip(i: IssueRow) {
  const stalled = open(i) ? i.flow?.stalled : undefined
  if (!stalled) return undefined
  return (
    <Tag key="stalled" tone="fail" className="flex-none" title={stalled.reason}>
      stalled
    </Tag>
  )
}

// The issue's queue level as a chip, a level that holds the others in the fail tone; none for the default level.
export function levelChip(i: IssueRow) {
  const f = i.flow
  const name = f?.level || (f?.breakage ? 'breakage' : '')
  if (!name) return undefined
  const by = f?.level_by ? `, set by ${f.level_by}` : ''
  return (
    <Tag key="level" tone={f?.breakage ? 'fail' : undefined} className="flex-none" title={`queue level ${name}${by}`}>
      {name}
    </Tag>
  )
}
