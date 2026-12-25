import { askOf, stepOf } from '../scene/critter'
import { readBy } from '../features/prompts'
import { jobState, KIND_TEXT, openRun } from './areas/areas'
import { pastBudget } from '../features/store'

import type { Member } from '../api/roster'
import type { DeliveryRow, DiskClass, FeatureRow, InstructionRow, InstructionTarget } from '../api/web'
import type { AreaCard, SessionRow } from '../lib/types'

export type CrittersView = 'list' | 'gallery'

// The persistent key of the Critters view, on its page and on Patrol's desk alike.
export const CRITTERS_VIEW = 'critters:view'

// A running session of a member and what it does.
export type MemberRun = { session: SessionRow; text: string }

// A directory group by a member's first role, in the order the directory lists them.
export const ROLE_GROUPS: readonly (readonly [string, string])[] = [
  ['leader', 'Leaders'],
  ['planner', 'Planner'],
  ['area', 'Area agents'],
  ['step', 'Steps'],
  ['expert', 'Experts'],
  ['chat', 'Chats'],
]

export const OTHER_GROUP = 'other'

export function groupOf(m: Member): string {
  const first = m.roles?.[0]
  return ROLE_GROUPS.some(([role]) => role === first) && first ? first : OTHER_GROUP
}

function memberOfSession(s: SessionRow, cards: AreaCard[]): [string, string] | undefined {
  if (s.kind === 'planner') return ['planner', s.task ?? s.name]
  if (s.kind === 'chat' && s.name.startsWith('chat-agent-')) {
    const agent = s.name.slice('chat-agent-'.length)
    const card = cards.find(c => c.area.agent === agent)
    const run = card && openRun(card)
    return [agent, run ? (KIND_TEXT[run.kind] ?? run.kind) : 'chat']
  }
  if (s.kind === 'chat') return ['chat', s.task ?? 'chat']
  if (s.kind === 'rollout') return ['rollout', s.name.replace(/^rollout:/, '')]
  const ask = askOf(s)
  if (ask) {
    const open = s.name.startsWith('area:') ? cards.find(c => c.area.agent === ask) : undefined
    const run = open && openRun(open)
    return [ask, run ? (KIND_TEXT[run.kind] ?? run.kind) : 'answering']
  }
  const step = stepOf(s)
  return step ? [step.role, '#' + step.item] : undefined
}

// The running sessions of each member, by the name of the member's row.
export function runsByMember(sessions: SessionRow[], cards: AreaCard[]): Map<string, MemberRun[]> {
  const out = new Map<string, MemberRun[]>()
  for (const session of sessions) {
    if (session.state !== 'running') continue
    const of = memberOfSession(session, cards)
    if (!of) continue
    const [member, text] = of
    out.set(member, [...(out.get(member) ?? []), { session, text }])
  }
  return out
}

export function inboxCounts(rows: DeliveryRow[]): Map<string, number> {
  const out = new Map<string, number>()
  for (const d of rows) out.set(d.member, (out.get(d.member) ?? 0) + 1)
  return out
}

// What needs a look at a member: its failed or lost jobs, stuck deliveries and, for the expert of the feature holding the disk page, classes past budget.
export function garageCount(
  m: Member,
  card: AreaCard | undefined,
  deliveries: DeliveryRow[],
  disk: DiskClass[],
  features: FeatureRow[],
): number {
  const jobs = (card?.jobs ?? []).filter(r => ['failed', 'lost'].includes(jobState(r))).length
  const stuck = deliveries.filter(d => d.stuck && d.member === m.role).length
  const over = features.some(f => f.pages?.includes('disk') && f.expert === m.role) ? disk.filter(pastBudget).length : 0
  return jobs + stuck + over
}

const LIVE = ['on', 'off-asked']

// The instructions in force whose target the agent reads.
export function reaching(rows: InstructionRow[], targets: InstructionTarget[], agent: string): InstructionRow[] {
  return rows.filter(w => LIVE.includes(w.state) && readBy(targets, w, agent))
}
