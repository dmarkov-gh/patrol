import { Mail } from 'lucide-react'

import { KindMessage } from '../../api/area'
import { Critter } from '../../scene/critter'
import { spotOf } from '../../scene/spot-kinds'
import { Lane, Spot, type GridSpot } from '../../scene/spots'
import { openRun } from '../areas/areas'
import { leaderCard, leaderCritter, leaderName, leaderOf } from './leader'

import type { Run } from '../../api/area'
import type { Board } from '../../lib/types'

const runWord = (open?: Run) => (open?.kind === KindMessage ? 'reading' : 'on a run')

// The run kind: the leader's queued messages or its open run; busy while one runs.
export function leaderRunSpot(b: Board, role: string): GridSpot | false {
  const l = leaderOf(b, role)
  const open = openRun(leaderCard(b, role))
  const queued = l?.queued ?? 0
  const running = !!open || !!l?.running
  if (!queued && !running) return false
  const label = leaderName(b, role)
  const count = queued > 0 ? `${queued} queued` : undefined
  if (!running) {
    return spotOf(
      'run',
      <Spot key="run" anchor="run" icon={Mail} label={label} text={count}>
        <Lane go={false} icon={Mail} />
      </Spot>,
      { label, chip: { text: count } },
    )
  }
  const c = leaderCritter(b, role)
  return spotOf(
    'run',
    <Spot key="run" anchor="run" icon={Mail} label={label} text={runWord(open)}>
      <span className="flex min-w-0 items-end gap-1.5">
        <Critter kind={c.kind} name={c.name} mood="busy" size={28} />
        {count && <span className="pb-1 text-meta text-mute">{count}</span>}
      </span>
    </Spot>,
    { label, busy: true, chip: { text: count ?? runWord(open) } },
  )
}
