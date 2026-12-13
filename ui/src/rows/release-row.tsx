import { Tag as TagIcon } from 'lucide-react'

import { findTask, releaseAnchor, serviceOf } from '../lib/board'
import { releaseState, stepTone } from '../lib/release'
import { useBoard } from '../lib/store'
import { ActLine, TypeIcon } from '../ui/marks'
import { releaseActions } from './items'
import { Meta, RefText, RowFrame, TaskKey, ToneText } from './parts'

import type { ReleaseRow } from '../lib/types'

const useStaleEnvs = (r: ReleaseRow, skip?: boolean) => {
  const run = findTask(useBoard(), r.key ?? '')?.runs?.find(x => x.service === serviceOf(r.name))
  if (skip || !run || r.tag === 'not tagged') return []
  return [
    run.stage !== r.tag && { env: 'stage', version: run.stage },
    run.prod !== r.tag && { env: 'prod', version: run.prod },
  ].filter(x => !!x)
}

const step = (label: string, v: string) => (
  <ToneText tone={stepTone(v)}>
    {label} {v || 'not yet'}
  </ToneText>
)

// `nested` under a task line that already shows what stage and prod run; `unanchored` where the row's list holds its anchor.
export function ReleaseLine({
  r,
  hideKey,
  nested,
  unanchored,
}: {
  r: ReleaseRow
  hideKey?: boolean
  nested?: boolean
  unanchored?: boolean
}) {
  const stale = useStaleEnvs(r, nested)
  return (
    <RowFrame
      id={unanchored ? undefined : releaseAnchor(r)}
      lead={<TypeIcon icon={TagIcon} tone={r.tone} pulse={r.tone === 'work'} title="Release" />}
      title={r.title}
      acts={releaseActions(r)}
    >
      <Meta
        items={[
          <ToneText key="s" tone={r.tone}>
            {releaseState(r)}
          </ToneText>,
          <RefText key="n" name={r.name} />,
          !hideKey && r.key && <TaskKey key="k" k={r.key} />,
          <span key="t" className="font-mono text-accent">
            {r.tag}
          </span>,
          r.newer && r.newer + ' is newer',
          ...stale.map(x => (
            <span key={x.env} title="Does not run this tag yet">
              {x.env} <span className="font-mono">{x.version}</span>
            </span>
          )),
        ]}
      />
      <Meta items={[step('pipeline', r.pipeline), step('stage', r.stage), step('prod', r.prod)]} />
      <ActLine act={r.act} keepDone />
    </RowFrame>
  )
}
