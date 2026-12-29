import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { PanelContext } from '../lib/panel'
import { AskReply } from './ask-reply'
import { dropLocks } from './held'

const runMock = vi.hoisted(() => vi.fn(async (..._args: unknown[]) => true))
vi.mock('../lib/api', async orig => ({ ...(await orig<typeof import('../lib/api')>()), run: runMock }))

beforeEach(() => runMock.mockClear())
afterEach(() => {
  cleanup()
  localStorage.clear()
  dropLocks('')
})

const box = () => screen.getByRole<HTMLInputElement>('textbox', { name: 'Reply to ask 5' })
const type = (text: string) => fireEvent.change(box(), { target: { value: text } })
const send = () => screen.getByRole('button', { name: /^Send/ })

describe('AskReply', () => {
  it('sends the trimmed reply as area-ask ID reply with Send and with Enter', async () => {
    render(<AskReply id={5} to="the agent" />)
    type('  use 5  ')
    await act(async () => {
      fireEvent.click(send())
    })
    expect(runMock).toHaveBeenCalledWith('area-ask', { id: 5, answer: 'reply', text: 'use 5' })
    expect(box().value).toBe('  use 5  ')
    expect(box().readOnly).toBe(true)
    expect(localStorage.getItem('patrol:draft:ask-5')).toBeNull()
    expect(send().getAttribute('title')).toBe('Send the reply to the agent')
    await act(async () => {
      fireEvent.click(send())
      fireEvent.keyDown(box(), { key: 'Enter' })
    })
    expect(runMock).toHaveBeenCalledTimes(1)
  })

  it('sends with Enter', async () => {
    render(<AskReply id={5} to="the agent" />)
    type('again')
    fireEvent.keyDown(box(), { key: 'Enter', repeat: true })
    expect(runMock).not.toHaveBeenCalled()
    await act(async () => {
      fireEvent.keyDown(box(), { key: 'Enter' })
    })
    expect(runMock).toHaveBeenCalledWith('area-ask', { id: 5, answer: 'reply', text: 'again' })
  })

  it('sends nothing for an empty or blank reply', async () => {
    render(<AskReply id={5} to="the agent" />)
    await act(async () => {
      fireEvent.click(send())
    })
    type('   ')
    await act(async () => {
      fireEvent.click(send())
      fireEvent.keyDown(box(), { key: 'Enter' })
    })
    expect(runMock).not.toHaveBeenCalled()
  })

  it('keeps an over-limit reply whole and sends nothing', async () => {
    const long = 'я'.repeat(8001)
    render(<AskReply id={5} to="the agent" options={[{ key: 'a', label: 'Plan A' }]} />)
    type(long)
    expect(box().value).toBe(long)
    expect(screen.getByText('8001 / 8000')).toBeTruthy()
    await act(async () => {
      for (const name of [/^Send/, /^Plan A/, /^Refuse/]) fireEvent.click(screen.getByRole('button', { name }))
      fireEvent.keyDown(box(), { key: 'Enter' })
    })
    expect(runMock).not.toHaveBeenCalled()

    type(long.slice(1))
    await act(async () => {
      fireEvent.click(send())
    })
    expect(runMock).toHaveBeenCalledWith('area-ask', { id: 5, answer: 'reply', text: long.slice(1) })
  })

  it('keeps its draft across remounts and clears it after a send that went', async () => {
    const first = render(<AskReply id={5} to="the agent" />)
    type('half a thought')
    expect(localStorage.getItem('patrol:draft:ask-5')).toBe('"half a thought"')
    first.unmount()
    render(<AskReply id={5} to="the agent" />)
    expect(box().value).toBe('half a thought')

    runMock.mockResolvedValueOnce(false)
    await act(async () => {
      fireEvent.click(send())
    })
    expect(box().value).toBe('half a thought')

    await act(async () => {
      fireEvent.click(send())
    })
    expect(box().value).toBe('half a thought')
    expect(localStorage.getItem('patrol:draft:ask-5')).toBeNull()
  })

  it('starts another ask empty', () => {
    const first = render(<AskReply id={5} to="the agent" />)
    type('for five')
    first.unmount()
    render(<AskReply id={6} to="the agent" />)
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: 'Reply to ask 6' }).value).toBe('')
  })

  it('keeps clicks and keys inside, away from a menu row around it', () => {
    const onClick = vi.fn()
    const onPointerDown = vi.fn()
    const onPointerMove = vi.fn()
    const onKeyDown = vi.fn()
    render(
      <PanelContext.Provider value={false}>
        <div role="menu">
          <div
            role="menuitem"
            tabIndex={-1}
            onClick={onClick}
            onPointerDown={onPointerDown}
            onPointerMove={onPointerMove}
            onKeyDown={onKeyDown}
          >
            <AskReply id={5} to="the agent" />
          </div>
        </div>
      </PanelContext.Provider>,
    )
    fireEvent.pointerDown(box())
    fireEvent.pointerMove(box())
    fireEvent.click(box())
    fireEvent.keyDown(box(), { key: 'a' })
    fireEvent.click(send())
    expect(onClick).not.toHaveBeenCalled()
    expect(onPointerDown).not.toHaveBeenCalled()
    expect(onPointerMove).not.toHaveBeenCalled()
    expect(onKeyDown).not.toHaveBeenCalled()
  })
})
