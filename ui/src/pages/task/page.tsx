import { FileText, GitCompare, MessagesSquare } from 'lucide-react'
import { type ReactNode, useContext, useEffect } from 'react'

import { flashTo } from '../../app/hooks'
import { getTask } from '../../lib/api'
import { findTask } from '../../lib/board'
import { hasCost } from '../../lib/cards'
import { usePoll } from '../../lib/poll'
import { go, openWide, useOpensWide } from '../../lib/route'
import { useBoard, usePersistent } from '../../lib/store'
import { OpenBtn } from '../../ui/cmd'
import { CostChip } from '../../ui/cost-chip'
import { HeadChips, PageHead } from '../../ui/page-head'
import { TabStrip } from '../../ui/tab-strip'
import { Activity, useActivityCount } from './activity'
import { TaskChains } from './chains'
import { Files, listedFiles } from './files'
import { PagePins } from '../../features/pins'
import { EpicProgress, EpicTasks, PlannerHero, TaskTrack, PartCard } from '../../features/tasks'
import { EpicRefLink } from '../../rows/task-row'
import { openProposals } from '../../features/security'
import { TaskFixture, useTaskTotals } from './shared'
import { PROPOSAL_ANCHOR } from './move'
import { TaskMove } from './task-move'
import { NextBlock } from './next'
import { PartsSection, partsChips } from './parts'
import { TaskWide } from './wide'
import { ACTIVITY, CHANGES, FILES, PART, PARTS, RENAMED } from './tabs'

import type { TaskRow } from '../../lib/types'

const TABS = [
  { id: ACTIVITY, label: 'Activity', icon: MessagesSquare },
  { id: FILES, label: 'Files', icon: FileText },
] as const

const CHANGES_TAB = { id: CHANGES, label: 'Changes', icon: GitCompare }

const capped = (n: number) => (n > 99 ? '99+' : n)

// The task's record, read anew every ten seconds; the kit and the tests give their own.
export function useTaskDetail(taskKey: string) {
  const fixed = useContext(TaskFixture)
  const { data, err, reload } = usePoll(taskKey, getTask, 10000)
  return fixed ? { detail: fixed.detail, err: fixed.err ?? '', reload } : { detail: data, err, reload }
}

// The tasks of an epic under their progress.
export function EpicSection({ t, className }: { t: TaskRow; className?: string }) {
  return (
    <section aria-label="Tasks" className={className}>
      <div className="flex h-9 items-center justify-between border-t border-line px-3 text-label font-semibold tracking-wide text-mute uppercase">
        Tasks
        <span className="font-normal tracking-normal normal-case">
          <EpicProgress t={t} />
        </span>
      </div>
      <EpicTasks t={t} />
    </section>
  )
}

