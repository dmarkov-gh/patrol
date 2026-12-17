import { useCallback, useSyncExternalStore } from 'react'

import { usePanel } from './panel'

const LEGACY = 'patrol:fold:'

const open = new Map<string, boolean>()
const listeners = new Map<string, Set<() => void>>()

if (typeof localStorage !== 'undefined') {
  for (const key of Object.keys(localStorage)) if (key.startsWith(LEGACY)) localStorage.removeItem(key)
}

const notify = (id: string) => listeners.get(id)?.forEach(fn => fn())

export function setFold(id: string, value: boolean) {
  if (open.get(id) === value) return
  open.set(id, value)
  notify(id)
}

// Tests only: restores every fold's default.
export function resetFolds() {
  const ids = [...open.keys()]
  open.clear()
  ids.forEach(notify)
}

export function useFold(id: string, initial?: boolean): [boolean, (value: boolean) => void] {
  const panel = usePanel()
  const fallback = initial ?? !panel
  const subscribe = useCallback(
    (fn: () => void) => {
      let set = listeners.get(id)
      if (!set) listeners.set(id, (set = new Set()))
      set.add(fn)
      return () => {
        set.delete(fn)
      }
    },
    [id],
  )
  const value = useSyncExternalStore(
    subscribe,
    () => open.get(id) ?? fallback,
    () => fallback,
  )
  const set = useCallback((v: boolean) => setFold(id, v), [id])
  return [value, set]
}
