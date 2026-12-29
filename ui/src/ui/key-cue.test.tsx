import { act, cleanup, render, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { KeyCue, type KeyCueProps } from './key-cue'

beforeEach(() => {
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockReturnValue(new DOMRect(10, 10, 200, 28))
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  document.body.innerHTML = ''
})

const cue = (name: string) => document.querySelector<HTMLElement>(`[data-cue="${name}"]`)
const widths = () => {
  const edge = cue('edge')
  return edge?.style.display === 'none' ? 'none' : edge?.style.borderWidth
}
const barShown = () => cue('bar')?.style.display !== 'none'

it('draws the right sign for a hint that opens beside, the frame for an act, and the bar only with Space', async () => {
  // A row of a column: its sign follows the hint, as any element's.
  const row = document.body.appendChild(document.createElement('a'))
  row.href = '#row'
  row.dataset.columnRow = 'row'
  const hint = (beside?: boolean): KeyCueProps['enter'] => ({ keys: '⏎', label: 'open', beside })
  const view = render(<KeyCue enter={hint(true)} space />)
  act(() => row.focus())
  await waitFor(() => expect([widths(), barShown()]).toEqual(['0px 3px 0px 0px', true]))
  expect(cue('bar')?.style.top).toBe('37px')
  // A shadow of clear layers is no ring, and the bar stands clear of the drawn frame.
  row.style.boxShadow = 'rgba(0, 0, 0, 0) 0px 0px 0px 0px, rgba(0, 0, 0, 0) 0px 0px 0px 0px'
  view.rerender(<KeyCue enter={hint()} space />)
  await waitFor(() => expect([widths(), cue('bar')?.style.top]).toEqual(['1.5px', '41px']))
  view.rerender(<KeyCue enter={hint()} space={false} />)
  await waitFor(() => expect([widths(), barShown()]).toEqual(['1.5px', false]))
  expect(document.documentElement.dataset.keyCue).toBe('1')
  view.unmount()
  expect(document.documentElement.dataset.keyCue).toBeUndefined()
})

it('draws the hero’s bar under the fold button on its bottom line', async () => {
  const hero = document.body.appendChild(document.createElement('div'))
  hero.dataset.pageBlock = 'hero'
  hero.tabIndex = 0
  const fold = document.body.appendChild(document.createElement('button'))
  fold.setAttribute('data-hero-fold', '')
  fold.getBoundingClientRect = () => new DOMRect(80, 28, 50, 20)
  render(<KeyCue space />)
  act(() => hero.focus())
  await waitFor(() => expect(cue('bar')?.style.top).toBe('49px'))
})
