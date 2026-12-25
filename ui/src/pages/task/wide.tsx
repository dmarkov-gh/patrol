import { FileText } from 'lucide-react'

import { DiffView } from '../../ui/diff'
import { go } from '../../lib/route'
import { useBoard } from '../../lib/store'
import { Age } from '../../ui/marks'
import { Pane, WRow } from '../../ui/widget'
import { chainsOf } from './chains'
import { DiffCard, useTreeDiff } from './diff-tab'
import { fileTone, FileBody, listedFiles, useFileText } from './files'
import { PROPOSAL_ANCHOR, proposalRoute } from './move'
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

import type { Proposal, TaskDetail, TaskRow } from '../../lib/types'

// The diff of the worktree `sel` picks, else the first.
function ChangesWide({
  t,
  taskKey,
  detail,
  sel,
}: {
  t?: TaskRow
  taskKey: string
  detail: TaskDetail | null
  sel?: string
}) {
  const b = useBoard()
  const parts = detail?.parts ?? b?.tasks.find(x => x.key === taskKey)?.parts ?? []
  const trees = chainsOf(b, t, taskKey, detail, parts).flatMap(c => (c.tree && treeId(c.tree) ? [c.tree] : []))
  const shown = trees.find(r => treeId(r) === sel) ? sel : trees[0] && treeId(trees[0])
  const d = useTreeDiff(taskKey, shown)
  return <DiffCard d={d} empty={!trees.length} />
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
      <div className="flex flex-wrap items-baseline gap-x-2 border-b border-line px-3 py-2 text-12h">
        <span className="t-you tone font-medium">asks you</span>
        <span className="text-faint">·</span>
        <ProposalSummary p={p} />
        <span className="text-faint">{p.author}</span>
        <Age epoch={p.at} className="text-time text-faint" />
      </div>
      <DiffView hunks diff={proposalDiff(p)} />
    </Pane>
  )
}

// The proposed files and the card's over the picked one.
export function FilesWide({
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
    <div className="flex min-h-0 flex-1 flex-col gap-4">
      <div className="flex min-h-0 flex-col gap-4">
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
          {!card.length && <p className="px-3 py-4 text-12h text-faint">No card yet.</p>}
        </Pane>
      </div>
      {proposal ? (
        <section id={PROPOSAL_ANCHOR} className="flex min-h-0 flex-1 scroll-mt-2 flex-col">
          <ProposalPane p={proposal} />
        </section>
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

// The picked Changes or Files view of the task page in a Bridge tab too narrow for Bridge.
export function TaskWide({
  t,
  taskKey,
  detail,
  tab,
  sub,
  err,
}: {
  t?: TaskRow
  taskKey: string
  detail: TaskDetail | null
  tab: 'changes' | 'files'
  sub?: string
  err?: string
}) {
  return (
    <div className="flex min-h-0 min-w-0 flex-1 flex-col gap-4 p-3">
      {tab === 'changes' && <ChangesWide t={t} taskKey={taskKey} detail={detail} sel={sub} />}
      {tab === 'files' && <FilesWide taskKey={taskKey} summary={t?.summary} detail={detail} sel={sub} failed={!!err} />}
    </div>
  )
}
