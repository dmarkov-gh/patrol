import { FileText } from 'lucide-react'
import { type ReactNode } from 'react'

import { Counts, DiffView, patchFiles } from '../../ui/diff'
import { go } from '../../lib/route'
import { hasCost } from '../../lib/cards'
import { useBoard } from '../../lib/store'
import { CostChip } from '../../ui/cost-chip'
import { Age } from '../../ui/marks'
import { Pane, WRow } from '../../ui/widget'
import { Activity } from './activity'
import { chainsOf, TaskChains } from './chains'
import { DiffCard, useTreeDiff } from './diff-tab'
import { fileTone, FileBody, listedFiles, useFileText } from './files'
import { proposalRoute } from './move'
import {
  openProposals,
  proposalDiff,
  ProposalActions,
  ProposalCounts,
  ProposalSummary,
  TargetTag,
} from '../../features/security'
import { treeId } from './repos'
import { Skeleton } from '../../ui/skeleton'
import { useTaskTotals, type Sessions } from './shared'
import { EpicProgress, EpicTasks } from '../../features/tasks'
import { EpicRefLink } from '../../rows/task-row'

import type { Proposal, TaskDetail, TaskRow } from '../../lib/types'

function ChangesWide({
  t,
  taskKey,
  detail,
  sessions,
  sel,
}: {
  t?: TaskRow
  taskKey: string
  detail: TaskDetail | null
  sessions: Sessions
  sel?: string
}) {
  const b = useBoard()
  const parts = detail?.parts ?? b?.tasks.find(x => x.key === taskKey)?.parts ?? []
  const trees = chainsOf(b, t, taskKey, detail, parts).flatMap(c => (c.tree && treeId(c.tree) ? [c.tree] : []))
  const shown = trees.find(r => treeId(r) === sel) ? sel : trees[0] && treeId(trees[0])
  const d = useTreeDiff(taskKey, shown)
  const files = d.diff ? patchFiles(d.diff.patch) : []
  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4 @3xl:flex-row">
      <div className="flex flex-col gap-4 @3xl:w-[26rem] @3xl:flex-none">
        <TaskChains
          wide
          t={t}
          taskKey={taskKey}
          detail={detail}
          parts={parts}
          sessions={sessions}
          sel={shown}
          onDiff={id => go('task', taskKey, 'changes', id)}
        />
        <Pane title="Files" count={d.diff ? files.length : undefined} className="min-h-[15.5rem] flex-1">
          {files.map(f => (
            <WRow
              key={f.path}
              onOpen={() => document.getElementById('f:' + f.path)?.scrollIntoView({ block: 'start' })}
              lead={<FileText className="size-4 text-work" />}
              title={<span className="font-mono">{f.from ? f.from + ' → ' + f.path : f.path}</span>}
              tip={f.path}
              right={<Counts add={f.add} del={f.del} />}
            />
          ))}
          {!files.length && <p className="px-3 py-4 text-[12.5px] text-faint">No changed files.</p>}
        </Pane>
      </div>
      <DiffCard d={d} empty={!trees.length} />
    </div>
  )
}

function ProposalPane({ p }: { p: Proposal }) {
  return (
    <Pane
      className="flex-1"
      title={<span className="font-mono">{p.path}</span>}
      count={
        <>
          <TargetTag p={p} /> · <ProposalCounts p={p} />
        </>
      }
      right={<ProposalActions p={p} />}
    >
      <div className="flex flex-wrap items-baseline gap-x-2 border-b border-line px-3 py-2 text-[12.5px]">
        <span className="t-you tone font-medium">asks you</span>
        <span className="text-faint">·</span>
        <ProposalSummary p={p} />
        <span className="text-faint">{p.author}</span>
        <Age epoch={p.at} className="text-[11px] text-faint" />
      </div>
      <DiffView hunks diff={proposalDiff(p)} />
    </Pane>
  )
}

