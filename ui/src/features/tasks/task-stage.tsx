import { Hammer, Mail } from 'lucide-react'

import {
  agentKind,
  agentTip,
  CISpot,
  CommandsSpot,
  Crowd,
  deploySpot,
  liveOf,
  moodOf,
  moodWith,
  partLabel,
  phaseOf,
  roleByCritter,
  shellTip,
  Spot,
  spotOf,
  TalkSpot,
  useLiveMoods,
  useNow,
  useUserAct,
  youSpot,
  type Face,
  type GridSpot,
  type Say,
} from '../../sdk'

import type { AgentRow, Board, ItemView, SessionRow, TaskRow } from '../../sdk'

const RECENT_S = 180

export const repoOf = (s: SessionRow) => s.repo ?? ''

// A step session's part label (session name `item:ID:ROLE:N`), else its repo.
export function workerLabel(s: SessionRow, parts: ItemView[]) {
  const id = /^item:(\d+):/.exec(s.name)?.[1]
  const p = id ? parts.find(x => String(x.id) === id) : undefined
  return p ? partLabel(p) : repoOf(s)
}

// Everything at work for one task, as grid spots of the item set: the user's act, CI, its workers, deploys, the
// user's commands, patrol's mail to the planner and the talk of the planner and each worker with patrol.
export function useTaskStage(b: Board, t: TaskRow | undefined, key: string) {
  const now = useNow(5000) / 1000
  const moods = useLiveMoods()
  const mine = b.sessions.filter(s => s.task === key && s.state === 'running')
  const planner = mine.find(s => s.kind === 'planner')
  const workers = mine.filter(s => s.kind === 'step')
  const parts = b.tasks.find(x => x.key === key)?.parts ?? []
  const mrs = b.mrs.filter(m => m.key === key)
  const { failed, running, rel, ro, flights } = liveOf(b, t ? [t] : [], mrs, k => k === key)
  const you = useUserAct(x => x === 'task:' + key || mrs.some(m => x === 'mr:' + m.url))
  const mail = (b.mail ?? []).filter(m => m.task === key && now - m.at < RECENT_S)
  const talkOf = (name: string) => (b.talk ?? []).filter(r => r.session === name && now - r.at < RECENT_S)
  const plannerTalk = planner ? talkOf(planner.name) : []
  const agents = planner?.agents ?? []
  const isExpert = (a: AgentRow) => !!roleByCritter(agentKind(a))?.expert || a.type === 'sage'
  const face = (a: AgentRow): Face => ({
    key: a.id,
    kind: agentKind(a),
    name: a.model || a.id,
    tip: agentTip(a),
    s: planner,
  })
  const expertAgent = agents.find(isExpert)
  const expert = expertAgent && face(expertAgent)
  const guests: Face[] = [
    ...agents.filter(a => a !== expertAgent).map(face),
    ...(planner?.shells ?? []).map(sh => ({ key: sh.id, kind: 'robot', name: sh.id, tip: shellTip(sh), s: planner })),
  ]
  const crew: Face[] = workers.map(s => ({
    key: s.name,
    kind: 'worker',
    name: s.name,
    tip: workerLabel(s, parts) + ' · ' + (s.busy ? 'at work' : 'waits'),
    s,
    mood: moodWith(moodOf(s, b) === 'busy' ? 'busy' : 'idle', moods[s.name]),
  }))
  const spots: (GridSpot | false)[] = [
    !!you && youSpot(you),
    failed.length + running.length > 0 && spotOf('ci', <CISpot key="ci" failed={failed} running={running} />),
    crew.length > 0 &&
      spotOf(
        'workers',
        <Spot key="workers" icon={Hammer} label="Parts" text={workers.map(s => workerLabel(s, parts)).join(', ')}>
          <Crowd faces={crew} />
        </Spot>,
        { label: 'Parts', busy: true },
      ),
    rel.length + ro.length > 0 && deploySpot(rel, ro),
    flights.length > 0 && spotOf('acts', <CommandsSpot key="acts" flights={flights} />, { busy: true }),
    mail.length > 0 &&
      spotOf(
        'mail',
        <Spot key="mail" icon={Mail} label="Mail" text={mail.length > 1 ? mail.length + ' to planner' : 'to planner'}>
          <span title={mail[0].text} className="min-w-0 flex-1 truncate pb-0.5 font-mono text-[11px] text-mute">
            {mail[0].text}
          </span>
        </Spot>,
      ),
    plannerTalk.length > 0 &&
      spotOf('talk', <TalkSpot key="talk-planner" rows={plannerTalk} head="Planner" />, { key: 'talk-planner' }),
    ...workers.map(s => {
      const rows = talkOf(s.name)
      return (
        rows.length > 0 &&
        spotOf('talk', <TalkSpot key={'talk-' + s.name} rows={rows} head={workerLabel(s, parts)} />, {
          key: 'talk-' + s.name,
          label: workerLabel(s, parts),
        })
      )
    }),
  ]
  return { spots, planner: planner, guests, expert, busy: !!planner || spots.some(Boolean) }
}

export function taskSay(t: TaskRow | undefined, planner: SessionRow | undefined, why: string): Say {
  const line = phaseOf(t)
  if (t?.you) return { text: 'Your move', sub: why || 'see below', tone: 'you' }
  if (t?.stage === 'done' || t?.stage === 'release') return { text: 'Merged', sub: line, tone: 'done' }
  if (!planner)
    return { text: 'Planner is off', sub: line && line !== 'idle' ? line : 'start it to go on', tone: 'idle' }
  return { text: 'Thinking', sub: line, tone: 'work' }
}
