import {
  allTasks,
  askAction,
  isUserMessage,
  moveOf,
  openAsk,
  partLabel,
  plainLine,
  plannerAskOf,
  resumable,
  rolloutChoosing,
  waitingMoves,
  waitsForYou,
} from '../../sdk'
import { everyTask, inWorkRows, ledEpicRows } from './tasks'

import type { Board, ItemView, Move, MRRow, PlannerAsk, TaskCard, TaskRow } from '../../sdk'

// A task on the foreman's board with the In progress row it shares, its planner's question and its parts' questions.
export type ShipTask = TaskCard & {
  row?: TaskRow
  ask?: PlannerAsk
  partMoves?: Move[]
  prod?: boolean
  mrs?: MRRow[]
}

type AskItem = {
  key: string
  refText: string
  text: string
  to: string[]
  verb: string
  planner?: boolean
  ask?: PlannerAsk
}

const cap = (s: string) => s[0].toUpperCase() + s.slice(1)

const partQuestion = (t: ShipTask, p: ItemView) => t.partMoves?.find(m => m.item === p.id)

export const partAsks = (t: ShipTask) => t.parts.filter(p => waitsForYou(p) || !!partQuestion(t, p))

// What the part's open question offers: ship or post, else a plain answer.
function partAction(p: ItemView, q?: Move) {
  if (!q || resumable(p)) return askAction(p)
  if (q.options?.some(o => o.action === 'ship')) return 'ship'
  return q.options?.some(o => o.action === 'post') ? 'post' : ''
}

// A row without a board card has release while it rolls out, research while the planner runs, else no stage: not started.
function stageOf(r: TaskRow) {
  if (r.stage) return r.stage
  if (r.line === 'rollout') return 'release'
  return r.planner ? 'research' : ''
}

// The task with the planner's question and the open questions of its parts from the board's moves.
function withMoves(b: Board, t: TaskCard & { row?: TaskRow }): ShipTask {
  const ask = plannerAskOf(b, t.key)
  const partMoves = waitingMoves(b).filter(m => m.kind === 'question' && m.item_kind === 'part' && m.task === t.key)
  const prod = b.releases.some(r => r.key === t.key && r.prod === 'manual')
  return { ...t, asks: !!t.asks || !!t.row?.asks || !!ask, ask, partMoves, prod, mrs: b.mrs }
}

// A finished epic has no stage of its own: its release reads as a done task's.
export const finishedEpic = (r: TaskRow) => !!r.epic && !!r.can.release

export const NEXT_LINE = 'tick Next item'

// Open Next items of a done or Jira-closed task: the user's tick is due.
const nextDue = (r: TaskRow) => r.line === NEXT_LINE && !!r.you

// The tasks In progress lists, those of any Jira status with a tick due and the led epics that wait on the user, each
// with its board card when patrol sent one: the hero lanes, the board and the your-move rows all draw this one set.
export function shipTasks(b: Board): ShipTask[] {
  const cards = new Map((b.tasks ?? []).map(t => [t.key, t]))
  const inWork = inWorkRows(b)
  const rows = [
    ...inWork,
    ...everyTask(b).filter(r => nextDue(r) && !inWork.includes(r)),
    ...ledEpicRows(b).filter(r => r.epic?.design || r.asks || r.can.release || nextDue(r)),
  ]
  const keys = new Set(rows.map(r => r.key))
  return [
    ...rows.map(r => {
      const c = cards.get(r.key)
      const base: TaskCard = c ?? {
        key: r.key,
        summary: r.summary,
        stage: stageOf(r),
        planner: r.planner,
        design: r.epic?.design,
        parts: [],
      }
      const stage = finishedEpic(r) ? 'done' : base.stage
      return withMoves(b, { ...base, stage, row: r })
    }),
    ...(b.tasks ?? []).filter(t => !keys.has(t.key)).map(t => withMoves(b, t)),
  ]
}

// Whether the task waits for the user: the planner, a pending design, or a part's ask.
export const yourMove = (t: ShipTask) => !!t.asks || !!t.design || partAsks(t).length > 0

// Whether a done task still waits for the user's Release click: the row offers it.
export const releaseWaits = (t: ShipTask) => t.stage === 'done' && !!t.row?.can.release

// Whether a release of the task waits for the user's prod deploy; the release has its own your-move row.
export const prodWaits = (t: ShipTask) => !!t.prod

// The hero's your-move rows: a pending design, the planner's question, each part's ask, a done task's release. The nav badge counts these.
export function shipAsks(tasks: ShipTask[]): AskItem[] {
  return tasks
    .filter(t => t.stage !== 'done' || releaseWaits(t))
    .flatMap(t => {
      const move = t.row && moveOf(t.row)
      return [
        ...(releaseWaits(t)
          ? [
              {
                key: t.key + ':release',
                refText: t.key,
                text: 'Release · ' + t.summary,
                to: ['task', t.key],
                verb: 'Release',
              },
            ]
          : []),
        ...(t.design
          ? [
              {
                key: t.key + ':design',
                refText: t.key,
                text: 'Design · ' + t.summary,
                to: ['task', t.key],
                verb: 'Approve',
              },
            ]
          : []),
        ...(t.asks
          ? [
              {
                key: t.key + ':planner',
                refText: t.key,
                text: plainLine(t.ask?.question ?? '') || move?.why || t.summary,
                to: ['task', t.key],
                verb: 'Answer planner',
                planner: !!t.row?.planner,
                ask: t.ask,
              },
            ]
          : []),
        ...partAsks(t).map((p: ItemView) => {
          const q = partQuestion(t, p)
          const action = partAction(p, q)
          const asked = plainLine(q?.text ?? openAsk(p)?.question ?? '')
          return {
            key: t.key + ':' + p.id,
            refText: t.key,
            text: `${partLabel(p)} · ${asked || (resumable(p) ? p.waiting.ref : p.title)}`,
            to: ['task', t.key, 'part', String(p.id)],
            verb: action ? cap(action) : 'Answer',
          }
        }),
      ]
    })
}

// The tasks whose questions the tasks page draws: those that wait on the user, a rollout choosing its checks or a
// message to the user.
export function movingTasks(b: Board): ShipTask[] {
  const choosing = new Set(b.rollouts.filter(rolloutChoosing).map(r => r.key))
  const told = new Set((b.moves ?? []).filter(m => isUserMessage(m.kind)).map(m => m.task))
  return shipTasks(b).filter(
    t => yourMove(t) || releaseWaits(t) || prodWaits(t) || choosing.has(t.key) || told.has(t.key),
  )
}

// The menu's task rows: the hero's rows in its order, then the board tasks that wait without one.
export function taskMoves(b: Board): { asks: AskItem[]; rest: TaskRow[] } {
  const asks = shipAsks(shipTasks(b))
  const rest = allTasks(b).filter(t => t.you && !asks.some(a => a.refText === t.key))
  return { asks, rest }
}
