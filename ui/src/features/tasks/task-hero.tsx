import { MessageSquareText, Play, SquareTerminal, X } from 'lucide-react'

import {
  Actions,
  asleepOf,
  askWord,
  awaySince,
  ChatOpen,
  Cmd,
  Crew,
  Critter,
  Crowd,
  Dot,
  GridSpots,
  Hero,
  inlineItem,
  leaderMood,
  moodOf,
  moveOf,
  OpenBtn,
  PartMiniLanes,
  partsLine,
  phaseOf,
  plainLine,
  plannerAskOf,
  recordKey,
  shipTasks,
  Spot,
  spotOf,
  StageTrack,
  STATE_WORD,
  TASK_STAGES,
  taskActions,
  ToneText,
  trackOf,
  useItemFlash,
  useLoadedBoard,
  useNow,
  usePanel,
  type Inline,
  type Say,
  type ShipTask,
} from '../../sdk'
import { finishedEpic } from './asks'
import { lane } from './foreman'
import { TaskStageCard } from './stage-card'
import { taskSay, useTaskStage } from './task-stage'

import type { ActList, ItemView, SessionRow, TaskRow } from '../../sdk'

export const ICON_ONLY = 'size-7 justify-center !px-0'

// An inline act as an icon-only title button: its label is the tip and the aria-label.
function InlineBtn({ a, cap }: { a: Inline; cap?: string }) {
  if (a.link) return <OpenBtn href={a.link.href} title={a.link.title} />
  if (!a.cmd) return null
  const { label, title, ariaLabel, icon } = a.cmd
  const text = ariaLabel ?? (typeof label === 'string' ? label : title)
  if (!icon) return <Cmd {...a.cmd} ariaLabel={text} />
  return (
    <Cmd
      {...a.cmd}
      label={undefined}
      cue={cap && recordKey(cap)}
      size="sm"
      title={text}
      ariaLabel={text}
      className={cap ? 'justify-center !px-1.5' : ICON_ONLY}
    />
  )
}

const plannerState = (t?: TaskRow) => (t?.asks ? 'Planner waits for your answer' : 'Planner running')

const CHAT_SAY: Say = { text: 'In chat', sub: 'the research chat holds the task', tone: 'work' }

function ChatSpot({ s }: { s: SessionRow }) {
  const face = { key: s.name, kind: 'chat', name: s.name, tip: 'Research chat · ' + (s.busy ? 'at work' : 'waits'), s }
  return (
    <Spot icon={MessageSquareText} label="Research chat" text="holds the task">
      <Crowd faces={[face]} size={24} />
    </Spot>
  )
}

// What the planner's hero and the wide page's title line say: its state word and tone, the stage and the actions.
function usePlanner(t: TaskRow | undefined, taskKey: string) {
  const b = useLoadedBoard()
  const base = useTaskStage(b, t, taskKey)
  const chat = b.sessions.find(s => s.task === taskKey && s.kind === 'chat' && s.state === 'running')
  const stage = chat
    ? {
        ...base,
        busy: true,
        spots: [
          spotOf('planner', <ChatSpot key="chat" s={chat} />, {
            key: 'chat',
            label: 'Research chat',
            icon: MessageSquareText,
            busy: true,
          }),
          ...base.spots,
        ],
      }
    : base
  const planner = stage.planner
  const asked = plainLine(plannerAskOf(b, taskKey)?.question ?? '')
  const plain = t ? moveOf(t) : { verb: '', why: '' }
  const move = asked && t?.asks && !t.stopping ? { ...plain, why: asked } : plain
  const acts = t ? taskActions(t, true) : { inline: [], menu: [] }
  const winding = planner && moodOf(planner, b) === 'winding' ? planner.wind : undefined
  const tone = t?.tone ?? 'idle'
  const plannerWord = planner && !winding ? plannerState(t) : undefined
  const open = !!asked
  const moodTone = tone === 'you' && !open ? ('idle' as const) : tone
  const word =
    (open && t?.asks && plannerWord) ||
    (open && t && askWord(t)) ||
    winding ||
    (t?.chat && 'in chat') ||
    plannerWord ||
    Object.entries(STATE_WORD).find(([k]) => k === moodTone)?.[1] ||
    ''
  const state = word.replace(/^Planner /, '')
  return {
    stage,
    planner,
    move,
    acts,
    tone,
    moodTone,
    word,
    state,
    headTone: winding && !t?.you ? ('work' as const) : tone,
  }
}

// The Board's card of a task the board lacks, from its row.
const ownCard = (t: TaskRow, key: string, parts: ItemView[]): ShipTask => ({
  key,
  summary: t.summary,
  stage: t.stage ?? '',
  planner: t.planner,
  parts,
  row: t,
})

