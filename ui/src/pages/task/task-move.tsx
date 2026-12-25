import { Stamp } from 'lucide-react'
import { Fragment, useContext } from 'react'

import { DesignBox } from '../../features/tasks'
import { getTask } from '../../lib/api'
import { findTask } from '../../lib/board'
import { usePoll } from '../../lib/poll'
import { useBoard, useLoadedBoard } from '../../lib/store'
import { ReleaseLine } from '../../rows/release-row'
import { Cmd } from '../../ui/cmd'
import { RecordBox } from '../../ui/desk-keys'
import { MoveBlock } from '../../ui/move-block'
import { FOREMAN, leaderCritter, leaderName } from '../leader/leader'
import { chatLock } from './chat-open'
import { MoveBox } from './move'
import { PartAsks } from './part-asks'
import { waitsForYou } from './part-route'
import { openPlannerAsk } from './planner-ask'
import { RolloutAsk, waitingRollouts } from './rollout-ask'
import { TaskFixture } from './shared'

import type { Board, TaskDetail, TaskRow } from '../../lib/types'

// A done task's or finished epic's Release, which waits for the user's tap.
function ReleaseWait({ t }: { t: TaskRow }) {
  const b = useLoadedBoard()
  return (
    <MoveBlock bare critter={leaderCritter(b, FOREMAN)} nick={leaderName(b, FOREMAN)} head="waits for you">
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <span className="text-body">{t.epic ? 'Every task is done.' : 'Every part is done.'}</span>
        <Cmd
          cmd="release"
          args={{ task: t.key }}
          icon={<Stamp className="size-3.5" />}
          label="Release"
          tone="done"
          confirm="Move to Released and purge?"
          title="Move to Released and purge"
        />
      </div>
    </MoveBlock>
  )
}

// The design that waits for the user, while no planner run or question stands before it.
export function designAsked(t: TaskRow | undefined, detail: TaskDetail | null) {
  const plannerTurn =
    !!detail?.waiting || detail?.call === 'running' || detail?.call === 'waiting' || !!openPlannerAsk(detail)
  return (detail?.stage ?? t?.stage) === 'design' && !plannerTurn ? detail?.design : undefined
}

// The task's releases that wait for the user's deploy to prod.
export const waitingProds = (b: Board | null, taskKey: string) =>
  (b?.releases ?? []).filter(r => r.key === taskKey && r.prod === 'manual')

// One task's questions and actions: the planner's question, proposed files, messages, a pending design, the parts'
// asks and, unless the panel task page's hero and chains show them (`chained`), a waiting Release, the rollout checks
// and prod deploys.
export function TaskMove({
  t,
  taskKey,
  detail,
  chained,
  named,
  onSent,
}: {
  t?: TaskRow
  taskKey: string
  detail: TaskDetail | null
  chained?: boolean
  named?: boolean
  onSent?: () => void
}) {
  const b = useBoard()
  const parts = detail?.parts ?? b?.tasks.find(x => x.key === taskKey)?.parts ?? []
  const stage = detail?.stage ?? t?.stage
  const design = designAsked(t, detail)
  const rollouts = chained ? [] : waitingRollouts(b, taskKey)
  const prods = chained ? [] : waitingProds(b, taskKey)
  const asks = [
    design && (
      <RecordBox key="design" row={{ ask: 'design' }} loose>
        <DesignBox
          taskKey={taskKey}
          design={design}
          bare
          unanchored={named}
          locked={chatLock(t, detail)}
          onApproved={onSent}
          onSent={onSent}
        />
      </RecordBox>
    ),
    parts.some(waitsForYou) && (
      <PartAsks
        key="parts"
        taskKey={taskKey}
        parts={parts}
        bare
        amend={detail?.design?.amend}
        proposals={detail?.proposals}
        id={named ? 'task-part-asks-' + taskKey : undefined}
        onSent={onSent}
      />
    ),
    t?.can.release && (t.epic || (!chained && stage === 'done')) && (
      <RecordBox key="release" row={{ ask: 'release' }} loose>
        <ReleaseWait t={t} />
      </RecordBox>
    ),
    ...prods.map(r => <ReleaseLine key={'rel-' + r.url} r={r} hideKey unanchored={named} />),
    ...rollouts.map(r => <RolloutAsk key={'ro-' + r.id} r={r} />),
  ].filter(Boolean)
  const gates = asks.length > 0 && (
    <>
      {asks.map((a, k) => (
        <Fragment key={k}>
          {k > 0 && <div className="-mx-3 border-t border-line" />}
          {a}
        </Fragment>
      ))}
    </>
  )
  return <MoveBox t={t} taskKey={taskKey} detail={detail} gates={gates || undefined} named={named} />
}

// A task's questions on a page that lists several tasks: its detail polled, the block headed by the task.
export function LoadedTaskMove({ taskKey }: { taskKey: string }) {
  const b = useBoard()
  const fixed = useContext(TaskFixture)
  const polled = usePoll(taskKey, getTask, 10000)
  const own = fixed?.detail?.key === taskKey ? fixed.detail : undefined
  return (
    <TaskMove t={findTask(b, taskKey)} taskKey={taskKey} detail={own ?? polled.data} named onSent={polled.reload} />
  )
}
