import { run } from '../lib/api'
import { goHash, href } from '../lib/route'
import { memberOf } from '../lib/roster'
import { agentKind, askOf, stepOf } from '../scene/critter'

import type { AgentRow, Board, RolloutRow, SessionRow, ShellRow } from '../lib/types'

// The rollout a `rollout:service:env:ref` session checks; the newest row when several match.
export function rolloutOf(s: SessionRow, rollouts: RolloutRow[]): RolloutRow | undefined {
  if (s.kind !== 'rollout') return undefined
  return rollouts
    .filter(r => `rollout:${r.service}:${r.env}:${r.ref}` === s.name)
    .reduce<RolloutRow | undefined>((best, r) => (!best || r.id > best.id ? r : best), undefined)
}

export function sessionPage(s: SessionRow, rollouts: RolloutRow[] = []): string | undefined {
  if (s.task) return href('task', s.task)
  const [kind, id] = s.name.split(':')
  if (kind === 'item' && id) {
    if (s.item === 'issue') return href('issues', 'issue', id)
    if (s.item === 'review') return href('reviews', id)
  }
  if (kind === 'area' && id) return href('team', id)
  if (kind === 'ask' && id && memberOf(id)) return href('team', id)
  const key = rolloutOf(s, rollouts)?.key
  return key ? href('task', key) : undefined
}

export function openSession(s: SessionRow, rollouts: RolloutRow[] = []) {
  if (!s.call) {
    void run('focus', { name: s.name })
    return
  }
  const page = sessionPage(s, rollouts)
  if (page) goHash(page)
}

export type Member = { a: AgentRow; sh?: undefined } | { sh: ShellRow; a?: undefined }

// Run placement: an agent belongs to the issue its desc starts with, else its parent's.
export function issueOf(a: AgentRow, byId: Map<string, AgentRow>): string {
  let cur: AgentRow | undefined = a
  for (let i = 0; i < 8 && cur; i++) {
    const id = /^#(\d+)\b/.exec(cur.desc)?.[1]
    if (id) return id
    cur = cur.parent ? byId.get(cur.parent) : undefined
  }
  return ''
}

// Crew order: per issue its pipeline, nested agents, other agents, then their shells; the rest after.
export function ownerOrder(s?: SessionRow): Member[] {
  const agents = s?.agents ?? []
  const shells = s?.shells ?? []
  const byId = new Map(agents.map(a => [a.id, a]))
  const issue = new Map(agents.map(a => [a.id, issueOf(a, byId)]))
  const of = (a: AgentRow) => issue.get(a.id) ?? ''
  const keys = [
    ...new Set([...agents.filter(a => agentKind(a) === 'pipeline').map(of), ...agents.map(of)].filter(Boolean)),
    '',
  ]
  const out: Member[] = []
  const seenS = new Set<string>()
  for (const k of keys) {
    const group = agents.filter(a => of(a) === k)
    const ordered = [
      ...group.filter(a => agentKind(a) === 'pipeline'),
      ...group.filter(a => agentKind(a) !== 'pipeline'),
    ]
    ordered.forEach(a => out.push({ a }))
    const own = new Set(ordered.map(a => a.id))
    for (const sh of shells)
      if (sh.agent && own.has(sh.agent) && !seenS.has(sh.id)) {
        seenS.add(sh.id)
        out.push({ sh })
      }
  }
  for (const sh of shells) if (!seenS.has(sh.id)) out.push({ sh })
  return out
}

export type CrewScope =
  | { kind: 'patrol' } // every running session, none of their agents and shells
  | { kind: 'steward' } // the issue steps and steward runs, their agents, shells and asks
  | { kind: 'task'; key: string } // the task's planner, steps, research chat and rollouts, their agents, shells and asks
  | { kind: 'tasks' } // every task's crew and the foreman runs
  | { kind: 'reviews' } // the review steps and inspector runs, their agents, shells and asks
  | { kind: 'review'; id: string } // one review's steps, their agents, shells and asks
  | { kind: 'part'; id: string } // one part's steps, their agents, shells and asks

export type Entry =
  | { key: string; type: 'session'; s: SessionRow }
  | { key: string; type: 'agent'; a: AgentRow; parent: SessionRow; issue: string }
  | { key: string; type: 'shell'; sh: ShellRow; parent: SessionRow; issue: string }

function below(s: SessionRow): Entry[] {
  const byId = new Map((s.agents ?? []).map(a => [a.id, a]))
  return ownerOrder(s).map((m): Entry => {
    if (m.a) return { key: m.a.id, type: 'agent', a: m.a, parent: s, issue: issueOf(m.a, byId) }
    const owner = m.sh.agent ? byId.get(m.sh.agent) : undefined
    return { key: m.sh.id, type: 'shell', sh: m.sh, parent: s, issue: owner ? issueOf(owner, byId) : '' }
  })
}

