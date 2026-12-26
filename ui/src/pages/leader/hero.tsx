import clsx from 'clsx'
import { ChevronRight, CirclePause, CirclePlay, Hand } from 'lucide-react'
import { useContext, useMemo, type ReactNode } from 'react'

import { useLeaderBeats, useNavNow } from '../../app/nav-marks'
import { awayOf, featureOff, leaderTip } from '../../lib/board'
import { controlTip, tipped } from '../../lib/controls'
import { go, href, usePanel } from '../../lib/route'
import { useBoardKey, useNow } from '../../lib/store'
import { Sockets, type SlotItem } from '../../scene/beats'
import { Critter, type Pose } from '../../scene/critter'
import { Hero, HeroBand, toSays, type StandIn } from '../../scene/hero'
import { Spots, type Face, type GridSpot, type Say } from '../../scene/spots'
import { Cmd } from '../../ui/cmd'
import { PageMenuContext } from '../../ui/page-head'
import { LaneRow } from './compact'
import { MiniBoard, type MiniRow } from './mini-board'
import { working } from './next-run'
import {
  BOARD_ID,
  INTAKE_NOUN,
  intakeFlip,
  intakeOn,
  LEADER_PAGE,
  leaderCritter,
  leaderMeta,
  leaderName,
  leaderOf,
  runsOf,
  STEWARD,
  type Word,
} from './leader'

import type { Tone } from '../../lib/types'
import type { SceneAct } from '../../scene/scene'
import type { Act, ActList } from '../../ui/menu'

const BOARD_OF: Partial<Record<string, string>> = BOARD_ID

// The Board address of a leader page's In work group.
const workHref = (page: string) => href(page, 'board') + '#' + (BOARD_OF[page] ?? '') + '-work'

export function IntakeToggle({ role }: { role: string }) {
  const on = useBoardKey(b => intakeOn(b, role))
  const control = useBoardKey(b => controlTip(b.controls, 'intake'))
  const Icon = on ? CirclePause : CirclePlay
  const tip = on
    ? `Takes new ${INTAKE_NOUN[role] ?? 'work'} · click to pause`
    : 'Intake paused: auto items in hand wait, an item’s Start runs it · click to resume'
  const title = role === 'steward' ? tipped(tip, control) : tip
  return (
    <Cmd
      cmd="intake"
      args={intakeFlip(role, on)}
      icon={<Icon className="size-4" />}
      title={title}
      ariaLabel={tip}
      tone={on ? undefined : 'accent'}
      outline={!on}
      className="size-7 justify-center !px-0"
    />
  )
}

// The critter's two fields apart: `leaderCritter` may build a new object on every read.
function useCritter(role: string) {
  const kind = useBoardKey(b => leaderCritter(b, role).kind)
  const name = useBoardKey(b => leaderCritter(b, role).name)
  return { kind, name }
}

// One your-move row of a leader's hero: its critter with a hand up, the item, a tap to open it.
export function AskRow({
  role,
  refText,
  text,
  to,
  verb = 'Answer',
  tone = 'you',
  mood = 'asks',
  lead,
  step,
  face,
}: {
  role: string
  // Also names the row for the hero, which turns its critter to a new one.
  refText: string
  text: string
  to: string[]
  verb?: string
  tone?: 'you' | 'idle'
  mood?: Pose
  lead?: ReactNode
  step?: string
  face?: ReactNode // stands in the critter's box in its place
}) {
  const c = useCritter(role)
  return (
    <button
      type="button"
      data-ask={refText}
      onClick={() => go(...to)}
      title={`${refText} · ${text}`}
      className={clsx(
        't-' + tone,
        'group bg-t-soft ring-t flex w-full min-w-0 cursor-pointer items-center gap-2 rounded-lg py-1 pr-2 pl-1 text-left transition hover:brightness-110 active:scale-[.99]',
      )}
    >
      <span className="flex-none">
        {face ? (
          // The critter's own box: 30 wide, 58/64 as high.
          <span className="flex h-[27.1875px] w-[30px] items-center justify-center">{face}</span>
        ) : (
          <Critter kind={c.kind} name={c.name} mood={mood} size={30} />
        )}
      </span>
      {lead && <span className="flex flex-none items-center">{lead}</span>}
      <span className="tone flex-none font-mono text-12">{refText}</span>
      <span className="min-w-0 flex-1 truncate text-12h">{text}</span>
      {step && <span className="flex-none rounded bg-hover px-1.5 py-px text-time text-mute">{step}</span>}
      <span className="tone flex flex-none items-center text-12 font-medium transition-all group-hover:gap-0.5">
        {verb}
        <ChevronRight className="size-3.5" />
      </span>
    </button>
  )
}

