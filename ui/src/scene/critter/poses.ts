import { createContext } from 'react'

import type { Pose } from './session'
import type { Tone } from '../../lib/types'

export const BODIES = ['sit', 'work', 'cheer', 'slump', 'point', 'sleep'] as const
export const HEADS = ['look', 'shut', 'happy', 'worried', 'fail', 'asks'] as const
export type BodyId = (typeof BODIES)[number]
export type HeadId = (typeof HEADS)[number]
export type PoseIds = { body: BodyId; head: HeadId }

// The hero tone a live critter poses by; undefined outside a live critter.
export const PoseTone = createContext<Tone | undefined>(undefined)

const at = (body: BodyId, head: HeadId): PoseIds => ({ body, head })

const TONES: Partial<Record<Tone, PoseIds>> = {
  work: at('work', 'look'),
  done: at('cheer', 'happy'),
  you: at('point', 'asks'),
  fail: at('slump', 'fail'),
  idle: at('sleep', 'shut'),
}

const MOODS: Record<Pose, PoseIds> = {
  busy: at('work', 'look'),
  idle: at('sleep', 'shut'),
  asks: at('point', 'asks'),
  waits: at('sit', 'look'),
  winding: at('sleep', 'look'),
  rest: at('sit', 'look'),
  stale: at('sit', 'worried'),
}

// The tone a mood stands for; rest is the still portrait, so it and the moods with no tone give none.
export function toneOfMood(mood: Pose): Tone | undefined {
  if (mood === 'busy') return 'work'
  if (mood === 'asks') return 'you'
  if (mood === 'idle') return 'idle'
  return undefined
}

// The hero tone's pose inside a live critter, else a 'mood' rig's mood pose; a 'tone' rig has none outside one.
export function poseOf(mood: Pose, tone?: Tone, by: 'mood' | 'tone' = 'mood'): PoseIds | undefined {
  const toned = tone && TONES[tone]
  if (toned) return toned
  if (by === 'tone') return tone ? at('sit', 'look') : undefined
  return MOODS[mood]
}
