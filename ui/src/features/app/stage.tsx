import { useContext, useRef } from 'react'
import clsx from 'clsx'
import {
  Activity,
  Bot,
  Eye,
  GitMerge,
  Hammer,
  Package,
  PlugZap,
  RotateCw,
  Send,
  Ticket,
  Unplug,
  WandSparkles,
  type LucideIcon,
} from 'lucide-react'
import { motion, useReducedMotion } from 'motion/react'

import {
  ageOf,
  aloneFit,
  Critter,
  deliveriesChip,
  DeliveriesSpot,
  deploySpot,
  devkubeChip,
  DevkubeSpot,
  first,
  GridSpots,
  Lane,
  liveOf,
  movingDeliveries,
  MREventsSpot,
  perRowOf,
  pillOf,
  Query,
  reloadPhase,
  roomOf,
  sessionCritter,
  sessionLabel,
  Spot,
  SPOT_KINDS,
  SpotCell,
  spotOf,
  phoneWhy,
  startUpdate,
  talkChip,
  TalkSpot,
  useArm,
  useHealth,
  useNow,
  usePanel,
  useSpotRoom,
  type GridSpot,
  type Pose,
  type Say,
  type SpotChip,
  type SpotFit,
  type SpotKindKey,
} from '../../sdk'
import { powerLive, PowerSpot, useHeld, usePeak, useQueryScene } from '../../sdk/patrol'

import type { Board, ChangeRow, CommandRow, TalkRow } from '../../sdk'

type PowerUnit = ReturnType<typeof powerLive>[number]

const RECENT_S = 180
const ROW_MAX = 3
const CROWD_MAX = 4
const AUTO_LINES = 2
const LINE = 16
const CMD_LINE = 20
const CHIP_LINE = 20
const CHIP_GAP = 3
const FACE = 26
const FACE_GAP = 6
const TASK_KEY = /^[A-Z][A-Z0-9]+-\d+$/

type Health = ReturnType<typeof useHealth>

// A session as its critter: a planner by its task, a step by its role.
function SessionFace({
  kind,
  name,
  task,
  item,
  mood,
  size,
}: {
  kind: string
  name: string
  task?: string
  item?: string
  mood: Pose
  size: number
}) {
  const c = kind === 'planner' ? { kind, name: task || name } : sessionCritter({ kind, name, item })
  return <Critter kind={c.kind} name={c.name} mood={mood} size={size} />
}

// Where a command goes: a planner for a task key, GitLab for an MR, Jira or the sidebar otherwise.
function Target({ c }: { c: CommandRow }) {
  const t = c.target ?? ''
  if (TASK_KEY.test(t)) return <Critter kind="planner" name={t} mood="waits" size={CMD_LINE} />
  if (t === 'steward') return <Critter kind="steward" name="steward" mood="waits" size={CMD_LINE} />
  let Icon: LucideIcon = Bot
  if (t.includes('!') || t.startsWith('http')) Icon = GitMerge
  else if (c.cmd === 'refresh') Icon = Ticket
  return <Icon className="size-5 text-mute" />
}

