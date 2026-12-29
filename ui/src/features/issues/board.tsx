import clsx from 'clsx'
import { MessageSquare } from 'lucide-react'
import { memo } from 'react'

import {
  Age,
  approvalsOf,
  Author,
  authorName,
  boardColumns,
  breakageRefs,
  closed,
  commentCount,
  CompactLane,
  first,
  FLASH,
  FoldRows,
  shownRows,
  heldForReason,
  href,
  intakeOn,
  inWork,
  IssueDoer as Doer,
  Lanes,
  LeaderBoardPage,
  matchRow,
  PlanMark,
  planOfIssue,
  QueuedFold,
  RunControl,
  sameList,
  skippedStages,
  slotWaitText,
  Stamp,
  stageNow,
  stageRun,
  stages,
  stagesOfAll,
  stepStage,
  stateLabel,
  stateTone,
  StepMenu,
  stepText,
  STEWARD,
  StuckMark,
  ToneText,
  useBefore,
  useBoardKey,
  useNow,
  usePersistent,
  useSteward,
  useWidth,
  Who,
  type DotTone,
  type Placed,
  type QueuedRow,
  type StepperGroup,
  type Track,
} from '../../sdk'
import { BOARD_ID } from '../../sdk/feature'
import { issueActs, levelChip, runHeld, stallChip } from './issue-actions'
import { placeCrew } from './hero'
import { IssueLine, KindMenu } from './issues'
import { IssuePeek, StepPeek } from './peek'

import type { IssueCategory, IssueRow, StewardCounts as Counts, StewardView } from '../../sdk'

const CHIP = 'flex-none rounded bg-hover px-1.5 py-px text-time text-mute'
const PREFIX = BOARD_ID.issues
const NO_KINDS: IssueCategory[] = []
const rowId = (id: number) => PREFIX + '-row-' + id

const runOf = (g: IssueRow, align?: 'left' | 'right') => (
  <RunControl
    align={align}
    issue
    target={String(g.id)}
    run={g.flow?.run}
    held={runHeld(g)}
    blocked={g.flow?.held_for?.length ? heldForReason(g.flow.held_for) : undefined}
  />
)

const actOf = (g: IssueRow) => (
  <span className="flex items-center gap-1">
    <StepMenu acts={issueActs(g)} />
    {runOf(g)}
  </span>
)

const byAuthor = (i: IssueRow) => (
  <>
    <span className="max-w-24 truncate text-mute" title={i.source}>
      <Author who={i.source} />
    </span>
    <span className="text-mute">{i.category}</span>
    {i.size && <span className={clsx(CHIP, 'font-mono')}>{i.size}</span>}
  </>
)

// The ref's hover card, the level chip over it.
const peekOf = (i: IssueRow) => {
  const level = levelChip(i)
  return level ? (
    <span className="flex flex-col items-start gap-2">
      {level}
      <IssuePeek i={i} />
    </span>
  ) : (
    <IssuePeek i={i} />
  )
}

// The author, kind and size after a row's title; a stuck issue's mark and a state other than working before them.
function EndOf({ i }: { i: IssueRow }) {
  const busy = useBoardKey(b => b.steward.busy)
  const slots = useBoardKey(b => b.steward.slots)
  const c = { busy, slots }
  const wide = useWidth() >= 480
  const label = stateLabel(i, c)
  return (
    <>
      {i.flow?.held && <StuckMark />}
      {wide && !i.flow?.held && label !== 'working' && (
        <span className="max-w-36 truncate" title={'state · ' + label}>
          <ToneText tone={stateTone(i)}>{label}</ToneText>
        </span>
      )}
      {levelChip(i)}
      {stallChip(i)}
      {byAuthor(i)}
    </>
  )
}

const moreOf = (i: IssueRow) => {
  const talk = commentCount(i)
  return (
    <>
      {talk > 0 && (
        <span className="inline-flex items-center gap-1 text-meta text-mute tabular-nums" title={`${talk} comments`}>
          <MessageSquare className="size-3.5" />
          {talk}
        </span>
      )}
      <Stamp>
        <Age epoch={i.at} />
      </Stamp>
    </>
  )
}

