import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../../fixtures/test-board'
import { BoardFixture } from '../../lib/store'
import { NEW_BOX_ID, NewBox } from './new-box'

const api = vi.hoisted(() => ({ newIssue: vi.fn<() => Promise<number | false>>() }))
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), ...api }))

afterEach(cleanup)

function draw(onClose = vi.fn()) {
  const { container } = render(
    <BoardFixture value={testBoard()}>
      <NewBox onStarted={() => {}} onClose={onClose} />
    </BoardFixture>,
  )
  return { container, onClose }
}

describe('NewBox', () => {
  it('draws New chat in FormShell', () => {
    const { container } = draw()
    expect(screen.getByText('New chat')).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Close' })).toBeTruthy()
    expect(screen.getByRole('textbox', { name: 'New chat' })).toBeTruthy()
    expect(container.textContent).not.toContain('or task')
  })

  it('calls onClose from the Close button', () => {
    const { onClose } = draw()
    fireEvent.click(screen.getByRole('button', { name: 'Close' }))
    expect(onClose).toHaveBeenCalledTimes(1)
  })

  it('shows a pasted image as a thumb with Remove', async () => {
    draw()
    const png = new File(['png'], 'shot.png', { type: 'image/png' })
    fireEvent.paste(screen.getByRole('textbox', { name: 'New chat' }), {
      clipboardData: { items: [{ type: 'image/png', getAsFile: () => png }] },
    })
    fireEvent.click(await screen.findByRole('button', { name: 'Remove shot.png' }))
    expect(screen.queryByRole('button', { name: 'Remove shot.png' })).toBeNull()
  })

  it('opens New issue and keeps the chat draft', () => {
    draw()
    const chat = () => screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'New chat' })
    fireEvent.change(chat(), { target: { value: 'why is the queue stuck' } })
    fireEvent.click(screen.getByRole('button', { name: 'New issue' }))
    expect(screen.getByRole('button', { name: /File issue/ })).toBeTruthy()
    expect(screen.queryByRole('textbox', { name: 'New chat' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Close' }))
    expect(chat().value).toBe('why is the queue stuck')
  })

  it('goes to the Board at the new row after File issue', async () => {
    api.newIssue.mockResolvedValueOnce(41)
    draw()
    fireEvent.click(screen.getByRole('button', { name: 'New issue' }))
    fireEvent.change(screen.getByPlaceholderText(/What is wrong/), { target: { value: 'broken' } })
    fireEvent.click(screen.getByRole('button', { name: 'File issue' }))
    await waitFor(() => expect(location.hash).toBe('#/issues/board#st-board-row-41'))
    expect(screen.getByRole('textbox', { name: 'New chat' })).toBeTruthy()
    history.replaceState(null, '', '/')
  })

  it('grows the textarea with a cap', () => {
    const { container } = draw()
    const box = container.querySelector('#' + NEW_BOX_ID)
    expect(box?.className).toContain('field-sizing-content')
    expect(box?.className).toContain('max-h-[18rem]')
  })
})
