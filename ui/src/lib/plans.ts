import {
  PlanWaitCheck,
  PlanWaitUnfiled,
  PlanWaitUser,
  type Plan,
  type PlanEntry,
  type PlanWait,
  type PlanWaitKind,
} from '../api/web'
import { getPlans } from './api'
import { usePoll } from './poll'
import { href } from './route'

export type { Plan, PlanEntry }

const POLL_MS = 10_000

// Every agent's plans, null until the first answer; the open ones first, the longest without progress on top.
export function usePlans(): { plans: Plan[] | null; err: string } {
  const { data, err } = usePoll('', (_k, signal) => getPlans(signal), POLL_MS)
  return { plans: data, err }
}

export const plansOf = (plans: Plan[], agent: string) => plans.filter(p => p.agent === agent)

export const planKey = (p: Pick<Plan, 'agent' | 'slug'>) => p.agent + '/' + p.slug

export const planFile = (slug: string) => `plans/${slug}.md`

export const planGroups = (plans: Plan[]) => ({
  open: plans.filter(p => p.state === 'open'),
  postponed: plans.filter(p => p.state === 'postponed'),
  closed: plans.filter(p => p.state === 'closed'),
})

const waitsUser = (e: PlanEntry) => e.wait?.kind === PlanWaitUser

// How many open plans there are and how many of them wait for the user.
export function planCounts(plans: Plan[]) {
  const { open } = planGroups(plans)
  return { open: open.length, yours: open.filter(p => p.items.some(waitsUser)).length }
}

// The item a plan stands at: the first that waits for the user, else the first not closed.
export const standsAt = (p: Plan): PlanEntry | undefined => p.items.find(waitsUser) ?? p.items.find(e => !e.done)

// The closed items the plan starts with, and the rest.
export function splitItems(items: PlanEntry[]): { earlier: PlanEntry[]; rest: PlanEntry[] } {
  const at = items.findIndex(e => !e.done)
  const n = at < 0 ? 0 : at
  return n < 2 ? { earlier: [], rest: items } : { earlier: items.slice(0, n), rest: items.slice(n) }
}

export const issueHref = (id: number) => href('issues', 'issue', String(id))

// Where an item leads: the ask that waits for the user, else its issue; none for an item not filed.
export function itemHref(e: PlanEntry): string | undefined {
  if (!e.issue) return undefined
  return issueHref(e.issue) + (e.wait?.ask ? '#steward-move' : '')
}

// `note` is what the words leave out; `yours` says the user's answer or action is waited for.
export type WaitText = { kind: PlanWaitKind; text: string; note?: string; yours: boolean; due?: number }

export function waitText(w: PlanWait): WaitText {
  const { kind, text = '' } = w
  if (kind === PlanWaitUser)
    return { kind, text: w.ask ? 'waits for your answer' : 'waits for you', note: text, yours: true }
  if (kind === PlanWaitUnfiled) return { kind, text: 'not filed yet', note: text, yours: false }
  if (kind === PlanWaitCheck) return { kind, text, due: w.due || undefined, note: w.agent, yours: false }
  return { kind, text, yours: false }
}
