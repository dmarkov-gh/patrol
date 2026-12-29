import clsx from 'clsx'
import { ArrowLeftRight, Check, CircleHelp, TriangleAlert, X } from 'lucide-react'
import { motion } from 'motion/react'
import { useEffect, useMemo, useState, type ReactNode } from 'react'

import { RefProposals, WaitDep, WaitFeature, WaitSlot } from '../../api/tracker'
import { byQueue, closed, inWork, openIssueGroups, yourState, yours, youIssues } from '../../lib/board'
import { listTip } from '../../crew/tiles'
import { agentName } from '../../lib/names'
import { stages, stepStage } from '../../lib/registry'
import { href } from '../../lib/route'
import { ToneText } from '../../rows/parts'
import { blockersOf, statusLine } from '../../lib/cards'
import { useBoardKey, useIssuePulse, useLoadedBoard, useNow } from '../../lib/store'
import { AskRow } from '../leader/hero'
import { leaderName, STEWARD } from '../leader/leader'

import type { StepOutput } from '../../lib/cards'
import type { IssueRow, StewardView, Tone } from '../../lib/types'

export const STATE_TONE: Record<string, Tone> = {
  new: 'claude',
  asking: 'you',
  working: 'work',
  landed: 'work',
  open: 'idle',
  done: 'done',
  wontfix: 'idle',
  split: 'idle',
  merged: 'idle',
}
export { closed, inWork }
export const first = (t: string) => t.split('\n')[0]
// A landed change in one sentence, with `needs reload` while the running build lacks it.
export function ChangedNote({
  i,
  muted,
  className,
}: {
  i: Pick<IssueRow, 'changed_note' | 'awaits_build'>
  muted?: boolean
  className?: string
}) {
  if (!i.changed_note) return null
  return (
    <span
      className={clsx('block min-w-0 text-12 leading-snug break-words', muted ? 'text-mute' : 'text-fg', className)}
    >
      {i.changed_note}
      {i.awaits_build && (
        <>
          {' · '}
          <ToneText tone="work">needs reload</ToneText>
        </>
      )}
    </span>
  )
}
export function Bullets({ text, className }: { text: string; className?: string }) {
  const lines = text
    .split('\n')
    .map(l => l.trim())
    .filter(Boolean)
  return (
    <ul className={clsx('flex flex-col gap-0.5 text-12 leading-snug text-fg', className)}>
      {lines.map((l, n) => (
        <li key={n} className="flex min-w-0 gap-1.5">
          <span className="flex-none text-done">•</span>
          <span className="min-w-0 break-words">{l}</span>
        </li>
      ))}
    </ul>
  )
}

export const SLOT_WAIT = 'waits for a slot'

// A hold's reason before its first colon, first line only.
export const heldHead = (i: IssueRow) => {
  const line = first(i.flow?.held ?? '').trim()
  return line.split(':')[0].trim() || line
}

export const stewardAsked = (i: IssueRow) => !!i.flow?.held && yours(i)

export type Counts = Pick<StewardView, 'busy' | 'slots'>

// The step of a leader's retry no step has started after yet; undefined when there is none.
const queuedRetry = (i: IssueRow): string | undefined => {
  const e = i.flow?.events?.filter(x => x.kind === 'item.retried').sort((a, b) => b.seq - a.seq)[0]
  if (!e || i.flow?.trail?.some(s => s.started >= e.at)) return undefined
  const p = e.payload
  return typeof p === 'object' && p !== null && 'step' in p && typeof p.step === 'string' ? p.step : ''
}

// What a working issue without a slot reads: a queued retry says so, with the slots taken when known; held is plain.
export const slotWaitText = (i: IssueRow, c?: Counts) => {
  const step = i.flow?.held ? undefined : queuedRetry(i)
  if (step === undefined) return SLOT_WAIT
  const slots = c?.slots ? ` ${c.busy}/${c.slots}` : ''
  return `retry ${step ? step + ' ' : ''}queued · ${SLOT_WAIT}${slots}`
}

export const breakageRefs = (ids: number[]) => ids.map(id => '#' + id).join(', ')

// Why an issue an open breakage holds does not start.
export const heldForReason = (ids: number[]) => `Held: waits for breakage ${breakageRefs(ids)} to land`

