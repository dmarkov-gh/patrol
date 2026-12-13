import { useState, type ReactNode } from 'react'
import clsx from 'clsx'
import { Square } from 'lucide-react'
import { AnimatePresence } from 'motion/react'

import { usePair } from '../app/wide-link'
import { agentKind, askOf, Critter, moodOf, sessionCritter, stepOf, toneOfMood } from '../scene/critter'
import { BulbScene } from '../scene/bulb'
import { Pop } from '../scene/hero'
import { usePanel } from '../lib/route'
import { useBoard } from '../lib/store'
import { Cmd, type CommandCall } from '../ui/cmd'
import { Age } from '../ui/marks'
import { Empty } from '../ui/section'
import { crewEntries, inertSession, openSession, rolloutOf, type CrewScope, type Entry } from './families'
import {
  agentRole,
  agentTip,
  agentWhat,
  CREW_GRID,
  CrewMini,
  CrewModeToggle,
  CtxRing,
  modelLine,
  moodText,
  moodTone,
  NO_PAGE,
  shellName,
  shellTip,
  tipOf,
  TILE,
  TILE_LIVE,
  TileBody,
  TILES,
  useCrewMode,
  useSessionTip,
  type CrewItem,
  type CrewMode,
} from './tiles'
import { agentName, roleName } from '../lib/names'

import type { Board, RolloutRow, SessionRow } from '../lib/types'

export type Stop = CommandCall<'rollout-stop' | 'session-stop'> & { title: string; confirm: string }

type View = {
  key: string
  title: ReactNode
  role: string
  noChip?: boolean
  model?: string
  effort?: string
  epoch?: number
  tip: string
  idle: boolean
  ctx?: number
  hasRing: boolean
  desc: ReactNode
  critter: (size: number) => ReactNode
  open: () => void
  inert: boolean
  stop?: Stop
}

function sessionTitle(s: SessionRow) {
  const st = stepOf(s)
  return st ? '#' + st.item : agentName(askOf(s) ?? s.name)
}

function roleOf(s: SessionRow) {
  if (s.kind === 'planner') return 'Planner'
  const ask = askOf(s)
  if (ask) return agentName(ask)
  const st = stepOf(s)
  if (st) return roleName(st.role)
  return s.kind === 'step' ? 'agent' : roleName(s.kind)
}

// `#ID what`, the id in the accent.
const issueTitle = (issue: string, what: string): ReactNode =>
  issue ? (
    <>
      <span className="font-mono font-normal text-accent">#{issue}</span> {what}
    </>
  ) : (
    what
  )

function viewOf(e: Entry, board: Board | null, sessionTip: (s: SessionRow) => string, paired: boolean): View {
  const rollouts = board?.rollouts ?? []
  if (e.type === 'session') {
    const s = e.s
    const mood = moodOf(s, board)
    return {
      key: e.key,
      title: sessionTitle(s),
      role: roleOf(s),
      noChip: s.kind === 'planner',
      model: s.model,
      effort: s.effort,
      epoch: s.epoch,
      tip: sessionTip(s),
      idle: mood === 'idle',
      ctx: s.ctx,
      hasRing: true,
      desc: <span className={moodTone(mood)}>{moodText(s, mood)}</span>,
      critter: size => <Critter {...sessionCritter(s)} mood={mood} tone={toneOfMood(mood)} size={size} />,
      open: () => openSession(s, paired, rollouts),
      inert: inertSession(s, rollouts),
      stop: stopOf(s, rollouts),
    }
  }
  if (e.type === 'agent') {
    const a = e.a
    const step = agentKind(a) === 'pipeline' ? board?.steward.issues.find(x => String(x.id) === e.issue)?.stage : ''
    return {
      key: e.key,
      title: issueTitle(e.issue, agentWhat(a) || step || (e.issue ? '' : agentRole(a))),
      role: agentRole(a),
      model: a.model,
      effort: a.effort,
      epoch: a.epoch,
      tip: agentTip(a, e.issue),
      idle: false,
      hasRing: false,
      desc: a.model,
      critter: size => <Critter kind={agentKind(a)} name={a.model} mood="busy" tone="work" size={size} />,
      open: () => openSession(e.parent, paired, rollouts),
      inert: inertSession(e.parent, rollouts),
    }
  }
  const sh = e.sh
  return {
    key: e.key,
    title: issueTitle(e.issue, shellName(sh)),
    role: 'shell',
    epoch: sh.epoch,
    tip: shellTip(sh, e.issue),
    idle: false,
    hasRing: false,
    desc: sh.cmd && sh.cmd !== shellName(sh) ? '$ ' + sh.cmd : undefined,
    critter: size => <Critter kind="robot" name={sh.id} mood="busy" tone="work" size={size} />,
    open: () => openSession(e.parent, paired, rollouts),
    inert: inertSession(e.parent, rollouts),
  }
}