// The pending issues, then the commits ahead of this build.
function updateLines(b: Board) {
  const pending = new Set(b.steward.pending ?? [])
  return [
    ...b.steward.issues
      .filter(i => i.state === 'done' && pending.has(i.id))
      .map(i => `#${i.id} ${first(i.text).replace(/[`*]/g, '')}`),
    ...(b.ahead ?? []).map(c => c.subject),
  ]
}

// An update waiting on main, or one that runs now; a click arms it, a second one updates.
function UpdateSpot({ b, phase }: { b: Board; phase?: string }) {
  const calm = useReducedMotion()
  const button = useRef<HTMLButtonElement>(null)
  const { armed, arm, disarm } = useArm(undefined, undefined, button)
  const panel = usePanel()
  const lines = updateLines(b)
  const ahead = lines.length
  const head = lines[0] ?? 'main moved since this build'
  const room = useSpotRoom(LINE) ?? 0
  const why = phoneWhy('reload')
  if (phase)
    return (
      <Spot key="update" icon={Hammer} label="Update" text={phase}>
        <Critter kind="patrol" name="patrol" mood="winding" size={30} />
        <motion.span
          className="t-work tone pb-1"
          animate={calm ? undefined : { rotate: [-30, 20, -30] }}
          transition={{ duration: 0.6, repeat: Infinity }}
        >
          <Hammer className="size-4" />
        </motion.span>
      </Spot>
    )
  return (
    <Spot key="update" icon={RotateCw} label="Update" text={ahead ? `${ahead} behind main` : 'behind main'}>
      {room > 1 && ahead > 0 ? (
        <span className="flex min-w-0 flex-1 flex-col self-stretch pb-0.5">
          {lines.slice(0, room).map((l, i) => (
            <span key={i} title={l} className="truncate text-meta leading-[16px] text-mute">
              {l}
            </span>
          ))}
        </span>
      ) : (
        <span className="min-w-0 flex-1 truncate pb-0.5 text-meta text-mute" title={ahead ? lines.join('\n') : head}>
          {head}
        </span>
      )}
      <button
        ref={button}
        type="button"
        aria-disabled={!!why || undefined}
        title={why}
        data-armed={armed ? 'you' : undefined}
        onClick={() => {
          if (why) return
          if (!armed) return arm()
          disarm()
          startUpdate()
        }}
        onBlur={disarm}
        className={clsx(
          'h-6 flex-none rounded-md px-2 text-meta font-medium',
          why ? 'cursor-not-allowed border border-line text-mute' : 't-you cursor-pointer',
          !why &&
            (armed ? 'bg-[var(--t)] text-[var(--on-t)] shadow-[0_0_0_2px_var(--panel),0_0_0_4px_var(--t)]' : 'chip-t'),
          !why && armed && !panel && 'armed',
        )}
      >
        Update
        {why && <span className="sr-only"> ({why})</span>}
      </button>
    </Spot>
  )
}

function StoppingSpot({ b }: { b: Board }) {
  const winding = b.sessions.filter(s => s.wind)
  const cell = useContext(SpotCell)
  const most = cell ? Math.max(CROWD_MAX, perRowOf(cell.cols, FACE) * roomOf(cell.rows, FACE, FACE_GAP)) : CROWD_MAX
  return (
    <Spot key="stop" icon={Unplug} label="Stopping" text={winding.length ? `waits for ${winding.length}` : 'ending'}>
      <span className="flex min-w-0 flex-1 flex-wrap items-end gap-1.5">
        {winding.slice(0, most).map(s => (
          <span key={s.name} title={s.name + ' · ' + s.wind}>
            <SessionFace kind={s.kind} name={s.name} task={s.task} item={s.item} mood="winding" size={FACE} />
          </span>
        ))}
      </span>
    </Spot>
  )
}

function CommandsSpot({ cmds }: { cmds: CommandRow[] }) {
  const most = Math.max(ROW_MAX, useSpotRoom(CMD_LINE) ?? 0)
  return (
    <Spot key="cmds" icon={Send} label="Commands" text={cmds.length + ' in flight'}>
      <span className="flex min-w-0 flex-1 flex-col gap-1">
        {cmds.slice(0, most).map(c => (
          <span key={c.cmd + (c.target ?? '')} className="flex h-5 min-w-0 items-center gap-1.5">
            <span className="w-20 min-w-0 truncate font-mono text-time" title={[c.cmd, c.target].join(' ')}>
              {c.cmd}
            </span>
            <Lane go={c.state === 'running'} icon={Package} />
            <Target c={c} />
          </span>
        ))}
      </span>
    </Spot>
  )
}

// The session of a talk row as its label and critter; the board knows its kind while it runs, its name says it after.
function talkWho(b: Board, name: string) {
  const s = b.sessions.find(x => x.name === name)
  const kind = s?.kind ?? kindOfName(name)
  const item = s?.item ?? b.ended?.find(e => e.name === name)?.item
  return {
    head: sessionLabel({ kind, name }),
    face: <SessionFace kind={kind} name={name} task={s?.task} item={item} mood="busy" size={30} />,
  }
}

function kindOfName(name: string) {
  if (name === 'steward') return 'steward'
  if (name.startsWith('item:') || name.startsWith('ask:')) return 'step'
  if (name.startsWith('review:')) return 'review'
  if (name.startsWith('rollout:')) return 'rollout'
  if (name.startsWith('chat-')) return 'chat'
  if (name.endsWith(':sh')) return 'shell'
  return name.includes(':') ? 'worker' : 'planner'
}

function AutopilotSpot({ lines }: { lines: string[] }) {
  const room = useSpotRoom(LINE, 0) ?? AUTO_LINES
  return (
    <Spot
      key="auto"
      icon={WandSparkles}
      label="On its own"
      text={lines.length > 1 ? `${lines.length} actions` : undefined}
    >
      <span className="flex min-w-0 flex-1 flex-col">
        {lines.slice(0, room).map(l => (
          <span key={l} title={l} className="truncate text-meta leading-[16px] text-mute">
            {l}
          </span>
        ))}
      </span>
    </Spot>
  )
}

// What patrol says while nothing runs: watching, stopping, or the page's own lost link.
export function patrolSay(b: Board, h: Health): Say {
  if (!h.connected)
    return { text: 'Disconnected', sub: 'patrol is not answering this page', tone: 'fail', icon: PlugZap }
  if (b.state === 'stopping') return { text: 'Stopping', sub: 'sessions are saving', tone: 'work', icon: Unplug }
  return { text: 'Watching', sub: b.next ? 'next refresh ' + b.next : 'all jobs refreshed', tone: 'done', icon: Eye }
}

export function patrolMood(b: Board, busy: boolean): Pose {
  if (b.state === 'stopping') return 'winding'
  if (busy) return 'busy'
  if (b.stale) return 'stale'
  return 'waits'
}

// Past what max holds, min and max both grow to 4 columns and the fewest rows that hold `lines` (up to alone's).
export function needFit(fit: SpotFit, lines: number, line: number, gap?: number): SpotFit {
  const cap = fit.alone?.[1] ?? fit.max[1]
  if (lines <= roomOf(fit.max[1], line, gap) || cap <= fit.max[1]) return fit
  let rows = cap
  for (let r = fit.max[1] + 1; r < cap; r++)
    if (roomOf(r, line, gap) >= lines) {
      rows = r
      break
    }
  return { ...fit, min: [4, rows], max: [4, rows] }
}

// The hero's first line: idle (or held) lifts to checking or working by the live spots.
export function patrolStatus(state: string, live: { checks: boolean; busy: boolean }) {
  const base = state.startsWith('held') ? 'idle' : state
  if (base !== 'idle') return base
  if (live.checks) return 'checking'
  return live.busy ? 'working' : 'idle'
}

const count = (rows: unknown[]): SpotChip => ({ text: String(rows.length) })

function powerChip(units: PowerUnit[]): SpotChip {
  const failed = units.filter(u => u.error && !u.moving).length
  return failed ? { text: `${failed} failed`, tone: 'fail' } : count(units)
}

const LAST_S = 900
const SLOT_S = 300
const FUN = [
  'polishing the sensors',
  'counting the jobs, twice',
  'listening to the sessions breathe',
  'watching the board, one eye open',
  'sipping a cup of fresh builds',
  'keeping the loop warm',
  'practising its salute',
  'daydreaming about green pipelines',
]

function lastAction(b: Board): { text: string; at: number } | undefined {
  const talk = (b.talk ?? []).reduce<TalkRow | undefined>((m, r) => (!m || r.at > m.at ? r : m), undefined)
  const change = b.changes.reduce<ChangeRow | undefined>((m, c) => (!m || c.at > m.at ? c : m), undefined)
  if (talk && (!change || talk.at >= change.at)) {
    const name = talk.session ?? ''
    const kind = b.sessions.find(s => s.name === name)?.kind ?? kindOfName(name)
    const who = name ? sessionLabel({ kind, name }) : ''
    return { text: [who, talk.text].filter(Boolean).join(' '), at: talk.at }
  }
  return change && { text: (change.key ? change.key + ' ' : '') + change.text, at: change.at }
}

// The hero's second line: work now, else the last action under 15 minutes old, else a fun line fixed per 5-minute slot.
export function patrolLine(now: {
  checking?: string
  reload?: string
  status: string
  winding: number
  cmds: string[]
  last?: { text: string; at: number }
  now: number
}) {
  const work = [
    now.checking,
    now.reload && now.reload !== now.status ? 'reloading: ' + now.reload : '',
    now.winding > 0 ? `saving ${now.winding} sessions` : '',
    ...now.cmds.map(c => 'running ' + c),
  ]
    .filter(Boolean)
    .join(' · ')
  if (work) return work
  const { last } = now
  if (last && now.now - last.at < LAST_S) return `${last.text} · ${ageOf(last.at, now.now)}`
  return FUN[Math.floor(now.now / SLOT_S) % FUN.length]
}

// Everything patrol does now, laid out on the grid by weight, what does not fit in the mini strip: its checks, an
// update, a stop, commands, docker and kind in motion, talk, deliveries in motion, MR events and what it did on its own.
export function usePatrolStage(b: Board) {
  const h = useHealth()
  const now = useNow(5000) / 1000
  const query = useQueryScene(b.jobs)
  const checking = useHeld(query.active ? 'on' : undefined, 1800)
  const recent = (at?: number) => !!at && now - at < RECENT_S
  const cmds = b.commands.filter(c => (c.state === 'running' || c.state === 'queued') && c.cmd !== 'refresh')
  const talk = (b.talk ?? []).filter(r => recent(r.at))
  const auto = b.changes.filter(c => recent(c.at)).map(c => (c.key ? c.key + ' ' : '') + c.text)
  const updating = (h.update && h.update !== 'building' ? h.update : reloadPhase(b)) ?? h.update ?? undefined
  const running = query.jobs.filter(j => j.state === 'running').length
  const winding = b.sessions.filter(s => s.wind).length
  const { rel, ro } = liveOf(b, [], [], () => true)
  const leases = b.devkubes ?? []
  const power = powerLive(b)
  const deliveries = movingDeliveries(b.deliveries ?? [], now)
  const mrevents = (b.mrevents ?? []).filter(r => recent(r.at))
  const kind = (k: SpotKindKey) => SPOT_KINDS[k].fit
  const perRow = perRowOf(kind('stop').alone?.[0] ?? kind('stop').max[0], FACE)
  const chipRows = usePeak(Math.ceil(running / 2), 1800)
  const fit = {
    checks: aloneFit(needFit(kind('checks'), chipRows, CHIP_LINE, CHIP_GAP), chipRows, CHIP_LINE, 3, CHIP_GAP),
    update: aloneFit(kind('update'), updating ? 1 : updateLines(b).length, LINE, 1),
    stop: aloneFit(kind('stop'), Math.ceil(winding / perRow), FACE, 1, FACE_GAP),
    cmds: aloneFit(kind('cmds'), cmds.length, CMD_LINE, ROW_MAX),
    devkube: aloneFit(kind('devkube'), leases.length, LINE, 1),
    power: aloneFit(kind('power'), power.length, LINE, 1),
    talk: aloneFit(kind('talk'), talk.length + 1, LINE, 2),
    auto: aloneFit(kind('auto'), auto.length, LINE, 0, 0),
    deliveries: aloneFit(kind('deliveries'), deliveries.length, LINE, 1),
    mrevents: aloneFit(kind('mrevents'), mrevents.length, LINE, 1),
  }
  const spots: (GridSpot | false)[] = [
    !!checking &&
      spotOf(
        'checks',
        <Spot key="checks" icon={Activity} label="Checks" text={query.line || undefined}>
          <Query jobs={query.jobs} />
        </Spot>,
        { fit: fit.checks, busy: true, chip: { text: running ? String(running) : 'done' } },
      ),
    !!(updating || b.stale) &&
      spotOf('update', <UpdateSpot key="update" b={b} phase={updating} />, {
        fit: fit.update,
        icon: updating ? Hammer : RotateCw,
        chip: { text: updating ?? (updateLines(b).length ? String(updateLines(b).length) : 'behind') },
      }),
    b.state === 'stopping' &&
      spotOf('stop', <StoppingSpot key="stop" b={b} />, {
        fit: fit.stop,
        chip: { text: winding ? String(winding) : 'ending' },
      }),
    cmds.length > 0 && spotOf('cmds', <CommandsSpot key="cmds" cmds={cmds} />, { fit: fit.cmds, chip: count(cmds) }),
    rel.length + ro.length > 0 && deploySpot(rel, ro),
    leases.length > 0 &&
      spotOf('devkube', <DevkubeSpot key="devkube" leases={leases} />, {
        fit: fit.devkube,
        chip: devkubeChip(leases),
      }),
    power.length > 0 &&
      spotOf('power', <PowerSpot key="power" b={b} units={power} />, {
        fit: fit.power,
        busy: true,
        chip: powerChip(power),
      }),
    talk.length > 0 &&
      spotOf('talk', <TalkSpot key="talk" rows={talk} who={r => talkWho(b, r.session ?? '')} />, {
        fit: fit.talk,
        chip: talkChip(talk),
      }),
    deliveries.length > 0 &&
      spotOf('deliveries', <DeliveriesSpot key="deliveries" rows={deliveries} />, {
        fit: fit.deliveries,
        chip: deliveriesChip(deliveries),
      }),
    mrevents.length > 0 &&
      spotOf('mrevents', <MREventsSpot key="mrevents" rows={mrevents} />, {
        fit: fit.mrevents,
        chip: count(mrevents),
      }),
    auto.length > 0 && spotOf('auto', <AutopilotSpot key="auto" lines={auto} />, { fit: fit.auto, chip: count(auto) }),
  ]
  const live = spots.filter((s): s is GridSpot => !!s)
  const busy = live.length > 0
  const pill = pillOf(h)
  const status = patrolStatus(pill.text, {
    checks: live.some(s => s.key === 'checks'),
    busy: live.some(s => s.key !== 'update' || !!updating),
  })
  return {
    node: <GridSpots spots={spots} say={patrolSay(b, h)} />,
    spots: live,
    busy,
    mood: patrolMood(b, busy),
    status,
    tone: status === 'idle' ? pill.tone : ('work' as const),
    line: patrolLine({
      checking: query.line,
      reload: reloadPhase(b),
      status,
      winding,
      cmds: cmds.map(c => c.cmd),
      last: lastAction(b),
      now,
    }),
  }
}