export const stateLabel = (i: IssueRow, c?: Counts) => {
  const w = i.flow?.waiting
  if (i.flow?.held) return `stuck · ${heldHead(i)}`
  if (i.state === 'asking') return yourState(i)
  if (i.flow?.held_for?.length) return 'held for ' + breakageRefs(i.flow.held_for)
  if (i.flow?.frozen) return `frozen: waits to start ${i.flow.frozen}`
  if (i.state === 'working' && i.flow?.slot_wait) return slotWaitText(i, c)
  if (i.flow?.state === 'waiting' && w?.reason === WaitFeature && w.ref) return `waits · ${w.ref}`
  if (i.flow?.state === 'waiting' && w?.reason === WaitSlot) return SLOT_WAIT
  if (i.flow?.state === 'waiting' && w?.reason === WaitDep) return 'waits'
  if (i.flow?.state === 'waiting' && w?.ref === RefProposals) return w.ref
  if (i.flow?.state === 'waiting' && w?.reason) return `waits for ${w.ref || w.reason.replace('_', ' ')}`
  if (i.grooming) return 'grooming'
  if (i.flow?.state === 'groomed') return 'groomed'
  return i.state
}
export const stateTone = (i: IssueRow): Tone => {
  if (i.flow?.held) return 'fail'
  if (i.flow?.frozen || (i.state === 'working' && i.flow?.slot_wait)) return 'idle'
  return i.grooming ? 'work' : (STATE_TONE[i.state] ?? 'idle')
}
export const stepText = (i: IssueRow): string =>
  i.flow?.trail?.findLast(s => !s.ended)?.step ?? (i.stage || (i.grooming ? 'plan' : ''))

export const moveChip = (i: IssueRow) =>
  i.move &&
  i.state !== 'asking' &&
  !(i.move !== 'user' && i.state === 'working') && (
    <ToneText key="m" tone={i.move === 'user' ? 'you' : 'work'}>
      {i.move === 'user' ? 'your move' : "steward's move"}
    </ToneText>
  )

const missedBy = (bug: IssueRow) => (bug.flow?.missed_by ? ` · missed by ${bug.flow.missed_by}` : '')

// The issues merged with i, filed by its steps, added as its deps, its bugs and cause; one row per issue and relation,
// a filed row replacing Merged into.
export const relatedOf = (i: IssueRow, all: IssueRow[]) => {
  const deps = new Set((i.flow?.comments ?? []).filter(c => c.kind === 'dep').flatMap(c => c.refs ?? []))
  return all.flatMap(x => {
    if (x.id === i.id) return []
    const rows: { rel: string; x: IssueRow }[] = []
    if (x.flow?.filed_by === i.id) {
      const part = x.flow.parent === i.id
      rows.push({ rel: `${part ? 'Split part' : 'Filed aside'} · ${x.flow.filed_step}`, x })
    } else if (x.id === i.merged_into) rows.push({ rel: 'Merged into', x })
    if (x.id === i.flow?.caused_by) rows.push({ rel: 'Caused by' + missedBy(i), x })
    if (x.flow?.caused_by === i.id) rows.push({ rel: 'Brought bug' + missedBy(x), x })
    if (x.merged_into === i.id) rows.push({ rel: 'Merged here', x })
    if (deps.has(x.id)) rows.push({ rel: 'Dep added by steward', x })
    return rows
  })
}

export const idLink = (i: IssueRow, title?: string, row?: boolean) => (
  <a
    key={i.id}
    data-list-row={row || undefined}
    title={title}
    href={href('issues', 'issue', String(i.id))}
    className="relative z-10 font-mono text-accent hover:underline"
  >
    #{i.id}
  </a>
)

// The open issues the flow handed to the steward, whatever their state.
export const stuckOf = (issues: IssueRow[]) => issues.filter(i => !closed(i) && !!i.flow?.held)

// The steward's queue by state.
export function useQueue() {
  const issues = useBoardKey(b => b.steward.issues)
  return useMemo(() => queueOf(issues), [issues])
}

function queueOf(issues: IssueRow[]) {
  const open = issues.filter(i => !closed(i))
  return {
    issues,
    stuck: stuckOf(issues),
    asking: open.filter(i => i.state === 'asking'),
    applying: open.filter(i => yours(i) && i.state !== 'asking'),
    working: open.filter(inWork),
    fresh: issues.filter(i => i.state === 'new' && !i.grooming),
  }
}

// Your move wins over state; Queued goes by the take queue.
export function boardColumns(issues: IssueRow[]) {
  const mine = youIssues(issues)
  const rest = issues.filter(i => !closed(i) && !yours(i))
  return {
    todo: rest.filter(i => !i.grooming && (i.state === 'new' || i.state === 'open')).sort(byQueue),
    work: rest.filter(inWork),
    yours: mine,
    landed: openIssueGroups(issues).landed,
    closed: issues.filter(closed).sort((x, y) => (y.closed_at ?? y.at) - (x.closed_at ?? x.at)),
  }
}

