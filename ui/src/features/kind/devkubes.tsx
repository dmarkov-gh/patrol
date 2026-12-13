import type { ReactNode } from 'react'

import { Container } from 'lucide-react'

import { Age, devkubeAnchor, Dot, Meta, PatrolRow, RowAge, TaskKey, ToneText, TypeIcon, WRow } from '../../sdk'

import type { DevkubeRow } from '../../sdk'

function Queue({ r }: { r: DevkubeRow }) {
  const list = r.waiting ?? []
  if (!list.length) return null
  return (
    <div className="text-[11.5px] leading-snug break-words text-mute">
      waiting{' '}
      {list.map((w, n) => (
        <span key={w.task}>
          {n > 0 && ', '}
          <TaskKey k={w.task} /> <Age epoch={w.since} />
        </span>
      ))}
    </div>
  )
}

// One held namespace with its holder and the tasks waiting for it; a free one keeps its queue until the next takes it.
export function DevkubeLine({ r, extra = [] }: { r: DevkubeRow; extra?: ReactNode[] }) {
  const tone = r.stale || !r.holder ? 'idle' : 'work'
  return (
    <PatrolRow
      id={devkubeAnchor(r.namespace)}
      lead={<TypeIcon small icon={Container} tone={tone} title="Devkube" />}
      title={r.namespace}
      titleClass="font-mono"
    >
      <Meta
        items={[
          r.stale ? (
            <ToneText key="s" tone="idle">
              stale
            </ToneText>
          ) : null,
          r.holder ? (
            <span key="h" title={r.worktree}>
              <ToneText tone={tone}>held by</ToneText> <TaskKey k={r.holder} />
              {r.chat && ' · research chat'}
            </span>
          ) : (
            <ToneText key="h" tone={tone}>
              free
            </ToneText>
          ),
          r.stale,
          <Age key="a" epoch={r.since} />,
          ...extra,
        ]}
      />
      <Queue r={r} />
    </PatrolRow>
  )
}

const devkubeState = (r: { stale?: string; holder: string }) => {
  if (r.stale) return 'stale'
  return r.holder ? 'held' : 'free'
}

// The wide child row of the kind cluster: namespace, holder, stale reason and queue on one line.
export function DevkubeWideRow({ r, pods }: { r: DevkubeRow; pods?: string }) {
  return (
    <WRow
      lead={<Dot tone={r.stale || !r.holder ? 'idle' : 'work'} title={devkubeState(r)} />}
      refText={r.namespace}
      refShrink
      title={
        <>
          {r.stale && <ToneText tone="idle">stale · </ToneText>}
          {r.holder ? (
            <>
              held by <TaskKey k={r.holder} />
              {r.chat && ' · research chat'}
            </>
          ) : (
            'free'
          )}
          {r.stale ? ' · ' + r.stale : ''}
          {!!r.waiting?.length && (
            <>
              {' · waiting '}
              {r.waiting.map((w, n) => (
                <span key={w.task}>
                  {n > 0 && ', '}
                  <TaskKey k={w.task} />
                </span>
              ))}
            </>
          )}
          {pods ? ' · ' + pods : ''}
        </>
      }
      tip={
        r.namespace +
        ' · ' +
        (r.stale ? 'stale · ' : '') +
        (r.holder ? `held by ${r.holder}${r.chat ? ' · research chat' : ''}` : 'free') +
        (r.stale ? ' · ' + r.stale : '') +
        (r.waiting?.length ? ' · waiting ' + r.waiting.map(w => w.task).join(', ') : '') +
        (pods ? ' · ' + pods : '')
      }
      right={<RowAge ts={r.since} className="text-faint" />}
    />
  )
}
