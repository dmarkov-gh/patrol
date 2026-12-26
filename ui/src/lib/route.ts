import { useContext, useEffect, useSyncExternalStore } from 'react'

import { isDry, reportPage, run } from './api'
import { fullPhone } from './entry'
import { routeOf, splitHash } from './hash'
import { PanelContext, usePanel, useWindowWidth } from './panel'

export { streamRoutes } from './hash'
export {
  BRIDGE_AT,
  LayoutContext,
  layoutOf,
  PanelContext,
  useInsideKeys,
  useMeasuredLayout,
  usePanel,
  useShortWindow,
  useWindowWidth,
  type Layout,
} from './panel'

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

export function goHash(to: string) {
  if (isDry()) return
  location.hash = to
}

// Swaps the route without a history entry, so Back skips it.
export const replaceRoute = (...parts: string[]) =>
  location.replace(location.pathname + location.search + '#/' + parts.map(encodeURIComponent).join('/'))

export const href = (...parts: string[]) => '#/' + parts.map(encodeURIComponent).join('/')

const searchListeners = new Set<() => void>()
const onSearch = (l: () => void) => (searchListeners.add(l), () => searchListeners.delete(l))

// Sets or (null) drops query keys without a reload; a bare flag such as `?bridge` stays bare, the hash stays.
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

// The UI kit's sidebar column width.
export const NARROW_AT = 430

export const ROBOT_BELOW = 390

// The window width and the robot screen's target while the window is narrower; undefined on a full phone.
export function useNarrow(): { width: number; target: number } | undefined {
  const width = useWindowWidth()
  return width < ROBOT_BELOW && !fullPhone() ? { width, target: ROBOT_BELOW } : undefined
}

// Capped at NARROW_AT only under PanelContext true, as in the UI kit's 430 columns.
export const useWidth = () => {
  const w = useWindowWidth()
  return useContext(PanelContext) ? Math.min(w, NARROW_AT) : w
}

// The server's route shapes refuse a bare `*`, which encodeURIComponent leaves.
export const routePath = (route: string[]) => route.map(s => encodeURIComponent(s).replaceAll('*', '%2A')).join('/')

// The tab the switch to Bridge opens.
export const isBridgeTab = () => new URLSearchParams(location.search).has('bridge')

// Whether a diff or a file stays closed here: in Lookout, except a Bridge tab too narrow for Bridge.
export const useOpensWide = () => usePanel() && !isBridgeTab()

// Switches to Bridge on the route; the Bridge tab, and a full phone, which may not send `bridge`, go in place.
export const openWide = (...parts: string[]) =>
  fullPhone() || isBridgeTab() ? go(...parts) : void run('bridge', { route: routePath(parts) })

const withAnchor = (route: string[], anchor?: string) =>
  anchor ? [...route.slice(0, -1), route[route.length - 1] + '#' + anchor] : route

// Opens Bridge on `route`, scrolled to `anchor`.
export const openWideAt = (route: string[], anchor?: string) => openWide(...withAnchor(route, anchor))

// The UI kit opens as its own cmux tab, apart from the Bridge tab.
export const openKit = (...parts: string[]) => void run('kit', { route: routePath(parts) })

// The Dock or Bridge tab (`send`) tells patrol its route, which lights the sidebar's row; empty is the tasks page.
// `token` is empty until the board loads; a new one (patrol restarted) sends again. Only a visible tab sends, and again
// when it shows, so a hidden tab reloaded on a restart does not light its stale row.
export function usePageReport(route: string[], send: boolean, token: string) {
  const path = routePath(route.length ? route : ['tasks'])
  useEffect(() => {
    if (!send || !token) return
    const report = () => {
      if (document.visibilityState === 'visible') void reportPage(path)
    }
    report()
    document.addEventListener('visibilitychange', report)
    return () => document.removeEventListener('visibilitychange', report)
  }, [send, token, path])
}
