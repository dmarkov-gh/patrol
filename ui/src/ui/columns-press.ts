import { wordsOf } from '../app/page-acts'

export const PRESSES = 'button, a[href], summary'

// A control of a column's head takes Enter itself and has no actions.
export const inHead = (el: Element | null) => !!el?.matches(PRESSES) && !!el.closest('[data-column-head]')

// What Enter does on a focused control: folds the head of a diff's file, else the control's words, an armed one's again.
export function pressName(el: HTMLElement): string {
  if (el.matches('[data-diff-head]')) {
    const name = el.querySelector('[title]')?.getAttribute('title')?.split('/').at(-1) ?? 'the file'
    return `${el.nextElementSibling ? 'fold' : 'unfold'} ${name}`
  }
  const words = wordsOf(el) || el.title || el.getAttribute('aria-label') || 'open'
  return el.matches('[data-armed]') ? `again: ${el.title || words}` : words
}