function stepTone(n: number, at: number) {
  return n === at ? 't-work tone font-medium' : 'text-mute'
}

export function stageTip(st: string, skipped: boolean, held?: string, tip?: string) {
  if (skipped) return `no ${st} step for this issue`
  if (held) return `stuck · ${held}`
  return tip ?? st
}

// Stuck matches the sidebar's mark for an issue handed to the steward.
export const StuckMark = ({ className }: { className?: string }) => (
  <TriangleAlert
    className={clsx('t-fail tone flex-none stroke-[2.5]', className ?? 'size-3')}
    aria-label="stuck"
    role="img"
  />
)

// The deputy's hat, rocking while it judges a question.
export const DeputyMark = ({ className }: { className?: string }) => (
  <svg
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth={2.4}
    strokeLinecap="round"
    strokeLinejoin="round"
    className={clsx('deputy-mark t-work tone flex-none', className ?? 'size-3')}
    role="img"
    aria-label={`${agentName('deputy')} judges`}
  >
    <path d="M7 17L8.2 4h7.6L17 17M2.5 18c4 3 15 3 19 0M7.5 12.5h9" />
    <rect x="10" y="10.8" width="4" height="3.4" fill="currentColor" stroke="none" />
  </svg>
)

// The head chip of a judged issue; a narrow page keeps the hat alone.
export const judgeChip = (i: IssueRow) =>
  i.flow?.judging &&
  !i.flow.ask_taken && (
    <span key="j" className="t-work tone relative inline-flex items-center gap-1">
      <span aria-hidden className="inline-flex">
        <DeputyMark />
      </span>
      <span className="@max-[479px]:sr-only">{agentName('deputy')} judges</span>
    </span>
  )

// Whether the deputy still waits to take the issue's question; turns false by itself at the due time.
export function useDue(i?: IssueRow) {
  const due = (!i?.flow?.ask_taken && i?.flow?.judge_due) || 0
  const [over, setOver] = useState(() => (Date.now() >= due * 1000 ? due : 0))
  useEffect(() => {
    if (!due) return
    const t = setTimeout(() => setOver(due), due * 1000 - Date.now())
    return () => clearTimeout(t)
  }, [due])
  return due > 0 && over !== due
}

// A ring that empties from `from` to `to`, where it stands at the mount without motion.
function DrainRing({ from, to }: { from: number; to: number }) {
  const span = Math.max(1, to - from)
  const [gone] = useState(() => Math.min(span, Math.max(0, Date.now() / 1000 - from)))
  const ring = { cx: 6, cy: 6, r: 4.75, fill: 'none', stroke: 'currentColor', strokeWidth: 2 }
  return (
    <svg viewBox="0 0 12 12" className="size-3 flex-none -rotate-90" aria-hidden>
      <circle {...ring} opacity={0.3} />
      <circle
        {...ring}
        className="deputy-due"
        pathLength={1}
        strokeDasharray={1}
        style={{ strokeDashoffset: gone / span, animationDuration: `${span}s`, animationDelay: `${-gone}s` }}
      />
    </svg>
  )
}

// The seconds until the deputy takes the issue's question, nothing at zero. `narrows`: a narrow page keeps the number.
export function DeputyDue({
  i,
  ring,
  narrows,
  lead,
}: {
  i: IssueRow
  ring?: boolean
  narrows?: boolean
  lead?: string
}) {
  const now = useNow() / 1000
  const due = i.flow?.judge_due ?? 0
  const left = Math.ceil(due - now)
  if (left <= 0 || i.flow?.ask_taken) return null
  return (
    <>
      {lead}
      <span className="t-work tone relative inline-flex items-center gap-1 whitespace-nowrap">
        {ring && <DrainRing key={due} from={i.ask?.at ?? now} to={due} />}
        <span className={narrows ? '@max-[479px]:sr-only' : undefined}>{agentName('deputy')} in </span>
        <span className="tabular-nums">{left}s</span>
      </span>
    </>
  )
}

export function StageMark({
  done,
  failed,
  stuck,
  at,
  ask,
  judged,
}: {
  done: boolean
  failed: boolean
  stuck: boolean
  at: boolean
  ask?: boolean
  judged?: boolean
}) {
  if (stuck) return <StuckMark />
  if (failed) return <X className="t-fail tone size-2.5 stroke-[3]" />
  if (ask && judged) return <DeputyMark />
  if (ask) return <CircleHelp className="t-you tone size-2.5 stroke-[3]" aria-label="asks you" role="img" />
  if (done) return <Check className="size-2.5 stroke-[3] text-done" />
  return <span className={clsx('size-1.5 rounded-full', at ? 'bg-work' : 'bg-mute')} />
}

