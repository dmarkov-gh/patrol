import clsx from 'clsx'

import { Critter } from '../scene/critter'

import type { Member } from '../api/roster'

// The critter of a member; a stack with the count when it runs more than once.
export function Face({ m, runs, size }: { m: Member; runs: number; size: number }) {
  const name = m.name ?? m.many?.[0] ?? m.role
  return (
    <span className="relative flex flex-none">
      {runs > 1 && (
        <span className="absolute top-0 left-1 opacity-50">
          <Critter kind={m.kind} name={name + '-2'} mood="busy" size={size} />
        </span>
      )}
      <span className={clsx('relative', runs > 1 && '-translate-x-1')}>
        <Critter kind={m.kind} name={name} mood={runs ? 'busy' : 'idle'} size={size} />
      </span>
      {runs > 1 && (
        <span className="t-work badge-t absolute -right-2 -bottom-1 flex h-3.5 min-w-3.5 items-center justify-center rounded-full px-1 text-[9px] font-semibold">
          ×{runs}
        </span>
      )}
    </span>
  )
}
