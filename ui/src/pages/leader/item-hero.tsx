import { type ReactNode } from 'react'

import { WaitUserAction } from '../../api/tracker'
import { useItemFlash } from '../../app/nav-marks'
import { awaySince } from '../../lib/board'
import { roleInfo, stepRole } from '../../lib/registry'
import { useLoadedBoard, useNow } from '../../lib/store'
import { Critter, messageMood, sessionCritter, stepOf } from '../../scene/critter'
import { Hero } from '../../scene/hero'
import { spotOf } from '../../scene/spot-kinds'
import { GridSpots, type GridSpot } from '../../scene/spots'
import { Age } from '../../ui/marks'
import { useUserAct, youSpot } from '../../scene/you-spot'
import { doersOf } from '../inspector/cards'
import { TalkSpot } from '../live-spots'
import { doerTone } from '../task/part-route'
import { quietSay } from './hero'

import type { Decided, ItemSummary, ItemView } from '../../api/tracker'
import type { SessionRow } from '../../lib/types'
import type { ActList } from '../../ui/menu'
import type { Word } from './leader'

// The agent an item's hero draws: the running step's, else a working item's newest step's, else the kind's idle one.
export function itemRole(
  c: ItemSummary | undefined,
  s: { kind: string; name: string } | undefined,
  idle: string,
): string {
  if (s) return stepOf(s)?.role ?? idle
  if (c?.state !== 'working') return idle
  const last = c.trail?.filter(x => x.step !== 'answer').at(-1)
  return last ? stepRole(last.step) || idle : idle
}

const RECENT_S = 180

const SETTLED = ['done', 'wontfix', 'merged', 'landed']

// Why an open item with no running step waits, as the runner last decided it; none while a step runs or the move is
// the user's.
export function decidedWait(c: (ItemSummary & Partial<Pick<ItemView, 'steps'>>) | undefined): Decided | undefined {
  const d = c?.decided
  if (!c || !d?.reason || d.at <= 0 || SETTLED.includes(c.state) || (c.trail ?? c.steps)?.some(s => !s.ended))
    return undefined
  if (c.state === 'asking' || (c.state === 'waiting' && c.waiting?.reason === WaitUserAction)) return undefined
  return d
}

// The wide page's line, standing in for the hero's act line: why an open item waits, and since when.
export function DecidedLine({ c }: { c: ItemSummary & Partial<Pick<ItemView, 'steps'>> }) {
  const d = decidedWait(c)
  if (!d) return null
  return (
    <div className="flex min-w-0 items-baseline gap-1 text-12h text-mute">
      <span className="min-w-0 truncate" title={d.reason}>
        {d.reason}
      </span>
      <span className="shrink-0">·</span>
      <Age epoch={d.at} className="shrink-0 text-time text-faint" />
    </div>
  )
}

// The item set's spots: the user's act on the item, and the doer's recent talk with patrol.
function useItemStage(c: ItemSummary | undefined, s: SessionRow | undefined): (GridSpot | false)[] {
  const b = useLoadedBoard()
  const now = useNow(5000) / 1000
  const you = useUserAct(t => !!c && [`issue:${c.id}`, `review:${c.id}`, `item:${c.id}`].includes(t))
  const rows = s ? (b.talk ?? []).filter(r => r.session === s.name && now - r.at < RECENT_S) : []
  const role = s && stepOf(s)?.role
  return [
    !!you && youSpot(you),
    rows.length > 0 &&
      spotOf('talk', <TalkSpot key="talk" rows={rows} head={(role && roleInfo(role)?.label) || undefined} />),
  ]
}

// The item page's hero: the scene Hero with the critter of the agent at work; the kind passes its own word, actions and slots.
export function ItemHero({
  c,
  idle,
  word,
  say = word,
  line: asked,
  decided,
  waits,
  untitled,
  title,
  stepper,
  meta,
  actions,
  onMenuClose,
  extra,
  bare,
  spots: more = [],
}: {
  c?: ItemSummary
  idle: { role: string; critter: { kind: string; name: string } }
  word: Word
  // The word the scene says, when it differs from the title line's.
  say?: Word
  line?: string
  // With no agent at work, the act line is the stored decision's reason instead of `line`.
  decided?: boolean
  // What an item waiting on people says, in tone idle, with no step running.
  waits?: string
  // The page's head draws the title line: no title, buttons or `⋯` here.
  untitled?: boolean
  title?: ReactNode
  stepper?: ReactNode
  meta?: ReactNode[]
  actions?: ActList
  onMenuClose?: (e: Event) => void
  extra?: ReactNode
  // The page's chip row already shows the state.
  bare?: boolean
  // The kind's own spots, drawn after the item's.
  spots?: (GridSpot | false | undefined)[]
}) {
  const b = useLoadedBoard()
  const flash = useItemFlash({ items: c ? [c.id] : [] })
  const s = c ? doersOf(b, c.id)[0] : undefined
  const d = s ? undefined : decidedWait(c)
  const line = (decided && d?.reason) || asked
  const now = useNow(30_000)
  const waiting = !s && !!waits
  const role = waiting ? idle.role : itemRole(c, s, idle.role)
  const own = role === idle.role ? idle.critter : { kind: roleInfo(role)?.critter ?? 'kitten', name: role }
  const mascot = s ? sessionCritter(s) : own
  const spots = useItemStage(c, s)
  const tone = waiting ? 'idle' : word.tone
  const steps = c?.trail ?? []
  const lastEnded = steps.findLast(x => x.attempt === c?.attempt && !!x.ended)
  const failed = !!c && !s && !waits && !SETTLED.includes(c.state) && !!lastEnded && doerTone(lastEnded) === 'fail'
  const away =
    !!c &&
    !s &&
    tone === 'idle' &&
    !steps.some(x => !x.ended) &&
    awaySince(Math.max(c.created ?? 0, ...steps.map(x => x.ended ?? 0)), now)
  let said = quietSay(say)
  if (waiting) said = { text: waits, tone: 'idle' }
  else if (!s && say.tone === 'work') said = { text: say.state, tone: 'idle' }
  return (
    <Hero
      who={role}
      act={{
        kind: 'node',
        id: 'stage',
        node: <GridSpots spots={[...spots, ...more]} say={said} />,
        line: line || (s || waits || steps.some(x => !x.ended) ? '' : 'no step running'),
      }}
      mascot={size => (
        <Critter
          kind={mascot.kind}
          name={mascot.name}
          mood={s?.busy ? 'busy' : messageMood(mascot.kind, 'rest')}
          tone={failed ? 'fail' : undefined}
          size={size}
        />
      )}
      away={away}
      untitled={untitled}
      title={title}
      tone={tone}
      now={flash}
      state={word.state}
      bare={bare}
      stepper={stepper}
      meta={meta}
      actions={actions}
      onMenuClose={onMenuClose}
      extra={extra}
      since={!!d && line === d.reason && <Age epoch={d.at} />}
    />
  )
}