// The stages an issue's shape leaves out and no step ran in.
export function skippedStages(i: IssueRow): string[] {
  const shape = i.flow?.shape
  if (!shape) return []
  const ran = new Set((i.flow?.trail ?? []).map(s => stepStage(s.step)))
  return [
    ...(shape.design === 'mockup' ? [] : ['mockup']),
    ...(shape.review === 'none' ? ['review'] : []),
    ...(shape.design === 'none' ? ['design'] : []),
  ].filter(st => !ran.has(st))
}

const stagesOf = (i: IssueRow) => stages().filter(st => !skippedStages(i).includes(st))

// The stages a set of rows shares: those any of them draws.
export const stagesOfAll = (rows: IssueRow[]) => stages().filter(st => rows.some(i => stagesOf(i).includes(st)))

const EXCERPT = 140

// A text's first line, cut at a word.
export function excerpt(text: string) {
  const line = first(text).trim()
  if (line.length <= EXCERPT) return line
  return line.slice(0, line.lastIndexOf(' ', EXCERPT) > 0 ? line.lastIndexOf(' ', EXCERPT) : EXCERPT) + '…'
}

// The first thing a step said.
export const stepSaid = (o: StepOutput) =>
  excerpt(o.subject || o.report || blockersOf(o)[0]?.text || o.lines?.[0] || '')

// A stage's current-attempt steps and any groom: its last step, whether that failed, and a tip of status lines over what it said.
export function stageRun(i: IssueRow | undefined, st: string) {
  const flow = i?.flow
  const all = (flow?.trail ?? []).filter(s => stepStage(s.step) === st)
  const groom = all.filter(s => s.step === 'groom')
  const rest = all.filter(s => s.step !== 'groom' && s.attempt === flow?.attempt)
  const last = rest.at(-1) ?? groom.at(-1)
  if (!last) return undefined
  const status =
    rest.length && groom.length
      ? [statusLine('groom', groom), statusLine(st, rest)].join('\n')
      : statusLine(st, rest.length ? rest : groom)
  const said = last.said ?? ''
  const failed = last.result === 'failed' || (last.blockers ?? 0) > 0
  const skipped = st === 'review' && flow ? skippedRound(flow, rest, last.round) : ''
  const tip = said ? status + '\n\n' + said : status
  return { failed, last, round: last.round, tip: skipped ? tip + '\n\n' + skipped : tip }
}

// The line naming the review round the newest accept of this attempt skipped; empty when a review step ran after it.
function skippedRound(flow: NonNullable<IssueRow['flow']>, rest: { id: number }[], round: number) {
  const payload = (e: { payload?: unknown }): Record<string, unknown> =>
    typeof e.payload === 'object' && e.payload !== null ? { ...e.payload } : {}
  const e = (flow.events ?? [])
    .filter(x => x.kind === 'item.accepted' && payload(x).attempt === flow.attempt)
    .sort((a, b) => b.seq - a.seq)[0]
  if (!e || rest.some(s => s.id > Number(payload(e).after))) return ''
  return `round ${round + 1} skipped: accepted by ${e.actor}`
}

