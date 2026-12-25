import { useEffect } from 'react'

import { reportHere } from '../lib/api'
import { USER_MOVES } from './hooks'

export const BEAT_MS = 30_000

const MOVES = [...USER_MOVES, 'pointermove'] as const

// Tells patrol the user is on the page: only a move on a visible page beats, at most once per BEAT_MS.
export function usePresence(on: boolean) {
  useEffect(() => {
    if (!on) return
    let sent = -Infinity
    const beat = () => {
      if (document.visibilityState !== 'visible' || Date.now() - sent < BEAT_MS) return
      sent = Date.now()
      void reportHere()
    }
    for (const type of MOVES) addEventListener(type, beat, { capture: true, passive: true })
    return () => {
      for (const type of MOVES) removeEventListener(type, beat, true)
    }
  }, [on])
}
