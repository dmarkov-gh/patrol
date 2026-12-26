import { EndClosed, KindCall, KindChat, KindDeep, KindMessage, ResAnswer, ResClean, ResFindings } from '../../api/area'
import { ExitLost } from '../../api/jobrun'
import { Critter, MemberHead } from '../../scene/critter'
import { useLoadedBoard } from '../../lib/store'

import type { Area, Run } from '../../api/area'
import type { Run as JobRun } from '../../api/jobrun'
import type { AreaCard, Tone } from '../../lib/types'

export const KIND_TEXT: Record<string, string> = {
  [KindCall]: 'job failed',
  [KindDeep]: 'interval',
  [KindMessage]: 'message',
  [KindChat]: 'chat',
}

const RESULT_TONE: Record<string, Tone> = {
  [ResClean]: 'done',
  [ResAnswer]: 'done',
  [EndClosed]: 'idle',
  [ResFindings]: 'claude',
}

// A run without an end is running; one that ended without a result says why (timeout, lost, no answer).
export function runView(r: Run): { text: string; tone: Tone } {
  if (!r.ended) return { text: 'running', tone: 'work' }
  const text = r.result || r.output.result || 'no result'
  return { text, tone: RESULT_TONE[text] ?? 'fail' }
}

export type JobState = 'running' | 'ok' | 'finding' | 'failed' | 'lost'

// A non-zero exit with stdout is a finding; without stdout it is a failure.
export function jobState(r: JobRun): JobState {
  if (!r.ended) return 'running'
  if (r.exit === ExitLost) return 'lost'
  if (r.exit === 0) return 'ok'
  return r.output?.trim() ? 'finding' : 'failed'
}

export const JOB_TONE: Record<JobState, Tone> = {
  running: 'work',
  ok: 'done',
  finding: 'claude',
  failed: 'fail',
  lost: 'fail',
}

export const openRun = (c: AreaCard) => c.runs?.find(r => !r.ended)

// Why a deep pass cannot be queued now.
export function deepReason(c: AreaCard): string | undefined {
  if (c.deep_due) return 'deep pass queued'
  if (openRun(c)?.kind === KindDeep) return 'deep pass running'
}

// The area an `area:AGENT` author names.
export function areaOf(who: string, cards?: AreaCard[]): AreaCard | undefined {
  return who.startsWith('area:') ? cards?.find(c => c.area.agent === who.slice(5)) : undefined
}

export function useAreaOf(who: string): AreaCard | undefined {
  return areaOf(who, useLoadedBoard().areas)
}

export function AreaCritter({
  area,
  busy,
  size,
  head = false,
  tone,
}: {
  area: Area
  busy: boolean
  size?: number
  head?: boolean
  tone?: Tone
}) {
  const mood = busy ? 'busy' : 'idle'
  if (head) return <MemberHead kind={area.critter.kind} name={area.critter.name} mood={mood} tone={tone} />
  return <Critter kind={area.critter.kind} name={area.critter.name} mood={mood} size={size} tone={tone} />
}
