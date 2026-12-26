import { useState, type ReactNode } from 'react'
import clsx from 'clsx'
import {
  Boxes,
  GitMerge,
  ListChecks,
  Mail,
  MailExclamationPoint,
  MessagesSquare,
  Package,
  Rocket,
  Send,
  Workflow,
  type LucideIcon,
} from 'lucide-react'
import { motion, useReducedMotion } from 'motion/react'

import { rolloutLive } from '../scene/acts'
import { type DevkubeRow } from '../lib/devkube'
import { roleInfo } from '../lib/registry'
import { isLive } from '../lib/release'
import { useReactionFlash } from '../live/reactions'
import { Critter, sessionCritter, stepOf } from '../scene/critter'
import { SPOT_KINDS, spotOf } from '../scene/spot-kinds'
import { aloneFit, LINES, Lines, Spot, useSpotRoom, type GridSpot, type SpotChip } from '../scene/spots'
import { useLoadedBoard, useNow, usePageClock } from '../lib/store'
import { ageOf } from '../ui/marks'

import type { DeliveryRow, MREventRow } from '../api/web'
import type { Board, CommandAct, MRRow, ReleaseRow, RolloutRow, SessionRow, TalkRow, TaskRow } from '../lib/types'

const CHIPS = 4
const CHIP_LINE = 18
const ANSWER_HOLD_S = 6
const OLDER_LINE = 16
const DEPLOY_LINE = 16

export type Flight = { key: string; act: CommandAct; on: string }

const flying = (a: CommandAct) => a?.state === 'running' || a?.state === 'queued'

// What is live on the board among these tasks' MRs, releases and rollouts, and patrol's commands on them.
export function liveOf(b: Board, tasks: TaskRow[], mrs: MRRow[], keep: (key?: string) => boolean) {
  const flights: Flight[] = [
    ...tasks.flatMap(t => (t.act && flying(t.act) ? [{ key: t.key, act: t.act, on: t.key }] : [])),
    ...mrs.flatMap(m => (m.act && flying(m.act) ? [{ key: m.url, act: m.act, on: m.name }] : [])),
  ]
  return {
    failed: mrs.filter(m => m.badge === 'CI failed'),
    running: mrs.filter(m => m.badge === 'CI running'),
    rel: b.releases.filter(r => keep(r.key) && (isLive(r.stage) || isLive(r.prod) || isLive(r.pipeline))),
    ro: b.rollouts.filter(r => keep(r.key) && rolloutLive(r)),
    flights,
  }
}

// The failed pipelines, else those running.
export const ciChip = ({ failed, running }: { failed: MRRow[]; running: MRRow[] }): SpotChip =>
  failed.length ? { text: `${failed.length} failed`, tone: 'fail' } : { text: String(running.length) }

const ciText = (failed: number, running: number) =>
  [failed && failed + ' failed', running && running + ' running'].filter(Boolean).join(' · ')

// Off the grid the chips wrap; in a cell they share as many rows as it holds, at least one.
function FailedChips({ failed }: { failed: MRRow[] }) {
  const room = useSpotRoom(CHIP_LINE)
  const shown = failed.slice(0, CHIPS)
  const cols = room === undefined ? undefined : Math.ceil(shown.length / Math.max(1, room))
  return (
    <span
      className={clsx(
        'min-w-0 flex-1 items-center gap-1 pb-0.5',
        cols === undefined ? 'flex flex-wrap' : 'grid justify-start',
      )}
      style={cols === undefined ? undefined : { gridTemplateColumns: `repeat(${cols}, minmax(0, max-content))` }}
    >
      {shown.map(m => (
        <a
          key={m.url}
          href={m.pipeline_url ?? m.url}
          target="_blank"
          rel="noreferrer"
          title={[m.name, m.title].filter(Boolean).join('\n\n')}
          className="t-fail chip-t max-w-full min-w-0 truncate rounded-md px-1.5 font-mono text-time leading-[18px] hover:underline"
        >
          {m.name}
        </a>
      ))}
    </span>
  )
}

