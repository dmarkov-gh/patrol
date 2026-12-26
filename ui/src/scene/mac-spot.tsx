import { createContext, useContext, useMemo, type ReactNode } from 'react'
import { BatteryLow } from 'lucide-react'

import { SPOT_KINDS, spotOf } from './spot-kinds'
import { Spot, useSpotRoom, type GridSpot, type SpotChip } from './spots'
import { causeOf, MAC_ANCHOR, shortCause } from '../lib/holders'
import { href, usePanel } from '../lib/route'
import { useBoardSlice, usePageClock } from '../lib/store'
import { Age, ageOf } from '../ui/marks'

import type { MacBattery, MacHolder, MacView } from '../api/web'
import type { Board } from '../lib/types'

// False where a hero must not show the state of this Mac, as in the UI kit.
export const MacSpotShown = createContext(true)

const LINE_H = 16
// Above every kind of work.
const LOW_WEIGHT = 11

type MacLine = { key: string; node: ReactNode; tip: string; chip: SpotChip }

const timeLeft = (min: number) => {
  if (min < 60) return `${min}m`
  return min % 60 ? `${Math.floor(min / 60)}h ${min % 60}m` : `${min / 60}h`
}

function batteryLine({ percent, left }: MacBattery): MacLine {
  const text = `Battery ${percent}%${left ? ` · ${timeLeft(left)} left` : ''}`
  const chip = [`${percent}%`, left && timeLeft(left)].filter(Boolean).join(' ')
  return { key: 'battery', node: text, tip: text, chip: { text: chip, tone: 'fail' } }
}

const SLEEP: Record<string, [text: string, tip: string]> = {
  may: [', may sleep', ' The Mac may fall asleep during work.'],
  runs: [', awake until runs end', ' The Mac stays awake until the runs already started finish.'],
}

function modeLine(sleep = ''): MacLine {
  const [text, tip] = SLEEP[sleep] ?? ['', '']
  return {
    key: 'mode',
    node: 'Low Power: slower' + text,
    tip: 'macOS Low Power Mode is on, so work takes longer.' + tip,
    chip: { text: 'Low Power' },
  }
}

// The first holder and the count of the others, whose names are in the tip.
function HoldersText({ holders: [h, ...others] }: { holders: MacHolder[] }) {
  const age = !!h.since && <Age epoch={h.since} />
  if (!others.length)
    return (
      <>
        {shortCause(h)} holds it{age && <> · {age}</>}
      </>
    )
  return (
    <>
      held by {shortCause(h)}
      {age && <> {age}</>} +{others.length}
    </>
  )
}

function holdersLine(holders: MacHolder[], now?: number): MacLine {
  const names = holders.map(h => causeOf(h) + (h.since ? ' ' + ageOf(h.since, now) : ''))
  const [{ cause, process }] = holders
  return {
    key: 'holders',
    node: <HoldersText holders={holders} />,
    tip: 'Keeps the Mac awake: ' + names.join(', '),
    chip: { text: cause === 'mode' ? 'Awake' : process },
  }
}

// The lines of the view, the most important first.
function linesOf({ battery, low_power, sleep, holders }: MacView, now?: number): MacLine[] {
  return [
    ...(battery ? [batteryLine(battery)] : []),
    ...(low_power ? [modeLine(sleep)] : []),
    ...(holders?.length ? [holdersLine(holders, now)] : []),
  ]
}

function MacSpot({ view, wide }: { view: MacView; wide?: boolean }) {
  const now = usePageClock()
  const room = useSpotRoom(LINE_H, 0)
  const [head, ...rest] = linesOf(view, now)
  return (
    <Spot
      icon={SPOT_KINDS.mac.icon}
      label={SPOT_KINDS.mac.label}
      head={head.node}
      tip={head.tip}
      tone={head.chip.tone}
      wide={wide}
      href={`${href('patrol', 'feature', 'os')}#${MAC_ANCHOR}`}
    >
      <span className="flex min-w-0 flex-1 flex-col self-start pl-5 text-meta leading-[16px] text-mute">
        {rest.slice(0, room).map(l => (
          <span key={l.key} title={l.tip} className="truncate">
            {l.node}
          </span>
        ))}
      </span>
    </Spot>
  )
}

// The mac kind of a view with something to say. A low battery outweighs work, keeps the rows of all its lines and leads
// the folded row.
export function macSpot(view: MacView, narrow = false): GridSpot {
  const lines = linesOf(view)
  const { fit } = SPOT_KINDS.mac
  const low = !!view.battery
  const rows = lines.length > 1 ? 2 : 1
  // A narrow stage cuts a half-width line before its time left.
  const min = low && narrow ? 4 : fit.min[0]
  return spotOf('mac', <MacSpot key="mac" view={view} />, {
    fit: {
      min: [min, low ? rows : 1],
      max: [narrow ? 4 : fit.max[0], rows],
      weight: low ? LOW_WEIGHT : fit.weight,
      alone: [4, rows],
    },
    icon: low ? BatteryLow : undefined,
    rank: low ? -1 : undefined,
    chip: lines[0]?.chip,
  })
}

const macOf = (b: Board | null) => b?.mac

// The spot every hero shows; undefined with nothing to say.
export function useMacSpot(): GridSpot | undefined {
  const shown = useContext(MacSpotShown)
  const view = useBoardSlice(macOf)
  const narrow = usePanel()
  return useMemo(() => (shown && view ? macSpot(view, narrow) : undefined), [shown, view, narrow])
}
