import { createContext, useContext, useEffect, useMemo, useRef, useState } from 'react'

import { beaconWide, isDry, reportWide } from '../lib/api'
import { openWide, replaceRoute } from '../lib/route'

import type { Board } from '../lib/types'

const REPORT_MS = 15_000

export type Pair = { paired: boolean; wideRoute: string }

export const PairContext = createContext<Pair>({ paired: false, wideRoute: '' })
export const usePair = () => useContext(PairContext)

export const routePath = (route: string[]) => route.map(encodeURIComponent).join('/')

export const isWideTab = () => new URLSearchParams(location.search).has('wide')

// A `?wide` tab tells patrol which route it shows; only pagehide clears it.
export function useWideReport(route: string[], panel: boolean, ready: boolean) {
  const [id] = useState(() => crypto.randomUUID().replace(/-/g, '').slice(0, 16))
  const path = routePath(route)
  const active = !panel && isWideTab() && ready
  useEffect(() => {
    if (!active) return
    const send = () => void reportWide(id, path)
    const onVisible = () => document.visibilityState === 'visible' && send()
    const clear = () => beaconWide(id, '')
    send()
    const t = setInterval(send, REPORT_MS)
    document.addEventListener('visibilitychange', onVisible)
    const onShow = (e: PageTransitionEvent) => e.persisted && send()
    addEventListener('pagehide', clear)
    addEventListener('pageshow', onShow)
    return () => {
      removeEventListener('pageshow', onShow)
      clearInterval(t)
      document.removeEventListener('visibilitychange', onVisible)
      removeEventListener('pagehide', clear)
    }
  }, [active, id, path])
}

// The panel is paired while wide mode is on: it stays on the main pages and items open in the wide tabs; a planner's task
// page stays in it, the wide tab showing that task's views.
export function useWidePair(b: Board | null, panel: boolean): Pair {
  const paired = panel && !!b?.wide_mode
  const wideRoute = paired ? (b?.wide?.route ?? '') : ''
  return useMemo(() => ({ paired, wideRoute }), [paired, wideRoute])
}

const MAIN_OF: Record<string, string> = { task: 'tasks', session: 'tasks' }

// The main page an item route belongs to.
const mainOf = (route: string[]) => MAIN_OF[route[0]] ?? route[0]

const withAnchor = (route: string[], anchor?: string) =>
  anchor ? [...route.slice(0, -1), route[route.length - 1] + '#' + anchor] : route

// Opens the wide tab on `route`, scrolled to `anchor`.
export const openWideAt = (route: string[], anchor?: string) => openWide(...withAnchor(route, anchor))

export const plainClick = (e: {
  button: number
  metaKey: boolean
  ctrlKey: boolean
  shiftKey: boolean
  altKey: boolean
}) => e.button === 0 && !e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey

// The parts of an item hash, which opens wide; null for a main page, which the panel shows.
const wideParts = (hash: string) => {
  if (!hash.startsWith('#/')) return null
  const [path = '', ...rest] = hash.slice(2).split('#')
  try {
    const parts = path.split('/').map(decodeURIComponent)
    return parts.length > 1 ? withAnchor(parts, rest.join('#')) : null
  } catch {
    return null
  }
}

// Paired, an item hash opens in the wide tab; else the panel navigates.
export function goHash(to: string, paired: boolean) {
  if (isDry()) return
  const parts = paired ? wideParts(to) : null
  if (parts) openWide(...parts)
  else location.hash = to
}

// Paired, a tap on an item link opens the wide tab without the panel visiting the item.
export function useWideClicks(paired: boolean) {
  useEffect(() => {
    if (!paired) return
    const onClick = (e: MouseEvent) => {
      if (e.defaultPrevented || !plainClick(e) || !(e.target instanceof Element)) return
      const a = e.target.closest('a')
      if (!a || a.hasAttribute('target') || a.hasAttribute('download')) return
      const parts = wideParts(a.getAttribute('href') ?? '')
      if (!parts) return
      e.preventDefault()
      openWide(...parts)
    }
    document.addEventListener('click', onClick, true)
    return () => document.removeEventListener('click', onClick, true)
  }, [paired])
}

// Whether the panel follows a focus change to `focus`: always unpaired; paired, only to a task's planner.
export const followsFocus = (paired: boolean, focus?: string) => !paired || (focus ?? '').startsWith('task/')

const shows = (wideRoute: string, path: string) => wideRoute === path || wideRoute.startsWith(path + '/')

// Paired, an item the panel gets opens wide and the panel returns to its main page, except a task, which stays in the
// panel; a new main page moves the wide tab.
export function useWideSync({ paired, wideRoute }: Pair, route: string[], anchor: string) {
  const path = routePath(route)
  const synced = useRef<string | null>(null)
  useEffect(() => {
    if (!paired) {
      synced.current = null
      return
    }
    if (route[0] === 'task' && route.length > 1) {
      if (!shows(wideRoute, path)) openWide(...withAnchor(route, anchor))
      synced.current = 'tasks'
      return
    }
    if (route.length > 1) {
      const main = mainOf(route)
      openWide(...withAnchor(route, anchor))
      synced.current = main
      replaceRoute(main)
      return
    }
    if (synced.current !== null && synced.current !== path) openWide(...route)
    synced.current = path
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [paired, path, anchor])
}
