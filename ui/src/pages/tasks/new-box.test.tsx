import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../../fixtures/test-board'
import { BoardFixture } from '../../lib/store'
import { NEW_BOX_ID, NewBox } from './new-box'

const api = vi.hoisted(() => ({
  newIssue: vi.fn<() => Promise<number | false>>(),
  startChat: vi.fn(async () => ({ ok: true, flash: 'sent', id: 'c1' })),
}))
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), ...api }))

// jsdom has no IndexedDB, where a draft's files outlive the form.
const stored = vi.hoisted(() => new Map<string, File[]>())
vi.mock('../../lib/drafts', async orig => ({
  ...(await orig<typeof import('../../lib/drafts')>()),
  loadFiles: async (key: string) => stored.get(key) ?? [],
  saveFiles: async (key: string, files: File[]) => void stored.set(key, files),
  clearDraft: async (key: string) => void stored.delete(key),
}))

type Frame = { outcomes: { id: string; ok: boolean }[] }
const watchers = vi.hoisted(() => new Set<(b: Frame) => void>())
vi.mock('../../lib/store', async orig => ({
  ...(await orig<typeof import('../../lib/store')>()),
  watchBoard: (l: (b: Frame) => void) => {
    watchers.add(l)
    return () => watchers.delete(l)
  },
}))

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

  it('keeps the draft until the command’s outcome', async () => {
    const onStarted = vi.fn()
    const open = () =>
      render(
        <BoardFixture value={testBoard()}>
          <NewBox onStarted={onStarted} onClose={() => {}} />
        </BoardFixture>,
      )
    const outcome = (id: string, ok: boolean) => act(async () => watchers.forEach(l => l({ outcomes: [{ id, ok }] })))
    const first = open()
    const chat = () => screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'New chat' })
    const thumb = () => screen.queryByRole('button', { name: 'Remove shot.png' })
    const off = () => thumb()?.matches(':disabled')
    const send = async () => {
      fireEvent.pointerDown(screen.getByRole('button', { name: /^Chat/ }), { button: 0, ctrlKey: false })
      await act(async () => {
        fireEvent.click(screen.getByRole('button', { name: 'Start' }))
      })
    }
    await act(async () => {}) // the stored files are loaded before a paste is saved over them
    fireEvent.change(chat(), { target: { value: '-x flag' } })
    const png = new File(['png'], 'shot.png', { type: 'image/png' })
    fireEvent.paste(chat(), { clipboardData: { items: [{ type: 'image/png', getAsFile: () => png }] } })
    await screen.findByRole('button', { name: 'Remove shot.png' })

    await send()
    expect([chat().value, chat().readOnly, off()]).toEqual(['-x flag', true, true])
    await outcome('c1', false)
    expect([chat().value, chat().readOnly, off()]).toEqual(['-x flag', false, false])
    expect(onStarted).not.toHaveBeenCalled()

    api.startChat.mockResolvedValueOnce({ ok: true, flash: 'sent', id: 'c2' })
    await send()
    first.unmount()
    open()
    await screen.findByRole('button', { name: 'Remove shot.png' })
    expect([chat().readOnly, off()]).toEqual([true, true])
    await outcome('c2', true)
    expect([chat().value, chat().readOnly, !!thumb()]).toEqual(['', false, false])
    expect(onStarted).toHaveBeenCalledTimes(1)
  })

  it('grows the textarea with a cap', () => {
    const { container } = draw()
    const box = container.querySelector('#' + NEW_BOX_ID)
    expect(box?.className).toContain('field-sizing-content')
    expect(box?.className).toContain('max-h-[18rem]')
  })
})
