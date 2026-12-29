import type { ReactNode } from 'react'

import { useState, useSyncExternalStore } from 'react'

import { shotsIn } from '../ui/shots'
import { Viewer } from '../ui/viewer'
import { detailOf } from './desk-list'

// A feed loads without a render of the desk.
const watchRecord = (changed: () => void) => {
  const box = detailOf()
  const watch = new MutationObserver(changed)
  if (box) watch.observe(box, { childList: true, subtree: true })
  return () => watch.disconnect()
}

const hasShots = () => {
  const box = detailOf()
  return !!box && shotsIn(box).length > 0
}

type Shown = { shots: ReturnType<typeof shotsIn>; n: number; asks: boolean }

type Args = {
  on: boolean
  answersAt: (el: HTMLElement) => (() => void) | undefined // opens the answers of the picture's question
  onNone: () => void
}

// The viewer over the pictures of the picked record, opened in place.
export function useDeskPictures({ on, answersAt, onNone }: Args): {
  pictured: boolean
  open: (row?: HTMLElement) => void
  viewer: ReactNode
} {
  const drawn = useSyncExternalStore(watchRecord, hasShots)
  const pictured = on && drawn
  const [shown, setShown] = useState<Shown>()
  // Read at a press: a question answers no call during a render.
  const show = (shots: Shown['shots'], n: number) => setShown({ shots, n, asks: !!answersAt(shots[n - 1].el) })
  const open = (row?: HTMLElement) => {
    const box = detailOf()
    const shots = box ? shotsIn(box) : []
    if (!shots.length) return onNone()
    const at = shots.findIndex(s => row?.contains(s.el))
    show(shots, Math.max(0, at) + 1)
  }
  const close = () => setShown(undefined)
  const answer = () => {
    const el = shown?.shots[shown.n - 1].el
    const answers = el?.isConnected ? answersAt(el) : undefined
    if (!answers) return
    close()
    answers()
  }
  const viewer = shown && (
    <Viewer
      items={shown.shots.map(s => s.file)}
      n={shown.n}
      onStep={n => show(shown.shots, n)}
      onClose={close}
      onEnter={shown.asks ? answer : undefined}
    />
  )
  return { pictured, open, viewer }
}
