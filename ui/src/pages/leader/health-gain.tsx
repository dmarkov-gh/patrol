import { ExpectSamples, GainMet, GainMissed, GainScant, GainWorse, type Expected, type Gain } from '../../api/tracker'
import { usePageClock } from '../../lib/store'
import { Until } from '../../ui/marks'
import { FOREMAN, INSPECTOR, STEWARD } from './leader'

// What a figure counts, one word.
export function nounOf(role: string, name: string): string {
  if (name === 'failed-checks') return 'check'
  if (name === 'queue-growth') return 'change'
  if (role === FOREMAN) return 'part'
  return role === INSPECTOR ? 'review' : 'issue'
}

export const counted = (n: number, noun: string) => `${n} ${noun}${n === 1 ? '' : 's'}`

export const WORDS: Record<Gain, [word: string, look: string]> = {
  [GainWorse]: ['worse', 'tone t-fail'],
  [GainMissed]: ['not met', 'text-mute'],
  [GainMet]: ['met', 'tone t-done'],
  [GainScant]: ['too little data', 'text-faint'],
}

// The verdict on an expectation, else when patrol reads its figure.
export function GainWord({ e }: { e: Expected }) {
  const now = usePageClock()
  if (e.verdict) return <span className={WORDS[e.verdict][1]}>{WORDS[e.verdict][0]}</span>
  if (!e.due) return <span className="text-mute">after land</span>
  if (e.due <= now) return <span className="text-mute">due now</span>
  return (
    <span className="text-mute">
      in <Until epoch={e.due} />
    </span>
  )
}

// What the figure read, `` while its due has not come.
export function gotWords(e: Expected): string {
  const some = `${e.n ?? 0} of ${ExpectSamples}`
  if (e.verdict === GainScant) return some
  if (e.verdict) return `got ${e.value}`
  return e.extended ? `extended, ${some}` : ''
}

// How many issues or checks the reading is over, `` with too few or none yet.
export const overWords = (e: Expected) =>
  e.verdict && e.verdict !== GainScant ? `over ${counted(e.n ?? 0, nounOf(STEWARD, e.figure))}` : ''
