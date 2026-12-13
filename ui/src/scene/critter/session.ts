import type { CSSProperties } from 'react'

import { plannerAskOf } from '../../lib/board'
import { roleInfo } from '../../lib/registry'
import { memberOf } from '../../lib/roster'

import type { Board, SessionRow } from '../../lib/types'

// The key a session's critter comes from: a planner's task key, else the whole name.
export function sessionKey(kind: string, name: string): string {
  return kind === 'planner' ? name.split(':')[0] : name
}

// A subagent's critter: its registry role's, else a pipeline robot, a reviewer meerkat, an Explore fox or a kitten by model.
export function agentKind(a: { type: string; desc: string }): string {
  const role = roleInfo(a.type)
  if (role) return role.critter
  if (a.type === 'pipeline') return 'pipeline'
  if (a.type === 'editor') return 'editor'
  if (/\breview/i.test(a.type + ' ' + a.desc)) return 'reviewer'
  if (a.type === 'Explore') return 'scout'
  return 'kitten'
}

const STEP = /^item:(\d+):([\w-]+):\d+$/

// A steward step session's issue and registry role, from its name.
export function stepOf(s: { kind: string; name: string }) {
  const m = s.kind === 'step' ? STEP.exec(s.name) : null
  return m ? { item: m[1], role: m[2] } : undefined
}

const ASK = /^(?:ask|area):([\w-]+):\d+$/

// An expert call's or area run's agent, from its session name `ask:AGENT:N` or `area:AGENT:N`.
export const askOf = (s: { kind: string; name: string }) => (s.kind === 'step' ? ASK.exec(s.name)?.[1] : undefined)

// A review item's reviewer: one cat or dog in the review hat across every round.
export const reviewCritter = (id: string | number) => ({ kind: 'review', name: 'item:' + id })

// A session draws as its kind, a steward step or an expert call as its role's critter by model.
export function sessionCritter(s: { kind: string; name: string; model?: string; item?: string }) {
  const ask = askOf(s)
  if (ask) {
    const role = roleInfo(ask)
    if (role) return { kind: role.critter, name: s.model || ask }
    const m = memberOf(ask)
    return m ? { kind: m.kind, name: m.name ?? ask } : { kind: 'kitten', name: s.model || ask }
  }
  const st = stepOf(s)
  if (st?.role === 'reviewer' && s.item === 'review') return reviewCritter(st.item)
  return st
    ? { kind: roleInfo(st.role)?.critter ?? 'kitten', name: s.model || st.role }
    : { kind: s.kind, name: s.name }
}

export type Mood = 'busy' | 'idle' | 'asks' | 'waits' | 'winding'

// `rest` is the calm, still, eyes-open pose of a portrait; the broken look comes only with tone `fail`. `stale` is patrol's robot waiting on old data.
export type Pose = Mood | 'rest' | 'stale'

// An idle the planner whose task waits for the user asks rather than sleeps.
export function moodOf(s: SessionRow, b: Board | null): Mood {
  if (s.wind) return 'winding'
  if (s.busy) return 'busy'
  return s.kind === 'planner' && s.task && plannerAskOf(b, s.task) ? 'asks' : 'idle'
}

// The side of a member's square head beside every message, and the width of its slot.
export const HEAD_SIZE = 26
export const HEAD_WIDTH = 32
export const HEAD_SLOT: CSSProperties = { width: HEAD_WIDTH, minHeight: HEAD_SIZE }

// patrol's robot and a shell at idle or rest read as switched off; beside a message they stand in the awake pose.
export function messageMood(kind: string, mood: Pose): Pose {
  const bot = kind === 'patrol' || kind === 'shell' || kind === 'robot'
  return bot && (mood === 'idle' || mood === 'rest') ? 'waits' : mood
}

// A head beside a message never sleeps or shows off: idle, rest and stale stand in the awake pose.
export function awakeHead(mood: Pose): Pose {
  return mood === 'idle' || mood === 'rest' || mood === 'stale' ? 'waits' : mood
}
