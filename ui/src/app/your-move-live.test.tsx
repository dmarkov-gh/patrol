import { fireEvent, render, screen } from '@testing-library/react'
import { expect, it, vi } from 'vitest'

import { BoardFixture } from '../lib/store'
import { PanelContext } from '../lib/panel'
import { testBoard } from '../fixtures/test-board'
import { moveGroups } from './your-move'

import type { Board, Move } from '../lib/types'

const page = { state: 'up', url: 'http://[::1]:7363/patrol/' }

const boardOf = (move: Partial<Move>): Board => {
  const base = testBoard()
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  return {
    ...base,
    moves: [{ id: 5, at: 1, sender: 'steward', item: 7, item_kind: 'issue', text: 'Land it?', ...move }],
    steward: { ...base.steward, issues: [{ id: 7, text: 'A row', state: 'asking', flow: { live_page: page } }] },
  } as unknown as Board
}

const drawRow = (move: Partial<Move>, panel: boolean) => {
  const b = boardOf(move)
  const entry = moveGroups(b)
    .flatMap(([, items]) => items)
    .find(e => e.rows?.includes(5))
  render(
    <BoardFixture value={b}>
      <PanelContext.Provider value={panel}>
        <div role="menuitem" tabIndex={-1}>
          {entry?.below}
        </div>
      </PanelContext.Provider>
    </BoardFixture>,
  )
  const pressed = vi.fn((e: Event) => e.preventDefault())
  const link = screen.getByRole('link', { name: /Open live page/ })
  link.addEventListener('click', pressed)
  return { link, pressed }
}

const question: Partial<Move> = {
  kind: 'question',
  expects: 'answer',
  blocks: { question: { text: 'Land it?', free: true } },
}

it.each([
  ['an issue’s question', question],
  ['a step’s ask', { kind: 'action' }],
])('p on the row of %s presses its live page in Bridge', (_, move) => {
  const { link, pressed } = drawRow(move, false)
  expect(link.querySelector('[data-cap]')?.textContent).toBe('p')
  fireEvent.keyDown(screen.getByRole('menuitem'), { code: 'KeyP', key: 'p' })
  expect(pressed).toHaveBeenCalledTimes(1)
  const field = screen.getAllByRole('textbox')[0]
  field.focus()
  fireEvent.keyDown(field, { code: 'KeyP', key: 'p' })
  expect(pressed).toHaveBeenCalledTimes(1)
})

it('has no key in Lookout', () => {
  const { link, pressed } = drawRow(question, true)
  expect(link.querySelector('[data-cap]')).toBeNull()
  fireEvent.keyDown(screen.getByRole('menuitem'), { code: 'KeyP', key: 'p' })
  expect(pressed).not.toHaveBeenCalled()
})