// Who filed the issue, as a critter head with the name in its tip.
function AuthorHead({ who }: { who: string }) {
  const areas = useBoardKey(b => b.areas)
  return (
    <span title={authorName(who, areas)} className="flex">
      <Who who={who} head />
    </span>
  )
}

const stoppedOf = (i: IssueRow) => !!i.flow?.frozen || i.flow?.run === 'stop'

const toneOf = (i: IssueRow): DotTone => {
  if (i.flow?.held) return 'fail'
  if (i.state === 'asking') return 'you'
  if (stoppedOf(i)) return 'idle'
  return 'work'
}

// What the issue does now, as the current dot's word: ask, stuck, the running step, preview, wait, else its stage.
export function activity(i: IssueRow, stage: string) {
  if (i.state === 'asking') return 'ask'
  if (i.flow?.held) return 'stuck'
  const running = i.flow?.trail?.filter(st => st.attempt === i.flow?.attempt && !st.ended).at(-1)
  if (running) return running.step
  if (i.flow?.preparing) return 'preview'
  if (i.flow?.ask_wait || i.flow?.slot_wait || i.flow?.state === 'waiting' || i.flow?.state === 'groomed') return 'wait'
  return stage
}

// What a waiting issue waits for, in a few words.
export function waitWord(i: IssueRow) {
  const after = i.flow?.after ?? []
  if (after.length) return 'after ' + after.map(d => '#' + d).join(', ')
  if (i.flow?.ask_wait) return i.flow.ask_wait
  if (i.flow?.limit_wait) return `waits for a free ${i.flow.next_step ?? 'step'} run`
  if (i.flow?.slot_wait) return 'waits for a slot'
  return i.flow?.wait ?? ''
}

// The words the list row of a waiting issue shows, which its record says too.
export const rowWait = (i: IssueRow, counts?: Counts): string | undefined => {
  if (closed(i) || i.state === 'landed' || i.state === 'asking') return undefined
  if (inWork(i)) return activity(i, '') === 'wait' ? waitWord(i) || undefined : undefined
  return i.flow?.held_for?.length ? stateLabel(i, counts) : waitWord(i) || stateLabel(i)
}

// The gap of `list` an approval at `bind` stands in: after the groom (part of plan), else before the bound step's
// stage; a stage the track leaves out gives the gap before the next one it has.
function approvalGap(bind: string, list: string[]) {
  const groomed = bind === 'after:groom'
  if (groomed && list.includes('plan')) return list.indexOf('plan') + 1
  const step = bind.slice(bind.indexOf(':') + 1)
  const all = stages()
  const from = all.indexOf(groomed ? 'plan' : stepStage(step) || step)
  const n = from < 0 ? -1 : list.findIndex(st => all.indexOf(st) >= from)
  return n < 0 ? list.length : n
}

// An issue's StageTrack: its stages, the current one with what it does now, its tone, round, skipped and failed stages,
// and its approvals.
export function issueTrack(i: IssueRow, list: string[], here: Placed[]): Track {
  const stage = stageNow(i, here)
  const skip = skippedStages(i)
  const at = i.state === 'landed' ? list.length : list.indexOf(stage)
  const marks = approvalsOf(i).map(a => ({ ...a, at: approvalGap(a.bind, list) }))
  return {
    ...(marks.length ? { marks } : {}),
    label: activity(i, stage),
    steps: list,
    at,
    tone: toneOf(i),
    asks: i.state === 'asking',
    ...(i.flow?.judging ? { judged: true } : {}),
    stuck: !!i.flow?.held,
    round: stageRun(i, stage)?.round,
    skipped: n => skip.includes(list[n]),
    failed: n => !!stageRun(i, list[n])?.failed,
    peek: n => <StepPeek i={i} st={list[n]} n={n} at={at} skipped={skip.includes(list[n])} />,
  }
}

// The doers at the issue's current stage, at most three, with their tools.
export function issueHead(i: IssueRow, here: Placed[]) {
  const stage = stageNow(i, here)
  const doers = here.filter(p => p.stage === stage)
  const shown = doers.length ? doers : here.slice(0, 1)
  return shown.length > 0 && shown.slice(0, 3).map(p => <Doer key={p.key} p={p} size={22} />)
}