// `over` holds the doers of the stages that have any, drawn above their marks and overhanging; `room` is the height every stage reserves for them.
export function Stepper({
  stage,
  i,
  list = i ? stagesOf(i) : stages(),
  inline,
  compact,
  over,
  room,
  busy = Object.keys(over ?? {}),
}: {
  stage: string
  i?: IssueRow
  list?: string[]
  inline?: boolean
  compact?: boolean
  over?: Record<string, ReactNode>
  room?: number
  busy?: string[]
}) {
  const skip = i ? skippedStages(i) : []
  const pulse = useIssuePulse(i?.id ?? 0)
  const at = i?.state === 'landed' ? list.length : list.indexOf(stage)
  const raised = list.some(st => !!over?.[st])
  const align = raised ? 'items-end' : 'items-start'
  return (
    <div
      className={clsx(
        'flex',
        align,
        inline ? 'flex-none leading-none' : 'min-w-0 flex-wrap gap-y-1 text-meta leading-[18px]',
      )}
    >
      {list.map((st, n) => {
        const run = stageRun(i, st)
        const stuck = n === at && !!i?.flow?.held
        const asks = n === at && i?.state === 'asking'
        const tip = stageTip(st, skip.includes(st), stuck ? i?.flow?.held : undefined, run?.tip)
        const failed = !!run?.failed && n !== at && !busy.includes(st)
        return (
          <span key={st} className={clsx('flex flex-none', align)}>
            <span className="flex flex-col items-start">
              {raised && (
                <span
                  aria-hidden={!over?.[st]}
                  className="pointer-events-none relative self-stretch"
                  style={{ height: room }}
                >
                  {over?.[st] && (
                    <span
                      className={clsx(
                        'absolute bottom-0 flex justify-center',
                        n === 0 ? 'left-0 w-max min-w-full' : 'inset-x-0',
                      )}
                    >
                      <span className="pointer-events-auto flex-none">{over[st]}</span>
                    </span>
                  )}
                </span>
              )}
              <span
                title={asks && !stuck ? `asks you · ${tip}` : tip}
                className={clsx(
                  'inline-flex h-[18px] items-center gap-1',
                  skip.includes(st) ? 'text-faint line-through' : stepTone(n, at),
                )}
              >
                <motion.span
                  key={n === at ? pulse : 0}
                  initial={n === at && pulse ? { scale: 2.2, opacity: 0.3 } : false}
                  animate={{ scale: 1, opacity: 1 }}
                  transition={{ duration: 0.5 }}
                  className="flex size-3 flex-none items-center justify-center"
                >
                  {!skip.includes(st) && (
                    <StageMark
                      done={n < at && !busy.includes(st)}
                      failed={failed}
                      stuck={stuck}
                      at={n === at}
                      ask={asks}
                    />
                  )}
                </motion.span>
                <span className={compact ? 'hidden' : clsx('inline-grid', n !== at && '@max-[479px]:hidden')}>
                  <span className="col-start-1 row-start-1">{st}</span>
                  <span aria-hidden className="invisible col-start-1 row-start-1 font-medium">
                    {st}
                  </span>
                </span>
              </span>
            </span>
            {n < list.length - 1 && (
              <span className="flex h-[18px] flex-none items-center">
                <span
                  className={clsx(
                    'relative flex h-px flex-none items-center justify-center',
                    compact ? 'mx-0.5' : 'mx-1.5',
                    st === 'code' && 'w-5',
                    st !== 'code' && (compact ? 'w-2' : 'w-3'),
                    n < at ? 'bg-done' : 'bg-faint/60 dark:bg-line',
                  )}
                >
                  {st === 'code' && (
                    <ArrowLeftRight className={clsx('absolute size-3 bg-panel', n < at ? 'text-done' : 'text-mute')} />
                  )}
                </span>
              </span>
            )}
          </span>
        )
      })}
    </div>
  )
}

// A question for the user inside the hero: the steward with its hand up, the issue, a tap to answer.
export function AskLine({ i, laned }: { i: IssueRow; laned?: boolean }) {
  return (
    <AskRow
      role={STEWARD}
      refText={'#' + i.id}
      text={first(i.text)}
      to={['issues', 'issue', String(i.id)]}
      step={laned ? undefined : stepText(i) || undefined}
      face={judgedFace(i)}
    />
  )
}

const judgedFace = (i: IssueRow) => (i.flow?.judging ? <DeputyMark className="size-5" /> : undefined)

// A held issue inside the hero: the steward's question when it asked, else the full hold reason; a tap to the issue.
export function StuckLine({ i, laned }: { i: IssueRow; laned?: boolean }) {
  const name = leaderName(useLoadedBoard(), STEWARD)
  const asked = stewardAsked(i)
  return (
    <AskRow
      role={STEWARD}
      refText={'#' + i.id}
      text={asked ? `${name} asks you · ${heldHead(i)}` : `stuck · ${first(i.flow?.held ?? '').trim()}`}
      verb={asked ? 'Answer' : 'Open'}
      to={['issues', 'issue', String(i.id)]}
      lead={<StuckMark />}
      step={laned ? undefined : stepText(i) || undefined}
      face={judgedFace(i)}
    />
  )
}

const ASKS_MAX = 4

// The hero's your-move rows: the first four, then `+N more` to Your move on the Board page.
export function AskLines({ rows, laned }: { rows: IssueRow[]; laned: Set<number> }) {
  const hidden = rows.slice(ASKS_MAX)
  return (
    <>
      {rows.slice(0, ASKS_MAX).map(i => {
        const l = laned.has(i.id)
        return i.flow?.held ? <StuckLine key={i.id} i={i} laned={l} /> : <AskLine key={i.id} i={i} laned={l} />
      })}
      {hidden.length > 0 && (
        <a
          href={href('issues', 'board') + '#st-board-yours'}
          title={listTip(hidden.map(i => '#' + i.id + ' ' + first(i.text)))}
          className="block w-fit text-meta text-mute hover:text-fg"
        >
          +{hidden.length} more
        </a>
      )}
    </>
  )
}
