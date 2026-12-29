import { visible } from '../app/hooks'

import type { Attachment } from '../lib/types'

const shots = new WeakMap<Element, Attachment>()

// The ref of a thumbnail's control, which makes it one of the record's pictures.
export const markShot = (file: Attachment) => (el: HTMLElement | null) => {
  if (!el) return
  el.setAttribute('data-shot', '')
  shots.set(el, file)
}

// The drawn pictures of a box, in DOM order.
export const shotsIn = (box: ParentNode): { el: HTMLElement; file: Attachment }[] =>
  visible('[data-shot]', box).flatMap(el => {
    const file = shots.get(el)
    return file ? [{ el, file }] : []
  })