const metaOf = (i: IssueRow, stopped: boolean, wait: string) => {
  if (i.flow?.held_for?.length) return 'held for ' + breakageRefs(i.flow.held_for)
  return stopped ? 'stopped' : wait
}

function compactLane(i: IssueRow, list: string[], here: Placed[], run?: boolean) {
  const stopped = stoppedOf(i)
  const wait = waitWord(i)
  return (
    <CompactLane
      refText={'#' + i.id}
      to={href('issues', 'issue', String(i.id))}
      title={first(i.text)}
      peek={peekOf(i)}
      quiet={stopped}
      end={
        <>
          <PlanMark i={i} />
          {levelChip(i)}
          {stallChip(i)}
          <AuthorHead who={i.source} />
          {run && <StepMenu acts={issueActs(i)} />}
        </>
      }
      track={issueTrack(i, list, here)}
      head={issueHead(i, here)}
      meta={metaOf(i, stopped, wait)}
      run={run ? runOf(i) : undefined}
    />
  )
}

const samePlaced = (a: Placed[], b: Placed[]) =>
  a.length === b.length &&
  a.every((p, n) => p.key === b[n].key && p.stage === b[n].stage && p.tip === b[n].tip && p.s === b[n].s)

const NO_DOERS: Placed[] = []

type LanesProps = { rows: IssueRow[]; run?: boolean }
const sameLanes = (a: LanesProps, b: LanesProps) => a.run === b.run && sameList(a.rows, b.rows)

// A compact lane drawn again only when its row, its stages, its doers or its run control moved.
const IssueLane = memo(
  function IssueLane({ i, list, here, run }: { i: IssueRow; list: string[]; here: Placed[]; run?: boolean }) {
    return (
      <div id={rowId(i.id)} className={clsx('-mx-3 rounded-lg px-3', FLASH)}>
        {compactLane(i, list, here, run)}
      </div>
    )
  },
  (a, b) => a.i === b.i && a.run === b.run && sameList(a.list, b.list) && samePlaced(a.here, b.here),
)

const StewardLanes = memo(function StewardLanes({ rows, run }: LanesProps) {
  const sessions = useBoardKey(b => b.sessions)
  const at = placeCrew(undefined, rows, sessions)
  const before = useBefore()
  if (!before) {
    const list = stagesOfAll(rows)
    return (
      <div className="flex flex-col">
        {rows.map(i => (
          <IssueLane key={i.id} i={i} list={list} here={at.get(String(i.id)) ?? NO_DOERS} run={run} />
        ))}
      </div>
    )
  }
  return (
    <Lanes
      full
      issues={rows}
      list={stagesOfAll(rows)}
      at={at}
      act={run ? actOf : undefined}
      end={i => <EndOf i={i} />}
      more={moreOf}
    />
  )
}, sameLanes)

// What a queued issue waits for: its flow's wait, a slot, else the stage it stands at.
const queuedRow = (i: IssueRow, c: Counts): QueuedRow => {
  const wait = i.flow?.wait || (i.flow?.slot_wait ? slotWaitText(i, c) : '') || stepText(i)
  return {
    key: '#' + i.id,
    id: rowId(i.id),
    refText: '#' + i.id,
    to: href('issues', 'issue', String(i.id)),
    title: first(i.text),
    tip: [first(i.text), wait].filter(Boolean).join(' · '),
    peek: peekOf(i),
    run: runOf(i, 'right'),
    note:
      wait || levelChip(i) || planOfIssue(i) ? (
        <span className="flex min-w-0 items-center gap-1.5 phone:flex-wrap">
          <PlanMark i={i} />
          {levelChip(i)}
          {wait && (
            <span className="min-w-0 truncate phone:flex-1 phone:basis-32">
              <ToneText tone="idle">{wait}</ToneText>
            </span>
          )}
        </span>
      ) : undefined,
  }
}

const HOUR = 3600

// What the steward says over its queue: the intake, an empty queue, full slots, else the order.
export function queuedLines(c: StewardView, todo: IssueRow[], intake: boolean): string[] {
  if (!intake) return ['Intake off: nothing new starts until you turn it on']
  if (!todo.length) return ['All done: the queue is empty']
  return [
    ...(c.says?.queued ?? []),
    c.slots > 0 && c.busy >= c.slots ? `Every slot is busy: ${c.busy} of ${c.slots}` : '',
    `Next by queue order: #${todo[0].id}`,
  ].filter(Boolean)
}

