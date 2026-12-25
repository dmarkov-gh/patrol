import { FullCard, useAnchorFlash, useBoard, useCardBoard } from '../../sdk'
import { GarageWidget, pinsOf, PinsSkeleton, PinsWidget } from '../../sdk/patrol'
import { EngineWidget } from './engine'
import { RuntimeWidget } from './runtime'

import type { BlockView } from '../../sdk'

const BACK = ['patrol']

// Garage or Engine on the board the card fetched; a Garage row's anchor flashes once the rows are there.
function CardBlock({ view }: { view: 'garage' | 'engine' }) {
  const b = useCardBoard()
  useAnchorFlash(undefined, view === 'garage' && !!b)
  if (!b) return null
  const Block = view === 'garage' ? GarageWidget : EngineWidget
  return <Block b={b} mode="full" collapse={BACK} />
}

function Expanded({ view }: { view: BlockView }) {
  const live = useBoard()
  if (view === 'runtime') return <RuntimeWidget mode="full" collapse={BACK} />
  if (view === 'pins')
    return live?.pins ? <PinsWidget mode="full" collapse={BACK} pins={pinsOf(live.pins)} /> : <PinsSkeleton />
  return (
    <FullCard name={view}>
      <CardBlock view={view} />
    </FullCard>
  )
}

// One Patrol block over the whole area: Garage and Engine fetch their keys, Runtime reads its own.
export function PatrolBlockPage({ view }: { view: BlockView }) {
  return (
    <div className="flex min-w-0 flex-1 flex-col">
      <Expanded view={view} />
    </div>
  )
}
