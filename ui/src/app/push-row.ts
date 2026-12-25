import { useEffect, useRef, useState } from 'react'

import { fullPhone, PUSH_ROW, rowOf } from '../lib/entry'
import { goHash } from '../lib/route'
import { moveGroups, moveStops, OPEN_MOVES } from './your-move'

import type { Board } from '../lib/types'

// Lands on the row a tapped notification names, posting nothing, and keeps a phone's app badge at what waits. `b` is the
// board once it holds what Your move draws.
export function usePushRow(b: Board | null) {
  const [row] = useState(() => Number(rowOf(location.search) || sessionStorage.getItem(PUSH_ROW)) || 0)
  const landed = useRef(false)

  useEffect(() => {
    sessionStorage.removeItem(PUSH_ROW)
    const url = new URL(location.href)
    if (!url.searchParams.has('row')) return
    url.searchParams.delete('row')
    history.replaceState(history.state, '', url)
  }, [])

  useEffect(() => {
    if (!row || !b || landed.current) return
    landed.current = true
    const to = moveStops(moveGroups(b)).find(e => e.rows?.includes(row))?.to
    if (to) goHash(to)
    else dispatchEvent(new Event(OPEN_MOVES))
  }, [row, b])

  const waiting =
    b && fullPhone() ? moveStops(moveGroups(b)).filter(e => !String(e.key).startsWith('message')).length : undefined
  useEffect(() => {
    if (waiting === undefined) return
    const set = waiting ? navigator.setAppBadge?.(waiting) : navigator.clearAppBadge?.()
    set?.catch(() => {})
  }, [waiting])
}
