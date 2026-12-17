import { FileText, MessagesSquare } from 'lucide-react'
import { type ReactNode, useContext } from 'react'

import { usePair } from '../../app/wide-link'
import { getTask } from '../../lib/api'
import { findTask } from '../../lib/board'
import { hasCost } from '../../lib/cards'
import { usePoll } from '../../lib/poll'
import { go, openWide, usePanel } from '../../lib/route'
import { useBoard, usePersistent } from '../../lib/store'
import { OpenBtn } from '../../ui/cmd'
import { CostChip } from '../../ui/cost-chip'
import { HeadChips, PageHead } from '../../ui/page-head'
import { WideMark } from '../../ui/marks'
import { TabStrip } from '../../ui/tab-strip'
import { Activity, useActivityCount } from './activity'
import { TaskChains } from './chains'
import { Files, listedFiles } from './files'
import { PagePins } from '../../features/pins'
import { EpicProgress, EpicTasks, PlannerHero, TaskTrack, PartCard } from '../../features/tasks'
import { EpicRefLink } from '../../rows/task-row'
import { openProposals } from '../../features/security'
import { TaskFixture, useTaskTotals } from './shared'
import { TaskMove } from './task-move'
import { NextBlock } from './next'
import { PartsSection, partsChips } from './parts'
import { TaskWide } from './wide'
import { ACTIVITY, CHANGES, FILES, PART, PARTS, RENAMED } from './tabs'

const TABS = [
  { id: ACTIVITY, label: 'Activity', icon: MessagesSquare },
  { id: FILES, label: 'Files', icon: FileText },
] as const

// The tab and its picked item of a wide route that shows task `key`.
function wideTabOf(route: string, key: string) {
  const [head, k, tab, sub] = route.split('/').map(decodeURIComponent)
  return head === 'task' && k === key ? { tab: RENAMED[tab ?? ''] ?? tab, sub } : undefined
}

const capped = (n: number) => (n > 99 ? '99+' : n)

export function TaskPage({ taskKey, tab: routeTab, sub }: { taskKey: string; tab?: string; sub?: string }) {
  const b = useBoard()
  const t = findTask(b, taskKey)
  const [lastTab, setLastTab] = usePersistent('task:tab', 'activity')
  const panel = usePanel()
  const asked = RENAMED[routeTab ?? ''] ?? routeTab
  const last = RENAMED[lastTab] ?? lastTab
  const picked = asked ?? (TABS.some(x => x.id === last) ? last : 'activity')
  const { paired, wideRoute } = usePair()
  // Paired, the tabs open in the wide tab, which shows the picked one; the panel keeps the chains.
  const wide = paired ? wideTabOf(wideRoute, taskKey) : undefined
  const own = picked === CHANGES ? ACTIVITY : picked
  const tab = paired ? wide && (wide.tab ?? picked) : own
  const shown = paired ? wide : { tab: asked, sub }
  const sel = shown?.tab === CHANGES ? shown.sub : undefined
  const fixed = useContext(TaskFixture)
  const polled = usePoll(taskKey, getTask, 10000)
  const { data: detail, err, reload } = fixed ? { ...polled, data: fixed.detail, err: fixed.err ?? '' } : polled
  const { stats, now } = useTaskTotals(detail)

  // From the panel a worktree's diff opens in the wide tab, and paired so does every tab.
  const open = (id: string, ...rest: string[]) => {
    if (panel && (paired || id === CHANGES)) return openWide('task', taskKey, id, ...rest)
    setLastTab(id)
    go('task', taskKey, id, ...rest)
  }
  const sessions = (b?.sessions ?? []).filter(s => s.task === taskKey)
  const nFiles = listedFiles(detail).length + openProposals(detail).length
  const { total, unseen } = useActivityCount(t, taskKey, detail)
  const parts = detail?.parts ?? b?.tasks.find(x => x.key === taskKey)?.parts ?? []
  const move = <TaskMove t={t} taskKey={taskKey} detail={detail} chained={panel} onSent={reload} />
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
      <div className={panel ? 'px-3 pt-2' : undefined}>
        <PageHead
          stack
          lead={<span className="font-mono text-[13px] text-accent">{taskKey}</span>}
          title="Parts"
          meta={<HeadChips items={partsChips(parts)} />}
        />
        <PartsSection parts={parts} taskKey={taskKey} />
      </div>
    )

  if (!panel)
    return (
      <TaskWide
        gates={move}
        t={t}
        taskKey={taskKey}
        detail={detail}
        sessions={sessions}
        tab={picked}
        sub={sub}
        total={total}
        err={err || undefined}
      />
    )

  return (
    <div className="flex flex-col">
      <div className="px-3 pt-2">
        <PageHead
          stack
          lead={<span className="font-mono text-[13px] text-accent">{taskKey}</span>}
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
      <div className="flex min-w-0 flex-col gap-3">
        <TaskTrack t={t} taskKey={taskKey} parts={parts} />
        <PlannerHero t={t} taskKey={taskKey} parts={parts} />
        <PagePins page="task" />
        {!paired && move}
        <div className="flex flex-col empty:hidden">
          <NextBlock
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
            land={asked === CHANGES}
            gated={paired}
          />
        </div>

        {/* Right under the hero its border is the line above the head. */}
        {t?.epic && (
          <section aria-label="Tasks" className="[[data-hero]+div:empty+&>div]:border-t-0">
            <div className="flex h-9 items-center justify-between border-t border-line px-3 text-[11px] font-semibold tracking-wide text-mute uppercase">
              Tasks
              <span className="font-normal tracking-normal normal-case">
                <EpicProgress t={t} />
              </span>
            </div>
            <EpicTasks t={t} />
          </section>
        )}

        <TabStrip
          tabs={TABS.map(({ id, label, icon }) => ({
            id,
            label,
            icon,
            count: detail ? counts[id] : '',
            mark: paired ? <WideMark /> : undefined,
          }))}
          value={tab}
          onChange={id => open(id)}
        />

        {err && <div className="px-3 py-2 text-[13px] text-fail">{err}</div>}
        {!paired && tab === 'activity' && <Activity t={t} taskKey={taskKey} detail={detail} />}
        {!paired && tab === 'files' && (
          <Files
            taskKey={taskKey}
            summary={t?.summary}
            detail={detail}
            sel={sub}
            onSel={n => open('files', n)}
            failed={!!err}
          />
        )}
      </div>
    </div>
  )
}