export function StateWord({ word }: { word: Word }) {
  return word.state
}

const MOOD: Record<string, Pose> = { work: 'busy', you: 'asks', idle: 'idle' }
const SAY: Record<string, string> = { work: 'On it', you: 'Waits for you', idle: 'All clear' }

export const leaderMood = (w: Word): Pose => MOOD[w.tone] ?? 'idle'

const OWN_SAY: Record<string, string> = { finishing: 'Finishing', resting: 'Resting' }

// What the leader says with no spot to show; finishing and resting name themselves.
export const quietSay = (w: Word) => ({
  text: OWN_SAY[w.state] ?? SAY[w.tone] ?? w.state,
  tone: w.tone,
})

// A scene with no spots of its own: the leader says its state.
export const quietAct = (w: Word): SceneAct => ({
  kind: 'node',
  id: 'stage',
  node: <Spots spots={[]} say={quietSay(w)} />,
})

type LeaderHeroProps = {
  role: string
  act: SceneAct
  word: Word
  mood: Pose
  // The page's tone and item ids by ref for the leader's holders, which the sockets in the title line draw.
  slots?: SlotItem[]
  // A lane per item in work.
  lanes?: ReactNode
  // The facts of the mini board beside the lanes.
  board?: MiniRow[]
  // The page's actions, the intake toggle after them; those with a `button` show in the title line, at most three.
  actions?: ActList
  guests?: Face[]
  expert?: Face
  // Under the title line, before the lanes: an open form.
  form?: ReactNode
  asks?: ReactNode
  crew?: ReactNode
  deputy?: ReactNode // as in Hero
  kept?: GridSpot // as in Hero
  standIn?: StandIn | null // as in Hero
  // A UI kit demo: no intake control, no icons; the scene and deck come from `away`, `off` and `deck`.
  demo?: boolean
  // Read only with `demo`.
  deck?: Say[]
  away?: boolean
  off?: 'not-live' | 'not-ready'
}

// The intake toggle as an act: its icon button and its `⋯` item.
function intakeItem(role: string, on: boolean): Act {
  return {
    button: <IntakeToggle role={role} />,
    id: 'intake',
    label: on ? 'Pause intake' : 'Resume intake',
    icon: on ? <CirclePause className="size-3.5" /> : <CirclePlay className="size-3.5" />,
    cmd: 'intake',
    args: intakeFlip(role, on),
  }
}

const POSE_MOOD: Partial<Record<Tone, Pose>> = { done: 'waits', fail: 'waits', you: 'asks' }

