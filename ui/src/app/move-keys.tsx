import { type RefObject, useEffect } from 'react'

import { usePanel } from '../lib/panel'
import { Kbd } from '../ui/marks'
import { typingIn } from './hooks'

// A key cap on the highlighted row only.
export const cap = (key: string) => (
  <span aria-hidden data-cap={key} className="invisible inline-flex font-normal [[data-highlighted]_&]:visible">
    <Kbd>{key}</Kbd>
  </span>
)

const CAP_KEYS: Record<string, string> = { KeyA: 'a', KeyR: 'r', KeyL: 'l', KeyP: 'p', KeyS: 's' }

// In Bridge a letter on the menu row holding `box` presses the button or link in it with that cap; true there.
export function useCapKeys(box: RefObject<HTMLElement | null>): boolean {
  const keys = !usePanel()
  useEffect(() => {
    const row = box.current?.closest<HTMLElement>('[role=menuitem]')
    if (!keys || !row) return
    const press = (e: KeyboardEvent) => {
      const key = CAP_KEYS[e.code]
      if (e.metaKey || e.ctrlKey || e.altKey || !key || typingIn(document.activeElement)) return
      e.preventDefault()
      e.stopPropagation()
      const held = box.current?.querySelector(`[data-cap="${key}"]`)
      if (!e.repeat) held?.closest<HTMLElement>('button, a')?.click()
    }
    row.addEventListener('keydown', press)
    return () => row.removeEventListener('keydown', press)
  }, [box, keys])
  return keys
}
