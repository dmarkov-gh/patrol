import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'

import { testBoard } from '../fixtures/test-board'
import { NotesDesk } from '../fixtures/test-notes-desk'
import { BoardFixture } from '../lib/store'
import { RecordBox } from '../ui/desk-keys'

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  localStorage.clear()
})

it('draws the right sign on an Answer offer whose button is not drawn', async () => {
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockReturnValue(new DOMRect(10, 10, 200, 28))
  const record = (
    <div data-desk-ask>
      <RecordBox row={{ ask: '7' }}>
        <div data-ask="7">asks</div>
      </RecordBox>
    </div>
  )
  render(
    <BoardFixture.Provider value={testBoard()}>
      <NotesDesk onRead={() => {}} choices={[]} press="Answer" record={record} />
    </BoardFixture.Provider>,
  )
  screen.getByRole('contentinfo').getBoundingClientRect = () => new DOMRect(0, 700, 1000, 32)
  await new Promise(requestAnimationFrame) // the desk's first focus comes a frame late
  const row = document.querySelector<HTMLElement>('[data-record-row]')
  if (!row) throw new Error('no row')
  row.tabIndex = -1
  act(() => row.focus())
  const edge = () => document.querySelector<HTMLElement>('[data-cue="edge"]')?.style
  await waitFor(() => expect([edge()?.display, edge()?.borderWidth]).toEqual(['', '0px 3px 0px 0px']))
})
