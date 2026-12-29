import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { blockKey } from './blocks'
import { WalkContext, type Walk } from './walk'
import { testBoard } from '../fixtures/test-board'
import { NotesDesk } from '../fixtures/test-notes-desk'
import { BoardFixture } from '../lib/store'
import { useDeskLevel } from '../ui/desk-keys'

const NOOP = () => {}

// The shell's part of the keys, which takes what the desk leaves to a block.
const shell = (e: KeyboardEvent) => {
  if (!e.defaultPrevented && blockKey(e, NOOP)) e.preventDefault()
}

beforeEach(() => {
  localStorage.clear()
  addEventListener('keydown', shell)
})
afterEach(() => {
  removeEventListener('keydown', shell)
  cleanup()
})

const frames = () => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)))
const press = async (code: string, shiftKey?: boolean) => {
  fireEvent.keyDown(document.activeElement ?? document.body, { code, key: code, shiftKey })
  await act(frames)
}

// What is selected: the column's frame, a framed block, else the focused row or tab.
function selected() {
  const at = document.activeElement
  if (!(at instanceof HTMLElement)) return ''
  if (at.dataset.pageBlock) return at.dataset.pageBlock
  const block = at.hasAttribute('data-framed') && at.dataset.listBlock
  if (block) return block === 'group' ? at.querySelector('h2 > span')?.textContent : block
  return at.dataset.deskRow ?? (at.hasAttribute('data-tab') ? 'tab ' + at.textContent.replace(/\d+/g, '') : '')
}
const framed = () => document.querySelectorAll('[data-framed]').length
const footer = () => document.querySelector('[data-desk] footer')?.textContent

const desk = () =>
  render(
    <BoardFixture.Provider value={testBoard()}>
      <NotesDesk onRead={NOOP} groups={[['N1'], [], ['N2', 'N3']]} health />
    </BoardFixture.Provider>,
  )

function Level({ changed, onClose }: { changed: boolean; onClose: () => void }) {
  const level = useDeskLevel({ close: onClose, changed, to: 'row' })
  return (
    <div {...level}>
      <input aria-label="Text" type="text" />
    </div>
  )
}

it('frames the list column on a root landing, closing only an unchanged form', async () => {
  let read: Parameters<Walk['seat']>[0] | undefined
  const seat: Walk['seat'] = r => {
    read = r
    return NOOP
  }
  const walk = { on: false, n: 0, bar: false, next: NOOP, prev: NOOP, leave: NOOP, toRoot: NOOP, seat, press: NOOP }
  const close = vi.fn()
  const page = (seq: number, changed: boolean) => (
    <BoardFixture.Provider value={testBoard()}>
      <WalkContext.Provider value={{ ...walk, landing: seq ? { seq, root: true } : undefined }}>
        <NotesDesk onRead={NOOP} find="N" health record={<Level changed={changed} onClose={close} />} />
      </WalkContext.Provider>
    </BoardFixture.Provider>
  )
  const { rerender } = render(page(0, false))
  const list = () => document.querySelector('[data-framed]')?.getAttribute('data-page-block')
  await press('KeyV')
  await press('KeyH')
  expect([!!screen.queryByText('All well'), footer()?.includes('⇧esctop')]).toEqual([true, true])

  rerender(page(1, false))
  await act(frames)
  expect([list(), screen.queryByText('All well'), close.mock.calls.length]).toEqual(['list', null, 1])
  expect(read?.()).toEqual({ view: 'open', mode: 'open', key: 'note:N1', tab: 'now', q: '' })
  expect(footer()).not.toContain('⇧esc')

  rerender(page(1, true))
  act(() => screen.getByRole('textbox', { name: 'Text' }).focus())
  await act(frames)
  rerender(page(2, true))
  await act(frames)
  expect([list(), close.mock.calls.length]).toEqual(['list', 1])
})

it('walks root → column → block → row and back one level per key', async () => {
  desk()
  await press('Escape')
  expect([selected(), footer()]).toEqual(['G0', expect.stringContaining('esclist')])
  await press('Escape')
  expect([selected(), framed()]).toEqual(['list', 1])
  await press('Escape')
  await press('KeyJ')
  expect(selected()).toBe('list')

  await press('Enter')
  expect([selected(), framed()]).toEqual(['tabs', 1])
  await press('Enter')
  expect([selected(), footer()]).toEqual(['tab open', expect.stringContaining('escblocks')])
  await press('Escape')
  expect(selected()).toBe('tabs')
  await press('ArrowDown')
  await press('ArrowDown')
  await press('ArrowDown')
  await press('ArrowDown')
  expect(selected()).toBe('G2')
  await press('Enter')
  expect([selected(), framed()]).toEqual(['note:N2', 0])
  await press('Escape')
  expect([selected(), framed()]).toEqual(['G2', 1])
  await press('Escape')
  expect(selected()).toBe('list')

  await press('Enter')
  await press('ArrowDown')
  expect([selected(), footer()]).toEqual(['health', expect.stringContaining('⏎open')])
  await press('Enter')
  expect(screen.queryByText('All well')).not.toBeNull()
  await press('Escape')
  expect([selected(), framed()]).toEqual(['health', 1])
})

it.each(['Enter', 'Space'])('shows Health on its stop, which %s enters and Esc returns to', async code => {
  desk()
  const shown = () => screen.queryByText('All well') !== null
  const inPanel = () => !!document.activeElement?.closest('[data-desk-detail]')
  await press('ArrowUp')
  expect([selected(), shown(), inPanel()]).toEqual(['health', true, false])
  expect(document.querySelector('section section[data-on]')).toBeNull()
  await press('KeyJ', true)
  expect([selected(), shown()]).toEqual(['note:N1', false])
  await press('KeyK', true)
  await press(code)
  expect(inPanel()).toBe(true)
  await press('Escape')
  expect([selected(), framed(), shown()]).toEqual(['health', 0, true])
  await press('Escape')
  expect([selected(), framed(), shown()]).toEqual(['health', 1, true])
})

it('steps the column blocks and keeps one of them selected', async () => {
  desk()
  await press('Escape')
  await press('Escape')
  await press('Enter')
  const seen = [selected()]
  for (const [code, shift] of [
    ['ArrowUp'],
    ['ArrowDown'],
    ['KeyJ', true],
    ['KeyJ'],
    ['ArrowDown'],
    ['ArrowDown'],
  ] as const) {
    await press(code, shift)
    seen.push(selected())
  }
  expect(seen).toEqual(['tabs', 'tabs', 'health', 'G0', 'G1', 'G2', 'G2'])
  expect(footer()).toMatch(/^G2⏎inside↑↓blocks/)
  await press('ArrowRight')
  await press('Space')
  expect([selected(), framed(), screen.queryByRole('menu')]).toEqual(['G2', 1, null])
  expect(document.querySelector('[data-desk]')?.hasAttribute('data-away')).toBe(true)
  await press('KeyK', true)
  await press('Enter')
  expect(selected()).toBe('G1')
})
