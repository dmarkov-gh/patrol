import { useLayoutEffect, type MouseEvent, type ReactNode } from 'react'

import { holdDry } from '../../lib/api'

// A kit demo that answers hover, tips and clicks like the real thing, but sends no command, reads no data and follows
// no link.
export function Dry({ children }: { children: ReactNode }) {
  useLayoutEffect(() => holdDry(), [])
  const stay = (e: MouseEvent) => {
    if (e.target instanceof Element && e.target.closest('a[href]')) e.preventDefault()
  }
  return (
    <div data-kit-dry className="contents" onClickCapture={stay}>
      {children}
    </div>
  )
}
