import { Building2, Coffee, Hammer } from 'lucide-react'

import {
  ciChip,
  CISpot,
  CommandsSpot,
  Crowd,
  deploySpot,
  devkubeChip,
  DevkubeSpot,
  garageMoves,
  isOffer,
  liveOf,
  moodOf,
  moodText,
  MREventsSpot,
  refId,
  Spot,
  SPOT_KINDS,
  spotOf,
  taskMoves,
  tipOf,
  plural,
  yourMove,
  youSpot,
  type Face,
  type GridSpot,
  type Say,
} from '../../sdk'
import { repoOf } from './task-stage'

import type { Board, TaskRow, UserAct } from '../../sdk'

export const tasksAct = (t: string) => t.startsWith('task:') || t.startsWith('mr:')

const NAMES = 3
const MR_EVENTS_RECENT_S = 180
// A planner that asks the user stands above every other spot.
const LEADS = 10

function moveNames(b: Board): string[] {
  const m = yourMove(b)
  const t = taskMoves(b)
  return [
    ...new Set([
      ...t.asks.map(a => a.refText),
      ...t.rest.map(r => r.key),
      ...m.mrs.map(x => x.key ?? x.name),
      ...m.rev.map(r => 'review ' + r.id),
      ...m.rel.map(r => r.name),
      ...m.ro.map(r => `${r.service} ${r.env}`),
      ...m.issues.map(i => '#' + i.id),
      ...m.moves.filter(x => x.kind === 'question' && x.item_kind === 'issue').map(x => '#' + x.item),
      ...m.moves
        .filter(x => x.kind === 'instruction')
        .map(x => (isOffer(x) ? 'task offer #' : 'instruction #') + refId(x.ref)),
      ...garageMoves(b).map(c => c.what),
    ]),
  ]
}

const list = (names: string[]) => names.slice(0, NAMES).join(', ') + (names.length > NAMES ? ', …' : '')

function hqText(asking: Face[], all: number) {
  if (!asking.length) return all + ' running'
  const ask = asking.length === 1 ? asking[0].name + ' asks you' : asking.length + ' ask you'
  return all > asking.length ? ask + ' · ' + all + ' running' : ask
}

function rootLine(asking: Face[], all: Face[]) {
  const names = (fs: Face[]) => list(fs.map(f => f.name))
  if (!asking.length) return names(all) + ' running'
  const ask = names(asking) + (asking.length === 1 ? ' asks you' : ' ask you')
  const rest = all.filter(f => !asking.includes(f))
  return rest.length ? ask + ' · ' + names(rest) + ' running' : ask
}

// Everything at work across the tasks, as grid spots of the leader set: a planner that asks leads, then the user's
// act, CI, deploys, the planners, the workers, patrol's commands, its MR events by `now` and the held devkubes.
export function tasksStage(
  b: Board,
  tasks: TaskRow[],
  you?: UserAct,
  now?: number,
): { spots: (GridSpot | false)[]; say: Say; line: string } {
  const keys = new Set(tasks.map(t => t.key))
  const mrevents = (b.mrevents ?? []).filter(
    r => keys.has(r.task ?? '') && now !== undefined && now - r.at < MR_EVENTS_RECENT_S,
  )
  const live = b.sessions.filter(s => s.state === 'running' && !!s.task && keys.has(s.task))
  const { failed, running, rel, ro, flights } = liveOf(b, tasks, b.mrs, () => true)
  const hqs: Face[] = live
    .filter(s => s.kind === 'planner')
    .map(s => {
      const mood = moodOf(s, b)
      const t = tasks.find(x => x.key === s.task)
      return { key: s.name, kind: 'planner', name: s.name, tip: tipOf(s.name, t?.summary, moodText(s, mood)), s, mood }
    })
    .sort((x, y) => Number(y.mood === 'asks') - Number(x.mood === 'asks'))
  const asking = hqs.filter(f => f.mood === 'asks')
  const workers = live.filter(s => s.kind === 'step')
  const crew: Face[] = workers.map(s => ({
    key: s.name,
    kind: 'worker',
    name: s.name,
    tip: s.task + ' · ' + repoOf(s) + ' · ' + (s.busy ? 'at work' : 'waits'),
    s,
    mood: moodOf(s, b) === 'busy' ? 'busy' : 'idle',
  }))
  const tasksAt = new Set(workers.map(s => s.task)).size
  const leases = (b.devkubes ?? []).filter(r => keys.has(r.holder))
  const plannerFit = SPOT_KINDS.planner.fit
  const spots = [
    hqs.length > 0 &&
      spotOf(
        'planner',
        <Spot key="planner" icon={Building2} label="Planner" text={hqText(asking, hqs.length)}>
          <Crowd faces={hqs} />
        </Spot>,
        {
          fit: asking.length > 0 ? { ...plannerFit, weight: LEADS } : plannerFit,
          busy: true,
          chip: {
            text: asking.length > 0 ? `${asking.length} ask${asking.length === 1 ? 's' : ''}` : String(hqs.length),
          },
        },
      ),
    !!you && youSpot(you),
    failed.length + running.length > 0 &&
      spotOf('ci', <CISpot key="ci" failed={failed} running={running} />, { chip: ciChip({ failed, running }) }),
    rel.length + ro.length > 0 && deploySpot(rel, ro),
    crew.length > 0 &&
      spotOf(
        'workers',
        <Spot key="workers" icon={Hammer} label="Workers" text={`${crew.length} in ${plural(tasksAt, 'task')}`}>
          <Crowd faces={crew} />
        </Spot>,
        { busy: true, chip: { text: String(crew.length) } },
      ),
    flights.length > 0 &&
      spotOf('acts', <CommandsSpot key="acts" flights={flights} />, {
        busy: true,
        chip: { text: String(flights.length) },
      }),
    mrevents.length > 0 &&
      spotOf('mrevents', <MREventsSpot key="mrevents" rows={mrevents} />, { chip: { text: String(mrevents.length) } }),
    leases.length > 0 &&
      spotOf('devkube', <DevkubeSpot key="devkube" leases={leases} />, { chip: devkubeChip(leases) }),
  ]
  const names = moveNames(b)
  const say: Say = names.length
    ? { text: 'Your move', sub: list(names), tone: 'you' }
    : { text: 'All quiet', sub: 'no planner running', tone: 'idle', icon: Coffee }
  let line = hqs.length ? rootLine(asking, hqs) : 'no planner running'
  if (names.length) line = 'next: ' + list(names)
  return { spots, say, line }
}