export function CISpot({ failed, running, wide }: { failed: MRRow[]; running: MRRow[]; wide?: boolean }) {
  return (
    <Spot key="ci" icon={Workflow} label="CI" text={ciText(failed.length, running.length)} wide={wide}>
      {failed.length > 0 ? (
        <FailedChips failed={failed} />
      ) : (
        <Lines rows={running.map(m => ({ key: m.url, text: m.name, go: true, tip: m.title }))} icon={Workflow} />
      )}
    </Spot>
  )
}

export function DeploySpot({ rel, ro, wide }: { rel: ReleaseRow[]; ro: RolloutRow[]; wide?: boolean }) {
  const n = rel.length + ro.length
  return (
    <Spot key="deploy" icon={Rocket} label="Deploy" text={n > LINES ? n + ' live' : undefined} wide={wide}>
      <Lines
        rows={[
          ...ro.map(r =>
            r.status === 'deploying'
              ? { key: 'ro' + r.id, text: `${r.service} ${r.env}`, go: true }
              : { key: 'ro' + r.id, text: `${r.service} ${r.env}`, go: true, icon: ListChecks, pulse: true },
          ),
          ...rel.map(r => ({ key: r.url, text: `${r.name} ${r.tag}`, go: true })),
        ]}
        icon={Package}
      />
    </Spot>
  )
}

export function deploySpot(rel: ReleaseRow[], ro: RolloutRow[]): GridSpot {
  return spotOf('deploy', <DeploySpot key="deploy" rel={rel} ro={ro} />, {
    fit: aloneFit(SPOT_KINDS.deploy.fit, rel.length + ro.length, DEPLOY_LINE, 1),
    busy: true,
    chip: { text: String(rel.length + ro.length) },
  })
}

const waitingFor = (leases: DevkubeRow[]) => leases.reduce((n, l) => n + (l.waiting?.length ?? 0), 0)

export function devkubeChip(leases: DevkubeRow[]): SpotChip {
  const waiting = waitingFor(leases)
  return { text: waiting ? `${waiting} wait` : `${leases.length} held` }
}

// The held devkube namespaces, a line each with its holder; the head counts the tasks waiting for one.
export function DevkubeSpot({ leases, wide }: { leases: DevkubeRow[]; wide?: boolean }) {
  const waiting = waitingFor(leases)
  const held = leases.length > LINES ? leases.length + ' held' : undefined
  return (
    <Spot key="devkube" icon={Boxes} label="Devkube" text={waiting ? waiting + ' waiting' : held} wide={wide}>
      <Lines
        rows={leases.map(l => ({
          key: l.namespace,
          text: l.namespace + ' · ' + l.holder,
          go: !l.stale,
          tip: [l.namespace, l.holder, l.repo, l.stale].filter(Boolean).join(' · '),
        }))}
        icon={Package}
      />
    </Spot>
  )
}

const RESULT_S = 8

// The rows still moving: not yet read or failed, or ended less than RESULT_S ago (`now` in unix seconds).
export const movingDeliveries = (rows: DeliveryRow[], now: number) =>
  rows.filter(r => !r.ended || now - r.ended < RESULT_S)

export function deliveriesChip(rows: DeliveryRow[]): SpotChip {
  const stuck = rows.filter(r => r.stuck).length
  if (stuck) return { text: `${stuck} stuck`, tone: 'fail' }
  const failed = rows.filter(r => r.transport === 'failed').length
  return failed ? { text: `${failed} failed`, tone: 'fail' } : { text: String(rows.length) }
}

