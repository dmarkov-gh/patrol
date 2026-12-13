import { useEffect, useRef, useState, useSyncExternalStore } from 'react'

import { director, type Played } from './director'

import type { Event } from '../api/journal'

// Every event playing now, one per busy lane.
export const useActive = (): Played[] => useSyncExternalStore(f => director.watch(null, f), director.active)

// Runs `on` for every event as it starts to play.
export function usePlayed(on: (p: Played) => void) {
  const ref = useRef(on)
  useEffect(() => {
    ref.current = on
  })
  useEffect(() => director.subscribe(p => ref.current(p)), [])
}

// The newest played event `match` takes since mount, or one that began within its dwell before it; undefined before any.
export function useFlash(match: (e: Event) => boolean, off = false): Played | undefined {
  const [hit, setHit] = useState<Played | undefined>(() => (off ? undefined : director.recent(match)))
  usePlayed(p => {
    if (!off && match(p.event)) setHit(p)
  })
  return hit
}