// The task's own stepper over the stages, right under the page head.
export function TaskTrack({ t, taskKey, parts }: { t?: TaskRow; taskKey: string; parts: ItemView[] }) {
  const b = useLoadedBoard()
  const panel = usePanel()
  const found = shipTasks(b).find(x => x.key === taskKey)
  const stage = t && finishedEpic(t) ? 'done' : t?.stage || found?.stage || ''
  const ship = t && { row: t, ...(found ?? ownCard(t, taskKey, parts)), stage }
  if (!ship) return null
  const own = lane(ship)
  return (
    <div className={panel ? 'px-3' : 'pb-1'}>
      <StageTrack
        t={trackOf({ ...own, card: st => <TaskStageCard t={ship} stage={st} /> }, TASK_STAGES)}
        head={own.head}
      />
    </div>
  )
}

// The planner's buttons and `⋯` rows.
function plannerActs(
  { planner, acts }: ReturnType<typeof usePlanner>,
  t: TaskRow | undefined,
  taskKey: string,
  keyed?: boolean,
): ActList {
  const capOf = (a: Inline) => (keyed && (a.key === 'stop' || a.key === 'force') ? 'x' : undefined)
  const start = !planner && !t?.asks && t?.can.start && (
    <Cmd
      cmd="start"
      args={{ task: taskKey }}
      start="tasks"
      icon={<Play className="size-3.5" />}
      ariaLabel="Start planner"
      title="Start planner"
      className={ICON_ONLY}
    />
  )
  const inline = acts.inline
  const inlineItems = inline.map(a => inlineItem(a))
  return [
    !!start && {
      label: 'Start planner',
      icon: <Play className="size-3.5" />,
      cmd: 'start',
      args: { task: taskKey },
      start: 'tasks',
      button: start,
    },
    ...inlineItems.map(
      (item, n) =>
        item && (n === 0 ? { ...item, id: 'run', button: <InlineBtn a={inline[n]} cap={capOf(inline[n])} /> } : item),
    ),
    !!t?.chat && {
      label: 'Focus research chat',
      icon: <SquareTerminal className="size-3.5" />,
      cmd: 'focus',
      args: { name: t.chat },
    },
    !!t?.chat && {
      label: 'Close research chat',
      icon: <X className="size-3.5" />,
      cmd: 'session-stop',
      args: { name: t.chat },
      confirm:
        'Close the chat? It is asked to hand in its result with /chat-done, and after 30 seconds it is closed anyway.',
      tone: 'fail',
    },
    ...acts.menu.filter(m => !m || !inlineItems.some(i => i && i.label === m.label)),
  ]
}

export const usePlannerActs = (t: TaskRow | undefined, taskKey: string) =>
  plannerActs(usePlanner(t, taskKey), t, taskKey)

// The planner's line in a head: its state, the research chat and its actions.
export function PlannerFacts({ t, taskKey }: { t?: TaskRow; taskKey: string }) {
  const p = usePlanner(t, taskKey)
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-1 font-sans text-body">
      <span className="font-medium">Planner</span>
      <Dot tone={p.headTone} />
      <ToneText tone={p.headTone}>{p.state}</ToneText>
      <span className="ml-auto flex flex-wrap items-center gap-1.5">
        <span data-task-chat className="contents">
          <ChatOpen t={t} taskKey={taskKey} />
        </span>
        <Actions acts={plannerActs(p, t, taskKey, true)} spacer={false} />
      </span>
    </div>
  )
}

// The task's hero: the planner over its parts, CI, deploys, commands and mail; the open parts as mini lanes.
export function PlannerHero({ t, taskKey, parts = [] }: { t?: TaskRow; taskKey: string; parts?: ItemView[] }) {
  const b = useLoadedBoard()
  const p = usePlanner(t, taskKey)
  const { stage, planner, move, moodTone, word, state, headTone } = p
  const say = t?.chat && !t.you ? CHAT_SAY : taskSay(t, planner, move.why)
  const line = partsLine(parts, asleepOf(b.features), b.mrs) || (stage.busy ? say.sub : phaseOf(t)) || 'no part in work'
  const chat = !!t && (!!t.chat || !!t.can['task-chat'] || t.planner)
  const now = useNow(30_000)
  const flash = useItemFlash({ items: parts.map(p => p.id) })
  const last = Math.max(0, ...(t?.events ?? []).map(e => e.ts ?? 0))
  const away = !!t && !planner && !t.chat && !t.asks && !t.you && awaySince(last, now)
  return (
    <Hero
      who="planner"
      mascot={size => (
        <Critter kind="planner" name={taskKey} mood={leaderMood({ state: word, tone: moodTone })} size={size} />
      )}
      guests={stage.guests}
      expert={stage.expert}
      away={away}
      act={{ kind: 'node', id: 'stage', node: <GridSpots spots={stage.spots} say={say} />, line }}
      title="Planner"
      tone={headTone}
      now={flash}
      state={state}
      stepper={<PartMiniLanes parts={parts} taskKey={taskKey} />}
      actions={plannerActs(p, t, taskKey)}
      extra={
        <>
          {chat && (
            <div className="mt-2.5">
              <ChatOpen t={t} taskKey={taskKey} />
            </div>
          )}
          <Crew scope={{ kind: 'task', key: taskKey }} />
        </>
      }
    />
  )
}