// The deliveries in motion, oldest first, a stuck one in the fail tone, a fresh result fading.
export function DeliveriesSpot({ rows, wide }: { rows: DeliveryRow[]; wide?: boolean }) {
  const now = usePageClock()
  const moving = movingDeliveries(rows, now)
  const stuck = moving.filter(r => r.stuck).length
  const more = moving.length > LINES ? moving.length + ' moving' : undefined
  return (
    <Spot
      key="deliveries"
      icon={MailExclamationPoint}
      label="Deliveries"
      text={stuck ? stuck + ' stuck' : more}
      wide={wide}
    >
      <Lines
        rows={moving.map(r => {
          const tip = `${r.sender} → ${r.recipient} · ${r.attempts}/${r.limit} attempts`
          if (!r.ended) {
            return {
              key: String(r.id),
              text: [r.recipient, r.held ? 'waits for limit' : r.transport, ageOf(r.at, now)].join(' · '),
              go: !r.held && r.transport === 'delivered',
              fail: r.stuck,
              tip: r.held ? `${tip} · ${r.held}` : tip,
            }
          }
          const failed = r.transport === 'failed'
          return {
            key: String(r.id),
            text: `${r.recipient} · ${failed ? 'failed' : 'read'}`,
            go: false,
            fail: failed,
            done: !failed,
            fade: { left: Math.max(0, RESULT_S - (now - r.ended)), total: RESULT_S },
            tip,
          }
        })}
        icon={Mail}
      />
    </Spot>
  )
}

// What patrol did to the MRs lately, newest first.
export function MREventsSpot({ rows, wide }: { rows: MREventRow[]; wide?: boolean }) {
  const now = usePageClock()
  return (
    <Spot
      key="mrevents"
      icon={GitMerge}
      label="MR events"
      text={rows.length > 1 ? rows.length + ' events' : undefined}
      wide={wide}
    >
      <Lines
        rows={rows.map((r, i) => ({
          key: [r.at, r.task, r.kind, i].join('\0'),
          text: [[r.task, r.text].filter(Boolean).join(' '), ageOf(r.at, now)].join(' · '),
          go: false,
          tip: [r.task, r.kind, r.text].filter(Boolean).join(' · '),
        }))}
        icon={GitMerge}
      />
    </Spot>
  )
}

export function CommandsSpot({ flights, wide }: { flights: Flight[]; wide?: boolean }) {
  return (
    <Spot
      key="acts"
      icon={Send}
      label="Commands"
      text={flights.length > 1 ? flights.length + ' in flight' : undefined}
      wide={wide}
    >
      <Lines
        rows={flights.map(a => ({ key: a.key, text: a.act.cmd + ' ' + a.on, go: a.act.state === 'running' }))}
        icon={Package}
      />
    </Spot>
  )
}

const rowKey = (r: TalkRow) => [r.session, r.at, r.in, r.text].join('\0')

// The newest row, but an answered one stays ANSWER_HOLD_S after it first showed even when a newer call follows.
function useTalkRow(rows: TalkRow[]): TalkRow | undefined {
  const now = useNow(250)
  const [held, setHeld] = useState<{ row: TalkRow; since: number }>()
  const cur = rows[0]
  if (!cur) return undefined
  const free = !held || now - held.since >= ANSWER_HOLD_S * 1000
  const same = !!held && rowKey(held.row) === rowKey(cur)
  if (cur.answer && free && !same) setHeld({ row: cur, since: now })
  return held && !free && !same ? held.row : cur
}

function Envelope({ row }: { row: TalkRow }) {
  const calm = useReducedMotion()
  const [from, to] = row.in ? ['100%', '0%'] : ['0%', '100%']
  return (
    <span className="relative h-4 min-w-12">
      <span className="absolute inset-x-1 top-1/2 border-t border-dashed border-line" />
      <motion.span
        key={rowKey(row)}
        className="absolute top-0 -ml-2 text-work"
        initial={{ left: from }}
        animate={calm ? { left: to } : { left: [from, to] }}
        transition={calm ? { duration: 0 } : { duration: 1.4, repeat: 2, repeatDelay: 0.4, ease: 'easeInOut' }}
      >
        <Mail className="size-4" />
      </motion.span>
    </span>
  )
}

function wordOf(r: TalkRow) {
  if (r.in) return 'says'
  if (r.denied) return 'denied'
  return r.answer ? 'answered' : 'asks'
}

// The state of the newest row.
export function talkChip(rows: TalkRow[]): SpotChip | undefined {
  const r = rows.at(0)
  return r && { text: wordOf(r), tone: r.denied ? 'fail' : undefined }
}

