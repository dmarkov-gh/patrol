import { useEffect, useState } from 'react'

import { useActive, useFlash, usePlayed } from './use'

import type { Event } from '../api/journal'
import type { Played } from './director'

// What a played event does to the scene: a session's critter at work or at rest, or a flash on the element it concerns.
type Reaction = { mood: 'busy' | 'idle' } | { flash: 'fail' | 'accent'; on: 'talk' | 'repo' | 'review' }

const EXACT: Record<string, Reaction> = {
  'session.busy': { mood: 'busy' },
  'session.idle': { mood: 'idle' },
  say: { flash: 'accent', on: 'talk' },
  'call.denied': { flash: 'fail', on: 'talk' },
  'mr.changed': { flash: 'accent', on: 'repo' },
}

const PREFIX: [string, Reaction][] = [
  ['worktree.', { flash: 'accent', on: 'repo' }],
  ['review.', { flash: 'accent', on: 'review' }],
]

function reactionOf(kind: string): Reaction | undefined {
  return EXACT[kind] ?? PREFIX.find(([p]) => kind.startsWith(p))?.[1]
}

const HOLD_MS = 2500

type LiveMoods = Partial<Record<string, 'busy' | 'idle'>>

// Sessions whose critter the journal just saw start or stop; the board takes over HOLD_MS after the last event.
export function useLiveMoods(): LiveMoods {
  const [moods, setMoods] = useState<LiveMoods>({})
  usePlayed(({ event: e }) => {
    const r = reactionOf(e.kind)
    if (e.session && r && 'mood' in r) setMoods(m => ({ ...m, [e.session ?? '']: r.mood }))
  })
  const any = Object.keys(moods).length > 0
  useEffect(() => {
    if (!any) return
    const t = setTimeout(() => setMoods({}), HOLD_MS)
    return () => clearTimeout(t)
  }, [moods, any])
  return moods
}

// A live mood only swaps work for rest; asking and winding down stay.
export function moodWith<M extends string>(base: M, live?: 'busy' | 'idle'): M | 'busy' | 'idle' {
  return live && (base === 'busy' || base === 'idle') ? live : base
}

// The newest played event that flashes `on` and `match` takes, to key a one-shot flash.
export function useReactionFlash(on: 'talk' | 'repo' | 'review', match: (e: Event) => boolean) {
  const hit = useFlash(e => {
    const r = reactionOf(e.kind)
    return !!r && 'flash' in r && r.on === on && match(e)
  })
  return hit && { key: hit.event.seq, tone: flashTone(hit) }
}

function flashTone(p: Played): 'fail' | 'accent' {
  const r = reactionOf(p.event.kind)
  return r && 'flash' in r ? r.flash : 'accent'
}

// Whether an event `match` takes is playing now: a row tints for its dwell.
export function usePlayingMatch(on: 'repo' | 'review', match: (e: Event) => boolean): boolean {
  return useActive().some(p => {
    const r = reactionOf(p.event.kind)
    return !!r && 'flash' in r && r.on === on && match(p.event)
  })
}
