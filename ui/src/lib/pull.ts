import { useEffect, useEffectEvent, useState, type RefObject } from 'react'

import { fullPhone, reloadPage } from './entry'
import { reconnect } from './store'

export const PULL_PX = 80
const SLOP_PX = 8
// Where a finger drags something of its own: a text field, or a widget marked `data-drag`.
const OWN_DRAG = 'input, textarea, select, [contenteditable]:not([contenteditable="false"]), [data-drag]'

// True while the scroller and every box between it and `el` stand at their top.
function atTop(el: Element | null, scroller: Element): boolean {
  for (; el; el = el.parentElement) {
    if (el.scrollTop > 0) return false
    if (el === scroller) return true
  }
  return false
}

// A paired phone's pull down from the top: `progress` runs from 0 to 1, where the release reloads the page, or with
// `reload` false only reopens the stream.
export function usePullReload(scroller: RefObject<HTMLElement | null>, connected: boolean) {
  const [progress, setProgress] = useState(0)
  const reload = connected && navigator.onLine
  const release = useEffectEvent(() => {
    if (connected && navigator.onLine) reloadPage()
    else reconnect()
  })
  useEffect(() => {
    const root = scroller.current
    if (!root || !fullPhone()) return
    let from: { x: number; y: number; el: Element } | undefined
    let locked = false
    let pulled = 0
    const show = (n: number) => {
      pulled = n
      setProgress(n)
    }
    const drop = () => {
      from = undefined
      locked = false
      show(0)
    }
    const start = (e: TouchEvent) => {
      drop()
      const el = e.target
      if (e.touches.length !== 1 || !(el instanceof Element) || el.closest(OWN_DRAG) || !atTop(el, root)) return
      from = { x: e.touches[0].clientX, y: e.touches[0].clientY, el }
    }
    const move = (e: TouchEvent) => {
      if (!from) return
      if (e.touches.length !== 1) return drop()
      const dx = e.touches[0].clientX - from.x
      const dy = e.touches[0].clientY - from.y
      if (!locked) {
        if (Math.hypot(dx, dy) < SLOP_PX) return
        if (dy <= Math.abs(dx) * 2) return drop()
        locked = true
      }
      if (!atTop(from.el, root)) return drop()
      show(Math.min(1, Math.max(0, dy / PULL_PX)))
    }
    const end = () => {
      const full = pulled >= 1
      drop()
      if (full) release()
    }
    const passive = { passive: true }
    root.addEventListener('touchstart', start, passive)
    root.addEventListener('touchmove', move, passive)
    root.addEventListener('touchend', end)
    root.addEventListener('touchcancel', drop)
    return () => {
      root.removeEventListener('touchstart', start)
      root.removeEventListener('touchmove', move)
      root.removeEventListener('touchend', end)
      root.removeEventListener('touchcancel', drop)
    }
  }, [scroller])
  return { progress, reload }
}