// What the steward says over what it closed: the last hours' count, the last issue's time and cost.
export function closedLines(c: StewardView, closedRows: IssueRow[], now: number): string[] {
  const recent = closedRows.filter(i => (i.closed_at ?? 0) > now - 3 * HOUR)
  const last = closedRows[0]
  const st = last?.flow?.stats
  return [
    ...(c.says?.closed ?? []),
    recent.length
      ? `Closed ${recent.length} issue${recent.length === 1 ? '' : 's'} in the last 3 hours`
      : 'Nothing closed in the last 3 hours',
    last && st && st.minutes > 0 ? `Spent ${st.minutes} minutes on the last one, #${last.id}` : '',
    last ? `Last closed: #${last.id} ${first(last.text)}` : '',
  ].filter(Boolean)
}

const IssueLines = ({ id, rows }: { id: string; rows: IssueRow[] }) => (
  <FoldRows
    id={id}
    rows={rows}
    n={shownRows()}
    match={(i, q) => matchRow({ refText: '#' + i.id, title: first(i.text) }, q)}
    render={i => (
      <li key={i.id} className="min-w-0">
        <IssueLine i={i} />
      </li>
    )}
  />
)

// The steward's groups: Your move, In work, Queued, Landed, Closed; `kinds` narrows them in the Compare look only.
export function useStewardGroups(kinds: IssueCategory[] = NO_KINDS): StepperGroup[] {
  const c = useSteward()
  const before = useBefore()
  const intake = useBoardKey(b => intakeOn(b, STEWARD))
  const now = useNow(30_000) / 1000
  const speaker = <Who who="steward" head />
  const only = before ? kinds : NO_KINDS
  const cols = boardColumns(c.issues.filter(i => !only.length || only.includes(i.category)))
  const refs = (rows: IssueRow[]) => rows.map(i => '#' + i.id)
  return [
    {
      id: 'yours',
      title: 'Your move',
      tone: 'you',
      n: cols.yours.length,
      refs: refs(cols.yours),
      body: <StewardLanes rows={cols.yours} />,
    },
    {
      id: 'work',
      title: 'In work',
      n: cols.work.length,
      refs: refs(cols.work),
      body: <StewardLanes rows={cols.work} run />,
    },
    {
      id: 'queued',
      title: 'Queued',
      fold: 'steward:board:queued',
      ticker: queuedLines(c, cols.todo, intake),
      speaker,
      n: cols.todo.length,
      refs: refs(cols.todo),
      body: <QueuedFold id="steward:board:queued" rows={cols.todo.map(i => queuedRow(i, c))} />,
    },
    {
      id: 'landed',
      title: 'Landed',
      tone: 'work',
      fold: 'steward:board:landed',
      n: cols.landed.length,
      refs: refs(cols.landed),
      body: <IssueLines id="steward:board:landed" rows={cols.landed} />,
    },
    {
      id: 'closed',
      title: 'Closed',
      tone: 'done',
      fold: 'steward:board:closed',
      ticker: closedLines(c, cols.closed, now),
      speaker,
      n: cols.closed.length,
      refs: refs(cols.closed),
      body: <IssueLines id="steward:board:closed" rows={cols.closed} />,
    },
  ]
}

export const useKinds = () => usePersistent<IssueCategory[]>('steward:board:kinds', NO_KINDS)

// The Kind menu in the Board's head: it narrows every group.
export function KindFilter() {
  const [kinds, setKinds] = useKinds()
  return <KindMenu kinds={kinds} onChange={setKinds} />
}

// Drawn again only for a move of the slices it reads, not for every frame of the page.
export const Board = memo(function Board() {
  const [kinds] = useKinds()
  const before = useBefore()
  return (
    <LeaderBoardPage prefix={PREFIX} groups={useStewardGroups(kinds)} right={before ? <KindFilter /> : undefined} />
  )
})

export const BOARD_PREFIX = PREFIX
