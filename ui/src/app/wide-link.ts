import { createContext, useContext, useEffect, useMemo, useRef, useState } from 'react'

import { beaconWide, isDry, reportWide } from '../lib/api'
import { go, openWide, replaceRoute } from '../lib/route'
import { isBlockView } from '../pages/patrol/feature-pages'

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
  // An empty report means the tab is gone, so the start page reports its name.
  const path = routePath(route) || 'tasks'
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

// The panel is paired while wide mode is on: a page picked in either tab opens in both, a block view in the wide one only.
export function useWidePair(b: Board | null, panel: boolean): Pair {
  const paired = panel && !!b?.wide_mode
  const wideRoute = paired ? (b?.wide?.route ?? '') : ''
  return useMemo(() => ({ paired, wideRoute }), [paired, wideRoute])
}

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

// The page a route path belongs to: a task's tabs are the task's page; '' for a block view.
function pageOf(path: string) {
  const [head, a, b] = path.split('/')
  if (head === 'patrol' && isBlockView(a)) return ''
  if (head === 'task' && a && b !== 'part' && b !== 'parts') return `task/${a}`
  return path
}

// Opens a block view's hash wide; false for any other hash.
function openBlock(hash: string) {
  if (!hash.startsWith('#/')) return false
  const [path = '', ...rest] = hash.slice(2).split('#')
  const parts = path.split('/')
  if (parts[0] !== 'patrol' || !isBlockView(parts[1])) return false
  openWideAt(parts, rest.join('#'))
  return true
}

// Paired, a block view's hash opens in the wide tab alone; else the panel navigates and useWideSync follows.
export function goHash(to: string, paired: boolean) {
  if (isDry()) return
  if (!paired || !openBlock(to)) location.hash = to
}

// Paired, a tap on a block view's link opens the wide tab without the panel visiting it.
export function useWideClicks(paired: boolean) {
  useEffect(() => {
    if (!paired) return
    const onClick = (e: MouseEvent) => {
      if (e.defaultPrevented || !plainClick(e) || !(e.target instanceof Element)) return
      const a = e.target.closest('a')
      if (!a || a.hasAttribute('target') || a.hasAttribute('download')) return
      if (openBlock(a.getAttribute('href') ?? '')) e.preventDefault()
    }
    document.addEventListener('click', onClick, true)
    return () => document.removeEventListener('click', onClick, true)
  }, [paired])
}

// Whether the panel follows a focus change to `focus`: always unpaired; paired, only to a task's planner.
export const followsFocus = (paired: boolean, focus?: string) => !paired || (focus ?? '').startsWith('task/')

// Paired, a page the panel reaches opens wide and a page the wide tab reaches moves the panel; a block view stays wide.
export function useWideSync({ paired, wideRoute }: Pair, route: string[], anchor: string) {
  const path = routePath(route) || 'tasks'
  const last = useRef<string | null>(null)
  // The pages this panel sent wide: their late reports must not move it back.
  const sent = useRef<{ path: string; at: number }[]>([])
  const seen = useRef('')
  useEffect(() => {
    if (!paired) {
      last.current = null
      sent.current = []
      seen.current = ''
      return
    }
    const first = last.current === null
    const moved = last.current !== path
    last.current = path
    const parts = route.length ? route : ['tasks']
    if (parts[0] === 'patrol' && isBlockView(parts[1])) {
      openWideAt(parts, anchor)
      last.current = 'patrol'
      replaceRoute('patrol')
      return
    }
    // When pairing starts the wide tab's page wins.
    if (first && (wideRoute || route.length < 2)) return
    if (!moved && !anchor) return
    const target = sent.current.at(-1)?.path ?? wideRoute
    if (!anchor && (target === path || pageOf(target) === path)) return
    openWideAt(parts, anchor)
    sent.current.push({ path, at: Date.now() })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [paired, path, anchor])
  useEffect(() => {
    const prev = seen.current
    if (!wideRoute || prev === wideRoute) return
    seen.current = wideRoute
    const page = pageOf(wideRoute)
    const live = sent.current.filter(s => Date.now() - s.at < REPORT_MS)
    const own = live.findIndex(s => pageOf(s.path) === page)
    if (own >= 0) {
      sent.current = live.slice(own + 1)
      return
    }
    sent.current = []
    if (!page || page === pageOf(prev) || page === pageOf(path)) return
    // Collapsing a block view picks no page.
    if (page === 'patrol' && !pageOf(prev) && prev) return
    go(...page.split('/').map(decodeURIComponent))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [wideRoute])
}