// The task in Lookout and in a Bridge tab too narrow for Bridge.
export function TaskPage({ taskKey, tab: routeTab, sub }: { taskKey: string; tab?: string; sub?: string }) {
  const b = useBoard()
  const t = findTask(b, taskKey)
  const [lastTab, setLastTab] = usePersistent('task:tab', 'activity')
  const opensWide = useOpensWide()
  const asked = RENAMED[routeTab ?? ''] ?? routeTab
  const last = RENAMED[lastTab] ?? lastTab
  const picked = asked ?? (TABS.some(x => x.id === last) ? last : 'activity')
  const tab = picked === CHANGES ? ACTIVITY : picked
  const sel = asked === CHANGES ? sub : undefined
  const { detail, err, reload } = useTaskDetail(taskKey)
  const { stats, now } = useTaskTotals(detail)
  // Waits for the detail, which grows the blocks above the tab strip; flashTo's frame runs after the shell's scroll reset.
  const toChanges = !opensWide && picked === CHANGES && (detail != null || !!err)
  useEffect(() => {
    if (toChanges) return flashTo('t-view')
  }, [toChanges, sub])
  const toProposal = !opensWide && picked === FILES && !!sub?.startsWith('proposal-') && detail != null
  useEffect(() => {
    if (toProposal) return flashTo(PROPOSAL_ANCHOR)
  }, [toProposal, sub])

  const open = (id: string, ...rest: string[]) => {
    if (opensWide && id === CHANGES) return openWide('task', taskKey, id, ...rest)
    setLastTab(id)
    go('task', taskKey, id, ...rest)
  }
  const sessions = (b?.sessions ?? []).filter(s => s.task === taskKey)
  const nFiles = listedFiles(detail).length + openProposals(detail).length
  const { total, unseen } = useActivityCount(t, taskKey, detail)
  const parts = detail?.parts ?? b?.tasks.find(x => x.key === taskKey)?.parts ?? []
  const counts: Record<string, ReactNode> = {
    activity: (
      <>
        {unseen > 0 && (
          <>
            <span className="t-accent tone">{capped(unseen)}</span> ·{' '}
          </>
        )}
        {capped(total)}
      </>
    ),
    files: nFiles,
  }

  if (routeTab === PART)
    return (
      <PartCard
        taskKey={taskKey}
        id={sub ?? ''}
        part={parts.find(p => String(p.id) === sub)}
        parts={parts}
        detail={detail}
        onSent={reload}
      />
    )

  if (routeTab === PARTS)
    return (
      <div className="px-3 pt-2">
        <PageHead
          stack
          lead={<span className="font-mono text-body text-accent">{taskKey}</span>}
          title="Parts"
          meta={<HeadChips items={partsChips(parts)} />}
        />
        <PartsSection parts={parts} taskKey={taskKey} />
      </div>
    )

  const head = (
    <div className="px-3 pt-2">
      <PageHead
        stack
        lead={<span className="font-mono text-body text-accent">{taskKey}</span>}
        title={t?.summary}
        right={t?.url && <OpenBtn href={t.url} title="Open in Jira" />}
        meta={<HeadChips items={[t?.status, hasCost(stats) && <CostChip key="c" stats={stats} now={now} />]} />}
      />
      {t?.in_epic && (
        <div className="pb-2">
          <EpicRefLink e={t.in_epic} />
        </div>
      )}
    </div>
  )
  // A diff read in place stands under a Changes tab while the route is on it.
  const view = opensWide ? tab : picked
  const tabs = [...TABS, ...(view === CHANGES ? [CHANGES_TAB] : [])]
  const strip = (
    <TabStrip
      tabs={tabs.map(({ id, label, icon }) => ({
        id,
        label,
        icon,
        count: detail ? counts[id] : '',
      }))}
      value={view}
      onChange={id => open(id)}
    />
  )
  const failed = err && <div className="px-3 py-2 text-body text-fail">{err}</div>
  const shown =
    !opensWide && (view === CHANGES || view === FILES) ? (
      <TaskWide t={t} taskKey={taskKey} detail={detail} tab={view} sub={sub} err={err || undefined} />
    ) : (
      <>
        {view === ACTIVITY && <Activity t={t} taskKey={taskKey} detail={detail} />}
        {view === FILES && (
          <Files
            taskKey={taskKey}
            summary={t?.summary}
            detail={detail}
            sel={sub}
            onSel={n => open('files', n)}
            failed={!!err}
          />
        )}
      </>
    )

  return (
    <div className="flex flex-col">
      {head}
      <div className="flex min-w-0 flex-col gap-3">
        <TaskTrack t={t} taskKey={taskKey} parts={parts} />
        <PlannerHero t={t} taskKey={taskKey} parts={parts} />
        <PagePins page="task" />
        <TaskMove t={t} taskKey={taskKey} detail={detail} chained onSent={reload} />
        <div className="flex flex-col empty:hidden">
          <NextBlock
            t={t}
            taskKey={taskKey}
            items={detail?.items ?? []}
            parts={parts}
            canEdit={!!detail?.can_edit_items}
            onChanged={reload}
          />
          <TaskChains
            t={t}
            taskKey={taskKey}
            detail={detail}
            parts={parts}
            sessions={sessions}
            sel={sel}
            onDiff={id => open(CHANGES, id)}
            land={opensWide && asked === CHANGES}
          />
        </div>
        {/* Right under the hero its border is the line above the head. */}
        {t?.epic && <EpicSection t={t} className="[[data-hero]+div:empty+&>div]:border-t-0" />}
        <section id="t-view" aria-label="Task view" className="flex min-w-0 scroll-mt-2 flex-col gap-3">
          {strip}
          {failed}
          {shown}
        </section>
      </div>
    </div>
  )
}