const STOP_TEXT: Record<string, string> = {
  planner: 'End the planner now without saving? It stays stopped until you start it.',
  item: 'Stop the session? Its item waits for your Resume.',
}

export function stopOf(s: SessionRow, rollouts: RolloutRow[]): Stop | undefined {
  if (s.state !== 'running') return undefined
  if (s.kind === 'rollout') {
    const r = rolloutOf(s, rollouts)
    return r?.can.stop
      ? { cmd: 'rollout-stop', args: { id: r.id }, title: 'Stop ' + s.name, confirm: 'End the running check?' }
      : undefined
  }
  const confirm = STOP_TEXT[s.kind === 'planner' ? 'planner' : s.name.split(':')[0]] ?? 'Stop the session?'
  return { cmd: 'session-stop', args: { name: s.name }, title: 'Stop ' + s.name, confirm }
}

export function StopBtn({ stop, className }: { stop: Stop; className?: string }) {
  return (
    <Cmd
      {...stop}
      icon={<Square className="size-3 fill-current" />}
      title={stop.title}
      confirm={stop.confirm}
      className={clsx('justify-center', className)}
    />
  )
}

function Tile({ v }: { v: View }) {
  return (
    <div className={clsx(TILE, !v.inert && TILE_LIVE, v.idle && 'opacity-50')}>
      <TileBody
        critter={v.critter(26)}
        title={
          <button
            type="button"
            onClick={v.open}
            aria-disabled={v.inert || undefined}
            title={v.inert ? tipOf(v.tip, NO_PAGE) : v.tip}
            aria-label={v.inert ? undefined : v.tip}
            className={clsx(
              "block max-w-full truncate text-left after:absolute after:inset-0 after:rounded-xl after:content-[''] focus-visible:outline-none focus-visible:after:ring-2 focus-visible:after:ring-accent",
              v.inert ? 'cursor-default text-mute' : 'cursor-pointer',
            )}
          >
            {v.title}
            {v.inert && <span className="sr-only"> ({NO_PAGE})</span>}
          </button>
        }
        chip={v.noChip ? undefined : v.role}
        chipTone="t-idle"
        desc={v.desc}
        since={v.epoch ? <Age epoch={v.epoch} /> : undefined}
        end={v.stop && <StopBtn stop={v.stop} className="relative z-10" />}
        whole={v.hasRing}
      />
    </div>
  )
}

const CHIP = 'chip-t t-idle flex-none rounded-full px-1.5 font-mono text-[10px] leading-[15px]'

// One line: who, role, model and effort, a context ring for a session, age.
function Line({ v }: { v: View }) {
  const meta = modelLine(v.model, v.effort)
  return (
    <div
      className={clsx(
        'flex h-8 w-full min-w-0 items-center gap-2 border-t border-line first:border-t-0',
        !v.inert && 'hover:bg-hover',
        v.idle && 'opacity-50',
      )}
    >
      <button
        type="button"
        onClick={v.open}
        aria-disabled={v.inert || undefined}
        title={v.inert ? tipOf(v.tip, NO_PAGE) : v.tip}
        aria-label={v.inert ? undefined : v.tip}
        className={clsx(
          'flex h-full min-w-0 flex-1 items-center gap-2 text-left focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none focus-visible:ring-inset',
          v.inert ? 'cursor-default' : 'cursor-pointer',
        )}
      >
        <span className="flex-none">{v.critter(22)}</span>
        <span className={clsx('min-w-0 flex-1 truncate text-[12.5px] font-semibold', v.inert && 'text-mute')}>
          {v.title}
        </span>
        <span className={CHIP}>{v.role}</span>
        {meta && <span className="flex-none text-[11.5px] text-mute">{meta}</span>}
        {v.hasRing && <CtxRing ctx={v.ctx} />}
        {v.epoch ? <Age epoch={v.epoch} className="w-7 flex-none text-right text-[11px] text-faint" /> : null}
        {v.inert && <span className="sr-only"> ({NO_PAGE})</span>}
      </button>
      {v.stop && <StopBtn stop={v.stop} className="flex-none" />}
    </div>
  )
}

