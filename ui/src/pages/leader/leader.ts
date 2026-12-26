import type { Critter } from '../../api/area'
import type { CommandArgs } from '../../api/manifest'
import type { AreaCard, Board, LeaderCard, Tone } from '../../lib/types'

export const STEWARD = 'steward'
export const FOREMAN = 'foreman'
export const INSPECTOR = 'inspector'

export const LEADERS = [STEWARD, FOREMAN, INSPECTOR]

// The intake command's args that flip a leader's intake from `on`; undefined for a role that is no leader.
const isLeader = (role: string): role is CommandArgs['intake']['leader'] =>
  role === STEWARD || role === FOREMAN || role === INSPECTOR

export const intakeFlip = (role: string, on: boolean): CommandArgs['intake'] | undefined =>
  isLeader(role) ? { leader: role, state: on ? 'off' : 'on' } : undefined

// Each leader's page, also its nav item id.
export const LEADER_PAGE: Record<string, string> = {
  [STEWARD]: 'issues',
  [FOREMAN]: 'tasks',
  [INSPECTOR]: 'reviews',
}

// Each leader page's Board anchor, the prefix of its groups and rows.
export const BOARD_ID: Record<'issues' | 'tasks' | 'reviews', string> = {
  issues: 'st-board',
  tasks: 'sh-board',
  reviews: 'sq-board',
}

const registryRole = (b: Board, role: string) => b.registry.roles.find(r => r.key === role)

// What a leader's intake takes.
export const INTAKE_NOUN: Record<string, string> = { [STEWARD]: 'issues', [FOREMAN]: 'tasks', [INSPECTOR]: 'reviews' }

export const leaderOf = (b: Board, role: string): LeaderCard | undefined => b.leaders?.find(l => l.role === role)

const leaderArea = (b: Board, role: string): AreaCard | undefined => b.areas?.find(a => a.area.agent === role)

export const runsOf = (b: Board, role: string): AreaCard['runs'] => leaderArea(b, role)?.runs

export const leaderCritter = (b: Board, role: string): Critter =>
  leaderArea(b, role)?.area.critter ?? { kind: registryRole(b, role)?.critter ?? role, name: role }

export const leaderName = (b: Board, role: string) =>
  leaderOf(b, role)?.name || leaderArea(b, role)?.area.name || registryRole(b, role)?.name || role

// A board without leader rows reads the steward's intake from its card.
export function intakeOn(b: Board, role: string): boolean {
  const l = leaderOf(b, role)
  if (l) return l.intake
  return role === STEWARD && !b.steward.held
}

// The leader as an agent card for its conversation: its own area's card, else one made from the leader row.
export function leaderCard(b: Board, role: string): AreaCard {
  const a = leaderArea(b, role)
  if (a) return a
  return {
    area: {
      agent: role,
      name: leaderName(b, role),
      title: '',
      critter: leaderCritter(b, role),
      topics: [],
      scope: '',
      paths: [],
      panels: [],
    },
  }
}

export type Word = { state: string; tone: Tone }

// A state word, never a verb: stopping, finishing, working, asks you, resting (intake off), idle.
// inHand counts the items with something running; `used` and `busy` also count held and frozen ones.
export function leaderWord(b: Board, l?: LeaderCard, inHand = 0): Word {
  if (b.state === 'stopping') return { state: 'stopping', tone: 'work' }
  const busy = !!l && (!!l.running || inHand > 0)
  if (busy && !l.intake) return { state: 'finishing', tone: 'work' }
  if (busy) return { state: 'working', tone: 'work' }
  if (l?.asking) return { state: 'asks you', tone: 'you' }
  if (l && !l.intake) return { state: 'resting', tone: 'idle' }
  return { state: 'idle', tone: 'idle' }
}

// The hero's meta: autostart for the foreman with intake on.
export function leaderMeta(l?: LeaderCard): string {
  return l?.role === FOREMAN && l.intake ? 'autostart' : ''
}