// The one hero of every leader page: critter, state word, slots, intake toggle, lanes, Lookout's your-move rows.
export function LeaderHero({
  role,
  act,
  word,
  mood,
  slots,
  lanes,
  board,
  actions = [],
  guests,
  expert,
  form,
  asks,
  crew,
  deputy,
  kept,
  standIn,
  demo,
  deck: deckProp,
  away: awayProp,
  off: offProp,
}: LeaderHeroProps) {
  const now = useNow(30_000)
  // Bridge draws the Board block on the page, so the hero keeps no mini board.
  const panel = usePanel()
  const band = useContext(HeroBand)
  const folded = !panel && !!band?.folded
  const pageMenu = useContext(PageMenuContext)
  const navNow = useNavNow(LEADER_PAGE[role])
  const beats = useLeaderBeats(role)
  const on = useBoardKey(b => intakeOn(b, role))
  const c = useCritter(role)
  const nick = useBoardKey(b => leaderName(b, role))
  const featured = useBoardKey(b => featureOff(b, role))
  const offTip = useBoardKey(b => leaderTip(b, role))
  const lines = useBoardKey(b => b.decks?.[role])
  const runs = useBoardKey(b => runsOf(b, role))
  const startRuns = useBoardKey(b => working(leaderOf(b, role)?.next))
  const held = useBoardKey(b => leaderOf(b, role)?.holders)
  const total = useBoardKey(b => leaderOf(b, role)?.slots ?? 0)
  const autoMeta = useBoardKey(b => leaderMeta(leaderOf(b, role)))
  const poseMood = (pose: Tone) => (pose === word.tone ? mood : (POSE_MOOD[pose] ?? mood))
  const present = word.tone !== 'idle' || word.state === 'resting' || mood === 'busy'
  const away = demo ? !!awayProp : awayOf(runs, present, now)
  const off = demo ? offProp : featured
  const deck = useMemo(() => (demo ? deckProp : toSays(lines)), [demo, deckProp, lines])
  const meta = demo ? '' : autoMeta
  const holders = (held ?? []).map(
    (ref): SlotItem => slots?.find(s => s.id === ref) ?? { id: ref, tone: 'work', items: [] },
  )
  const note =
    total > 0 && !demo ? (
      <>
        {meta && meta + ' · '}
        <Sockets items={holders} slots={total} noun={role === STEWARD ? 'steps running' : undefined} />
      </>
    ) : (
      meta
    )
  const icons = demo
    ? []
    : [
        !on && (
          <span key="paused" title="Intake paused" aria-label="Intake paused" className="text-mute">
            <CirclePause className="size-4" />
          </span>
        ),
        word.tone === 'you' && (
          <span key="ask" title="Waits for you" aria-label="Open ask" className="text-you">
            <Hand className="size-4" />
          </span>
        ),
      ].filter(x => !!x)
  const quiet = on ? `intake on · waiting for new ${INTAKE_NOUN[role] ?? 'work'}` : 'intake off · nothing starts'
  return (
    <Hero
      who={role}
      act={act.line ? act : { ...act, line: quiet }}
      mascot={(size, pose) => (
        <Critter kind={c.kind} name={c.name} mood={startRuns ? 'busy' : poseMood(pose)} size={size} />
      )}
      standIn={standIn}
      beats={demo ? undefined : beats}
      icons={icons}
      guests={guests}
      expert={expert}
      away={away}
      off={off}
      deck={deck}
      offTip={offTip}
      title={nick}
      tone={word.tone}
      now={demo ? undefined : navNow}
      state={folded ? word.state : <StateWord word={word} />}
      note={note}
      actions={demo ? [] : [...actions, intakeItem(role, on), ...pageMenu]}
      form={form}
      stepper={
        folded ? (
          lanes && <LaneRow.Provider value={workHref(LEADER_PAGE[role] ?? '')}>{lanes}</LaneRow.Provider>
        ) : (
          <div className="flex items-start gap-3 @max-[480px]:flex-col @max-[480px]:items-stretch phone:flex-col phone:items-stretch">
            <div className="min-w-0 flex-1">{lanes}</div>
            {panel && <MiniBoard role={role} rows={board} />}
          </div>
        )
      }
      extra={panel && asks && <div className="relative mt-2.5 flex flex-col gap-1">{asks}</div>}
      crew={crew}
      deputy={deputy}
      kept={kept}
    />
  )
}