// A session's exchange with patrol: the command, an envelope on its way, then the answer, a refusal in the fail tone;
// a message to the session shows its sender and text. `who` names the session of the row shown and draws its face.
export function TalkSpot({
  rows,
  label = 'Talk',
  icon = MessagesSquare,
  head,
  who,
  end,
  wide,
}: {
  rows: TalkRow[]
  label?: string
  icon?: LucideIcon
  head?: string
  who?: (r: TalkRow) => { head: string; face: ReactNode }
  end?: ReactNode
  wide?: boolean
}) {
  const r = useTalkRow(rows)
  const flash = useReactionFlash('talk', e => rows.some(x => x.session === e.session))
  const room = useSpotRoom(OLDER_LINE)
  if (!r) return null
  const older = room ? rows.filter(x => rowKey(x) !== rowKey(r)).slice(0, Math.max(0, room - 2)) : []
  const w = who?.(r)
  const name = w?.head ?? head
  const word = wordOf(r)
  const first = r.in ? r.from || 'patrol' : (r.shell ? '› ' : '› patrol ') + r.text
  let line: ReactNode = <Envelope row={r} />
  if (r.in)
    line = (
      <>
        <Envelope row={r} />
        <span title={r.text} className="truncate text-meta text-fg">
          {r.text}
        </span>
      </>
    )
  else if (r.answer)
    line = (
      <span title={r.answer} className={clsx('truncate text-meta', r.denied ? 't-fail tone' : 'text-fg')}>
        {r.denied ? '✕ ' : '‹ '}
        {r.answer}
      </span>
    )
  const current = (
    <>
      {w?.face}
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span title={first} className="truncate font-mono text-time text-mute">
          {first}
        </span>
        {line}
      </span>
      {end}
    </>
  )
  return (
    <Spot icon={icon} label={label} text={name ? name + ' · ' + word : word} wide={wide} flash={flash}>
      {older.length ? (
        <span className="flex min-w-0 flex-1 flex-col gap-1 self-stretch">
          <span className="flex min-w-0 items-end gap-1.5">{current}</span>
          {older.map(o => (
            <OlderLine key={rowKey(o)} row={o} />
          ))}
        </span>
      ) : (
        current
      )}
    </Spot>
  )
}

const TALK_S = 180

// A session at work on an item: its critter, role and act line, then its recent talk with patrol.
// `talkOnly` stands above the session's calls: the talk alone, and only one holding a message.
export function DoerTalk({ s, line, talkOnly }: { s: SessionRow; line?: string; talkOnly?: boolean }) {
  const b = useLoadedBoard()
  const now = useNow(5000) / 1000
  const role = stepOf(s)?.role ?? ''
  const label = roleInfo(role)?.label || role
  const { kind, name } = sessionCritter(s)
  const talk = (b.talk ?? []).filter(r => r.session === s.name && now - r.at < TALK_S)
  if (talkOnly) return talk.some(r => r.in) ? <TalkSpot rows={talk} head={label || undefined} /> : null
  return (
    <div className="flex min-w-0 flex-col gap-2">
      <div className="flex min-w-0 items-center gap-2 text-12h">
        <Critter kind={kind} name={name} mood={s.busy ? 'busy' : 'idle'} size={24} />
        <span className="flex-none font-medium">{label}</span>
        <span className="min-w-0 break-words text-mute">{line ?? (s.busy ? 'at work' : 'waits')}</span>
      </div>
      {talk.length > 0 && <TalkSpot rows={talk} head={label || undefined} />}
    </div>
  )
}

function olderText(r: TalkRow) {
  if (r.in) return (r.from || 'patrol') + ': ' + r.text
  if (r.answer) return (r.denied ? '✕ ' : '‹ ') + r.answer
  return '› ' + r.text
}

// An earlier row of the talk, one line: the call, its answer or the message.
function OlderLine({ row }: { row: TalkRow }) {
  const text = olderText(row)
  return (
    <span
      title={[row.session, row.text, row.answer].filter(Boolean).join('\n')}
      className={clsx(
        'truncate text-meta leading-[16px]',
        row.denied ? 't-fail tone' : 'text-mute',
        !row.in && !row.answer && 'font-mono text-time',
      )}
    >
      {text}
    </span>
  )
}