// The entries as pets or lines.
export function CrewList({ entries, mode, inset }: { entries: Entry[]; mode: CrewMode; inset?: boolean }) {
  const board = useBoard()
  const panel = usePanel()
  const sessionTip = useSessionTip()
  const { paired } = usePair()
  if (!entries.length) return <Empty>Nobody is in the office.</Empty>
  const views = entries.map(e => viewOf(e, board, sessionTip, paired))
  if (mode === 'mini') {
    const items: CrewItem[] = views.map(v => ({
      key: v.key,
      tip: v.tip,
      icon: v.critter(22),
      idle: v.idle,
      open: v.open,
      inert: v.inert,
    }))
    return (
      <div className={clsx(inset && panel && 'px-3 py-2', inset && !panel && 'p-3')}>
        <CrewMini items={items} />
      </div>
    )
  }
  if (mode === 'list')
    return (
      <div className={clsx(inset && panel && 'px-3', inset && !panel && 'px-4')}>
        {views.map(v => (
          <Line key={v.key} v={v} />
        ))}
      </div>
    )
  return (
    <div className={clsx(inset && !panel ? CREW_GRID : TILES, inset && (panel ? 'px-3 py-2' : 'p-3'))}>
      <AnimatePresence initial={false}>
        {views.map((v, i) => (
          <Pop key={v.key} i={i}>
            <Tile v={v} />
          </Pop>
        ))}
      </AnimatePresence>
    </div>
  )
}

function CrewBody({ scope, hide }: { scope: CrewScope; hide?: (e: Entry) => boolean }) {
  const board = useBoard()
  const [mode] = useCrewMode()
  const entries = crewEntries(board?.sessions ?? [], scope, board?.rollouts ?? []).filter(e => !hide?.(e))
  return <CrewList entries={entries} mode={mode} />
}

export const CREW_OFF = 'Lights out.'
export const CREW_ON = 'Still nobody.'

// A hero's crew: who works for it, as pets or lines; the mode is shared by every crew.
export function Crew({ scope, hide, id }: { scope: CrewScope; hide?: (e: Entry) => boolean; id?: string }) {
  const board = useBoard()
  const [mode, setMode] = useCrewMode()
  const [lit, setLit] = useState(false)
  const any = crewEntries(board?.sessions ?? [], scope, board?.rollouts ?? []).some(e => !hide?.(e))
  if (!any)
    return (
      <div
        id={id}
        title="Nobody is working here."
        className="relative mt-2.5 flex h-8 items-center gap-2 border-t border-line"
      >
        <span className="text-[11px] tracking-wide text-mute uppercase">Crew</span>
        <span className="flex-1" />
        <BulbScene lit={lit} onToggle={() => setLit(v => !v)} />
        <span className={clsx('w-[5.25rem] truncate text-right text-[11.5px]', lit ? 'text-fg' : 'text-mute')}>
          {lit ? CREW_ON : CREW_OFF}
        </span>
      </div>
    )
  if (mode === 'mini')
    return (
      <div id={id} className="relative mt-2.5 flex items-center gap-2 border-t border-line pt-1.5">
        <div className="min-w-0 flex-1">
          <CrewBody scope={scope} hide={hide} />
        </div>
        <div className="flex-none">
          <CrewModeToggle value={mode} onChange={setMode} />
        </div>
      </div>
    )
  return (
    <div id={id} className="relative mt-2.5 border-t border-line pt-1.5">
      <div className="mb-1.5 flex items-center justify-between">
        <span className="text-[11px] tracking-wide text-mute uppercase">Crew</span>
        <CrewModeToggle value={mode} onChange={setMode} />
      </div>
      <CrewBody scope={scope} hide={hide} />
    </div>
  )
}
