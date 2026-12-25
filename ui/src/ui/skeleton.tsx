import clsx from 'clsx'

import { usePanel } from '../lib/panel'

const Bars = () => [80, 60, 70].map(w => <div key={w} className="shimmer h-4 rounded" style={{ width: w + '%' }} />)

export const Skeleton = ({ failed }: { failed?: boolean }) =>
  failed ? null : (
    <div className="card flex flex-col gap-3 p-6">
      <Bars />
    </div>
  )

// The shape of a Bridge desk, the list beside the record, filling what the hero leaves.
export const DeskSkeleton = ({ label }: { label?: string }) => (
  <div className="flex min-h-[55vh] min-w-0 flex-1 gap-3 px-3 pt-3">
    {['w-[clamp(34rem,100%-57.5rem,42rem)] flex-none', 'min-w-0 flex-1'].map((size, n) => (
      <div key={size} className={clsx('card flex flex-col gap-3 p-6', size)}>
        <Bars />
        {n === 0 && label && <p className="text-meta text-faint">{label}</p>}
      </div>
    ))}
  </div>
)

export const PageSkeleton = () => (usePanel() ? <Skeleton /> : <DeskSkeleton />)