const own = (s: SessionRow): Entry => ({ key: s.name, type: 'session', s })

const STEP_FEATURES: Partial<Record<string, string>> = { issue: 'issues', part: 'tasks', review: 'reviews' }

// The feature that started a session; a chat no feature started has none.
function sessionFeature(s: SessionRow, board: Board | null): string | undefined {
  const expert = (agent: string) => board?.features?.find(f => f.expert === agent)?.name
  const agent = askOf(s)
  if (agent) {
    if (s.name.startsWith('area:')) return expert(agent)
    // The deputy's approver may be any expert.
    if (s.caller === 'deputy') return 'issues'
    const caller = board?.sessions?.find(c => c.name === s.caller)
    if (caller) return sessionFeature(caller, board)
    const area = /^area:([^:]+):/.exec(s.caller ?? '')?.[1]
    if (area) return expert(area)
    return expert(agent) ?? (s.caller ? undefined : 'issues')
  }
  switch (s.kind) {
    case 'step':
      return STEP_FEATURES[s.item ?? '']
    case 'planner':
      return 'tasks'
    case 'rollout':
      return 'rollouts'
    case 'chat': {
      if (s.name.startsWith('chat-review-')) return 'reviews'
      if (s.name.startsWith('chat-agent-')) return expert(s.name.slice('chat-agent-'.length))
      return s.task ? 'tasks' : undefined
    }
    default:
      return undefined
  }
}

// An agent or a shell has its session's feature.
export const featureOf = (e: Entry, board: Board | null) => sessionFeature(e.type === 'session' ? e.s : e.parent, board)

const isAsk = (s: SessionRow) => s.name.startsWith('ask:')
const named = (prefix: string) => (s: SessionRow) => s.name.startsWith(prefix)

// Each row with its agents and shells, then the asks its session called.
function withAsks(rows: SessionRow[], sessions: SessionRow[]): Entry[] {
  const asks = (s: SessionRow) => sessions.filter(a => isAsk(a) && a.caller === s.name)
  return rows.flatMap(s => [own(s), ...below(s), ...asks(s).flatMap(a => [own(a), ...below(a)])])
}

// The task a planner, step, running research chat or rollout session works for.
function taskOf(s: SessionRow, rollouts: RolloutRow[]): string | undefined {
  switch (s.kind) {
    case 'planner':
      return s.task
    case 'step':
      return isAsk(s) ? undefined : s.task
    case 'chat':
      return s.task && s.name === `chat-${s.task}` && s.state === 'running' ? s.task : undefined
    case 'rollout':
      return s.task || rolloutOf(s, rollouts)?.key
    default:
      return undefined
  }
}

const TASK_KINDS = ['planner', 'step', 'chat', 'rollout'] as const

function taskRows(sessions: SessionRow[], key: string, rollouts: RolloutRow[]): SessionRow[] {
  const mine = sessions.filter(s => taskOf(s, rollouts) === key)
  return TASK_KINDS.flatMap(k => mine.filter(s => s.kind === k))
}

// Who a crew shows for a scope, in order; an ask run follows the row that called it, where that row is shown.
export function crewEntries(sessions: SessionRow[], scope: CrewScope, rollouts: RolloutRow[] = []): Entry[] {
  const reviewStep = (s: SessionRow) => s.kind === 'step' && s.item === 'review'
  switch (scope.kind) {
    case 'patrol':
      return sessions
        .filter(s => s.state === 'running')
        .sort((x, y) => +!!(y.busy || y.wind) - +!!(x.busy || x.wind))
        .map(own)
    case 'steward':
      return withAsks(
        [
          ...sessions.filter(s => s.kind === 'step' && s.item === 'issue'),
          ...sessions.filter(named('area:steward:')),
          ...sessions.filter(s => (named('ask:steward:')(s) && !s.caller) || (isAsk(s) && s.caller === 'deputy')),
        ],
        sessions,
      )
    case 'task':
      return withAsks(taskRows(sessions, scope.key, rollouts), sessions)
    case 'tasks': {
      const keys = new Set<string>()
      for (const s of sessions) {
        const key = taskOf(s, rollouts)
        if (key) keys.add(key)
      }
      return withAsks(
        [...[...keys].flatMap(k => taskRows(sessions, k, rollouts)), ...sessions.filter(named('area:foreman:'))],
        sessions,
      )
    }
    case 'reviews':
      return withAsks([...sessions.filter(reviewStep), ...sessions.filter(named('area:inspector:'))], sessions)
    case 'review':
      return withAsks(
        sessions.filter(s => reviewStep(s) && stepOf(s)?.item === scope.id),
        sessions,
      )
    case 'part':
      return withAsks(
        sessions.filter(s => s.kind === 'step' && s.item === 'part' && stepOf(s)?.item === scope.id),
        sessions,
      )
  }
}
