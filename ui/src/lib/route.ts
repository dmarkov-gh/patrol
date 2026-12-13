import { createContext, useContext, useEffect, useSyncExternalStore } from 'react'

import { isDry, reportPage, run } from './api'
import { routeOf, splitHash } from './hash'

export { streamRoutes } from './hash'

// Routes live in the fragment, which the sidebar's links set: #/task/KEY, #/issues, #/tasks…
const subscribe = (l: () => void) => {
  addEventListener('hashchange', l)
  return () => removeEventListener('hashchange', l)
}

// Drops the anchor from the URL without a hashchange, so nothing re-renders.
export function dropAnchor(anchor: string) {
  const [route, now] = splitHash(location.hash)
  if (now === anchor) history.replaceState(history.state, '', location.pathname + location.search + '#' + route)
}

export function useRoute(): string[] {
  return routeOf(useSyncExternalStore(subscribe, () => location.hash))
}

// `#/tasks#mr-7`: the part after the second `#` names an element of the page.
export const useAnchor = () => useSyncExternalStore(subscribe, () => splitHash(location.hash)[1])

export const go = (...parts: string[]) => {
  if (isDry()) return
  location.hash = '/' + parts.map(encodeURIComponent).join('/')
}

// Swaps the route without a history entry, so Back skips it.
export const replaceRoute = (...parts: string[]) =>
  location.replace(location.pathname + location.search + '#/' + parts.map(encodeURIComponent).join('/'))

export const href = (...parts: string[]) => '#/' + parts.map(encodeURIComponent).join('/')

const searchListeners = new Set<() => void>()
const onSearch = (l: () => void) => (searchListeners.add(l), () => searchListeners.delete(l))

// Sets or (null) drops query keys without a reload; a bare flag such as `?wide` stays bare, the hash stays.
export function setSearch(changes: Record<string, string | null>) {
  const q = new URLSearchParams(location.search)
  for (const [k, v] of Object.entries(changes)) {
    if (v === null) q.delete(k)
    else q.set(k, v)
  }
  history.replaceState(
    history.state,
    '',
    location.pathname + (q.size ? '?' + q.toString().replace(/=(&|$)/g, '$1') : '') + location.hash,
  )
  searchListeners.forEach(l => l())
}

export const useSearch = () => useSyncExternalStore(onSearch, () => location.search)

// Set, it stands in for `?wide`: the UI kit draws a column as a panel (true) or as a wide tab (false).
export const PanelContext = createContext<boolean | undefined>(undefined)

// Outside a `?wide` tab the page is a panel, as in the Dock: reading views open as a wide tab through patrol, which
// marks that tab `?wide`; the window's width does not count.
export const usePanel = () => useContext(PanelContext) ?? !new URLSearchParams(location.search).has('wide')

const onResize = (l: () => void) => (addEventListener('resize', l), () => removeEventListener('resize', l))

export const NARROW_AT = 430
export const WIDE_MIN = 768
export const useWindowWidth = () => useSyncExternalStore(onResize, () => innerWidth)

// The window width and the minimum it fell below (the panel's NARROW_AT, a wide tab's WIDE_MIN); undefined at or above it.
export function useNarrow() {
  const width = useWindowWidth()
  const target = usePanel() ? NARROW_AT : WIDE_MIN
  return width < target ? { width, target } : undefined
}

export const useWidth = () => {
  const w = useWindowWidth()
  return usePanel() ? Math.min(w, NARROW_AT) : w
}

export const openWide = (...parts: string[]) => void run('wide', { route: parts.map(encodeURIComponent).join('/') })

// The UI kit opens as its own cmux tab, outside wide mode and unpaired with the sidebar.
export const openKit = (...parts: string[]) => void run('kit', { route: parts.map(encodeURIComponent).join('/') })

// The Dock instance (`send`) tells patrol its route, which lights the sidebar's row; empty is the tasks page.
// `token` is empty until the board loads; a new one (patrol restarted) sends again.
export function usePageReport(route: string[], send: boolean, token: string) {
  const path = (route.length ? route : ['tasks']).map(encodeURIComponent).join('/')
  useEffect(() => {
    if (send && token) void reportPage(path)
  }, [send, token, path])
}
