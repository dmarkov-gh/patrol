import { createContext, useContext, useEffect, useState, useSyncExternalStore } from 'react'

import { fullPhone } from './entry'

// Set, it stands in for the layout's kind: the UI kit draws a column as Lookout (true) or as Bridge (false).
export const PanelContext = createContext<boolean | undefined>(undefined)

export type Layout = { kind: 'lookout' | 'bridge' }

export const BRIDGE_AT = 1280

const LOOKOUT: Layout = { kind: 'lookout' }
const BRIDGE: Layout = { kind: 'bridge' }

// The shell's measured layout; unset, the window's width stands in for it.
export const LayoutContext = createContext<Layout | undefined>(undefined)

// Lookout below 1280 and on a paired phone at any width; else Bridge.
export const layoutOf = (width: number, phone: boolean): Layout => (phone || width < BRIDGE_AT ? LOOKOUT : BRIDGE)

const onResize = (l: () => void) => (addEventListener('resize', l), () => removeEventListener('resize', l))

export const useWindowWidth = () => useSyncExternalStore(onResize, () => innerWidth)

const SHORT_BELOW = 800

// A window too low for an unfolded hero over a desk.
export const useShortWindow = () => useSyncExternalStore(onResize, () => innerHeight < SHORT_BELOW)

// The layout of `el`'s width, the window's until it is measured.
export function useMeasuredLayout(el: HTMLElement | null): Layout {
  const [width, setWidth] = useState(() => innerWidth)
  useEffect(() => {
    if (!el || typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver(([e]) => setWidth(Math.round(e.contentRect.width)))
    ro.observe(el)
    return () => ro.disconnect()
  }, [el])
  return layoutOf(width, fullPhone())
}

export function usePanel(): boolean {
  const panel = useContext(PanelContext)
  const measured = useContext(LayoutContext)
  const width = useWindowWidth()
  return panel ?? (measured ?? layoutOf(width, fullPhone())).kind === 'lookout'
}

// The keydown of a box with an ask's controls: kept inside in the panel and in a menu row, else the page's too.
export function useInsideKeys() {
  const panel = usePanel()
  return (e: { currentTarget: Element; stopPropagation: () => void }) => {
    if (panel || e.currentTarget.closest('[role="menu"]')) e.stopPropagation()
  }
}
