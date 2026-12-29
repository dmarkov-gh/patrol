import { recordRowOf } from '../ui/desk-keys'
import { focusedBlock } from './blocks'
import { lit } from './key-echo'

import type { At } from './blocks'

const HERO_BLOCKS = new Set<string>(['hero', 'crew'])

export const detailOf = () => document.querySelector<HTMLElement>('[data-desk-detail]')

// Where in the record the find field was opened from.
export function newFindOrigin() {
  let pressed: Element | null = null
  let from: HTMLElement | undefined
  // A click focuses its button before it runs, so the focus is read at the press.
  const press = (e: Event) => (pressed = e.type === 'keydown' ? null : document.activeElement)
  return {
    watch: () => {
      addEventListener('pointerdown', press, true)
      addEventListener('keydown', press, true)
      return () => {
        removeEventListener('pointerdown', press, true)
        removeEventListener('keydown', press, true)
      }
    },
    take: () => {
      const at = pressed ?? document.activeElement
      from = at instanceof HTMLElement && detailOf()?.contains(at) ? at : undefined
    },
    giveBack: (gone: () => void) => {
      if (from?.isConnected) from.focus({ preventScroll: true })
      else if (from) gone()
    },
  }
}

// The drawn stops of a desk's list, in order: Health, its rows and each Show more.
export const listRows = () => [...document.querySelectorAll<HTMLElement>('[data-desk-row]')]

export const rowOf = (key: string) => listRows().find(r => r.dataset.deskRow === key)

export const MORE = 'more:'

export const HEALTH_STOP = 'health'

// A stop that is no row: picked, it leaves no row current.
export const offRows = (key: string) => key === HEALTH_STOP || key.startsWith(MORE)

export const markedPane = () => document.querySelector('[data-desk] [data-on]')

// Whether a frame or a block other than the marked pane has the keys.
export const elsewhere = (at?: At) => !!at && (HERO_BLOCKS.has(at.block) || at.framed || !!at.column)

export const flashPane = () => {
  if (!elsewhere(focusedBlock())) lit(markedPane())
}

export const rectOf = (key: string) => rowOf(key)?.getBoundingClientRect()

const TALL_ROW = 48

// What a menu of a record row stands beside: the part of the row in sight, only the top of a tall one.
export function rectIn(row: HTMLElement): DOMRect {
  const at = row.getBoundingClientRect()
  const view = row.closest('[data-desk-body]')?.getBoundingClientRect()
  const top = Math.max(at.top, view?.top ?? at.top)
  const bottom = Math.min(at.bottom, view?.bottom ?? at.bottom)
  const height = Math.max(0, bottom - top)
  return new DOMRect(at.left, top, at.width, height > innerHeight / 3 ? TALL_ROW : height)
}

export function focusIn(el: HTMLElement | undefined) {
  el?.focus({ preventScroll: true })
  el?.scrollIntoView?.({ block: 'nearest' })
}

// The record row that has the focus, itself or by a control of it.
export const focusedRow = () => recordRowOf(document.activeElement)

export const inOverlay = () => !!document.activeElement?.closest('[role="menu"], [role="dialog"]')

// The picked row's line, once drawn; never out of a menu or dialog that opened meanwhile. Returns its frame.
export function focusRow(key: string, reveal?: boolean): number {
  return requestAnimationFrame(() => {
    if (inOverlay()) return
    rowOf(key)?.focus({ preventScroll: true })
    if (reveal) revealRow(key)
  })
}

// Scrolls the list and the page to the row without focus, clear of the desk's footer, whose height depends on the
// width; `page` keeps the page still, or from moving up; `back` keeps a list whose place the history entry restored.
export function revealRow(key: string, page?: 'still' | 'down', back?: boolean) {
  const row = rowOf(key)
  const main = row?.closest('main')
  const top = main?.scrollTop ?? 0
  const kept = row?.closest<HTMLElement>('[data-kept]')
  // A walk or arrow step drops the mark: the next return scrolls to its row again.
  if (!back) kept?.removeAttribute('data-kept')
  const list = back ? kept : undefined
  const listTop = list?.scrollTop ?? 0
  row?.scrollIntoView?.({ block: 'nearest' })
  if (list) list.scrollTop = listTop
  if (main && (page === 'still' || (page === 'down' && main.scrollTop < top))) main.scrollTop = top
  const footer = row?.closest('[data-desk]')?.querySelector('footer')
  if (row && main && footer && page !== 'still') {
    const view = list?.getBoundingClientRect()
    const hidden = !!view?.height && row.getBoundingClientRect().top >= view.bottom
    const under = row.getBoundingClientRect().bottom - footer.getBoundingClientRect().top
    if (under > 0 && !hidden) main.scrollTop += Math.ceil(under)
  }
  return row
}