function FilesWide({
  taskKey,
  summary,
  detail,
  sel,
  failed,
}: {
  taskKey: string
  summary?: string
  detail: TaskDetail | null
  sel?: string
  failed: boolean
}) {
  const card = listedFiles(detail)
  const props = openProposals(detail)
  const first = props.length ? proposalRoute(props[0]) : card[0]?.name
  const known = props.some(p => proposalRoute(p) === sel) || card.some(f => f.name === sel)
  const name = known ? sel : first
  const proposal = props.find(p => proposalRoute(p) === name)
  const text = useFileText(taskKey, proposal ? undefined : name, card.find(f => f.name === name)?.at)
  if (!detail) return <Skeleton failed={failed} />
  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4 @3xl:flex-row">
      <div className="flex min-h-0 flex-col gap-4 @3xl:w-[26rem] @3xl:flex-none">
        {props.length > 0 && (
          <Pane title="Proposed" count={props.length}>
            {props.map(p => (
              <WRow
                key={p.id}
                active={proposalRoute(p) === name}
                onOpen={() => go('task', taskKey, 'files', proposalRoute(p))}
                tone="you"
                title={<span className="font-mono">{p.path}</span>}
                tip={p.why}
                right={<ProposalCounts p={p} />}
              />
            ))}
          </Pane>
        )}
        <Pane title="Card" count={card.length} className="flex-1">
          {card.map(f => (
            <WRow
              key={f.name}
              active={f.name === name}
              onOpen={() => go('task', taskKey, 'files', f.name)}
              lead={<FileText className={'size-4 ' + fileTone(f.name)} />}
              title={<span className="font-mono">{f.name.replace('-' + taskKey, '')}</span>}
              tip={f.name}
              right={<Age epoch={f.at} className="text-faint" />}
            />
          ))}
          {!card.length && <p className="px-3 py-4 text-[12.5px] text-faint">No card yet.</p>}
        </Pane>
      </div>
      {proposal ? (
        <ProposalPane p={proposal} />
      ) : (
        <Pane className="flex-1" title={<span className="font-mono">{name ?? 'Card'}</span>}>
          <div className="min-w-0 px-6 py-5">
            <FileBody name={name} text={text} taskKey={taskKey} summary={summary} />
          </div>
        </Pane>
      )}
    </div>
  )
}

// The task page in a wide tab: the Dock keeps the hero, the planner line and tab strip; this holds the picked view.
export function TaskWide({
  t,
  taskKey,
  detail,
  sessions,
  tab,
  sub,
  total,
  err,
  gates,
}: {
  gates?: ReactNode
  t?: TaskRow
  taskKey: string
  detail: TaskDetail | null
  sessions: Sessions
  tab: string
  sub?: string
  total: number
  err?: string
}) {
  const { stats, now } = useTaskTotals(detail)
  return (
    <div className="flex min-h-0 min-w-0 flex-1 flex-col gap-4">
      {(hasCost(stats) || t?.in_epic) && (
        <div className="flex min-w-0 items-center gap-3">
          {hasCost(stats) && (
            <span className="inline-flex max-w-full rounded-md bg-hover px-2 py-0.5 text-[11.5px] text-mute">
              <CostChip stats={stats} now={now} />
            </span>
          )}
          {t?.in_epic && <EpicRefLink e={t.in_epic} />}
        </div>
      )}
      {gates}
      {err && <div className="text-[13px] text-fail">{err}</div>}
      {t?.epic && (
        <Pane title="Tasks" right={<EpicProgress t={t} />}>
          {/* The first task's line would double the head's. */}
          <div className="-mt-px">
            <EpicTasks t={t} />
          </div>
        </Pane>
      )}
      {tab === 'activity' && (
        <Pane title="Activity" count={total} className="flex-1">
          <Activity t={t} taskKey={taskKey} detail={detail} bare />
        </Pane>
      )}
      {tab === 'changes' && <ChangesWide t={t} taskKey={taskKey} detail={detail} sessions={sessions} sel={sub} />}
      {tab === 'files' && <FilesWide taskKey={taskKey} summary={t?.summary} detail={detail} sel={sub} failed={!!err} />}
    </div>
  )
}
