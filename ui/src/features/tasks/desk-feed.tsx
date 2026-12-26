import { Activity, DeskFeedPane, useActivityCount } from '../../sdk'
import { Timeline } from '../../sdk/patrol'

import type { DeskFeedProps, TaskDetail, TaskRow } from '../../sdk'

// The task's live feed, banter and journal newest first, in the record's room.
export function DeskFeed({
  taskKey,
  t,
  detail,
  ...pane
}: DeskFeedProps & { taskKey: string; t?: TaskRow; detail: TaskDetail | null }) {
  const { total } = useActivityCount(t, taskKey, detail)
  return (
    <DeskFeedPane count={total} {...pane}>
      <Activity bare t={t} taskKey={taskKey} detail={detail} />
    </DeskFeedPane>
  )
}

export const SessionFeed = ({ session, ...pane }: DeskFeedProps & { session: string }) => (
  <DeskFeedPane {...pane}>
    <Timeline filter={{ session }} empty="Nothing yet." />
  </DeskFeedPane>
)
