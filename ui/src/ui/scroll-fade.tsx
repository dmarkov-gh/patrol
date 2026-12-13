import { useEffect, useRef, useState } from 'react'

import { noteUpdate } from '../lib/update-trail'

// Ref for a scroll area; each flag is true while content lies hidden past that edge.
export function useEdges() {
  const [el, ref] = useState<HTMLElement | null>(null)
  const [edges, setEdges] = useState({ top: false, bottom: false, left: false, right: false })
  const measured = useRef(edges)
  useEffect(() => {
    if (!el) return
    const check = () => {
      const next = {
        top: el.scrollTop > 1,
        bottom: el.scrollHeight - el.scrollTop - el.clientHeight > 1,
        left: el.scrollLeft > 1,
        right: el.scrollWidth - el.scrollLeft - el.clientWidth > 1,
      }
      const last = measured.current
      const changed =
        last.top !== next.top || last.bottom !== next.bottom || last.left !== next.left || last.right !== next.right
      if (changed) noteUpdate('useEdges')
      measured.current = next
      setEdges(p =>
        p.top === next.top && p.bottom === next.bottom && p.left === next.left && p.right === next.right ? p : next,
      )
    }
    check()
    el.addEventListener('scroll', check, { passive: true })
    const ro = new ResizeObserver(check)
    const watch = () => {
      ro.disconnect()
      ro.observe(el)
      for (const c of el.children) ro.observe(c)
      check()
    }
    watch()
    const mo = new MutationObserver(watch)
    mo.observe(el, { childList: true })
    return () => {
      el.removeEventListener('scroll', check)
      ro.disconnect()
      mo.disconnect()
    }
  }, [el])
  return { ref, ...edges }
}

// First child of the scroll area; it sticks to the top edge.
export const TopFade = ({ show }: { show: boolean }) =>
  show ? (
    <div
      aria-hidden
      className="pointer-events-none sticky top-0 -mb-8 h-8 bg-gradient-to-b from-panel to-transparent"
    />
  ) : null

// Last child of the scroll area; it sticks to the bottom edge.
export const BottomFade = ({ show }: { show: boolean }) =>
  show ? (
    <div
      aria-hidden
      className="pointer-events-none sticky bottom-0 -mt-8 h-8 bg-gradient-to-t from-panel to-transparent"
    />
  ) : null
