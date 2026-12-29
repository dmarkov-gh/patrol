import { visible } from './hooks'

// The blocks of a desk's list column, the level between its frame and a row: the tabs, Health and each group pane.
export type ColumnKind = 'tabs' | 'health' | 'group'

const LIST = '[data-desk] [data-page-block="list"]'
const BLOCK = '[data-list-block]'
export const TABS_BLOCK = '[data-list-block="tabs"]'

export function columnKind(el: HTMLElement): ColumnKind {
  const kind = el.dataset.listBlock
  return kind === 'tabs' || kind === 'health' ? kind : 'group'
}

export function columnName(el: HTMLElement): string {
  const kind = columnKind(el)
  return kind === 'group' ? el.querySelector('h2 > span')?.textContent.trim() || 'block' : kind
}

// In drawn order.
export const columnBlocks = () => visible(`${LIST} ${BLOCK}`).map(el => ({ el, name: columnName(el) }))

export function framedColumnBlock(): HTMLElement | undefined {
  const at = document.activeElement
  return at instanceof HTMLElement && at.matches(`${BLOCK}[data-framed]`) ? at : undefined
}

export const blockAroundRow = (row: HTMLElement) => row.closest<HTMLElement>(BLOCK) ?? undefined

export const listFramed = () => !!document.activeElement?.matches(`${LIST}[data-framed]`)

// The focus is in the list column on no row: its frame, a block of it but Health, or a tab the tabs block was entered at.
export const offColumnRow = () =>
  !!document.activeElement?.matches(
    `${LIST}[data-framed], ${BLOCK}[data-framed]:not([data-desk-row]), ${TABS_BLOCK}[data-own-keys] button`,
  )
