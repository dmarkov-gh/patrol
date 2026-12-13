import { createElement, useEffect, useRef } from 'react'
import { toast } from 'sonner'

import { sentByMe, useBoard } from '../../sdk'
import { OutcomeToast, outcomeTarget } from './outcome-toast'

import type { ItemView, Outcome } from '../../sdk'

// Sent again under its id to open or cut the error: sonner re-measures a toast only when its title changes.
function show(o: Outcome, cards: ItemView[], open: boolean) {
  const body = createElement(OutcomeToast, {
    outcome: o,
    target: outcomeTarget(o, cards),
    open,
    onToggle: () => show(o, cards, !open),
  })
  toast.error(body, {
    id: o.id,
    duration: open ? Infinity : undefined,
    classNames: { content: 'min-w-0 flex-1', title: 'w-full min-w-0' },
  })
}

// Toasts each failed page command this tab sent, once per command id.
export function useOutcomes() {
  const board = useBoard()
  const outcomes = board?.outcomes
  const leaders = board?.leaders
  const shown = useRef(new Set<string>())
  useEffect(() => {
    for (const o of outcomes ?? []) {
      if (o.ok || shown.current.has(o.id) || !sentByMe(o.id)) continue
      shown.current.add(o.id)
      const cards = leaders?.flatMap(l => l.cards) ?? []
      show(o, cards, false)
    }
  }, [outcomes, leaders])
}
