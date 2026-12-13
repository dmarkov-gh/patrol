import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { Composer } from './composer'
import { dropLocks } from './held'

afterEach(() => {
  cleanup()
  localStorage.clear()
  dropLocks('')
})

const box = () => screen.getByRole<HTMLTextAreaElement>('textbox')
const type = (text: string) => fireEvent.change(box(), { target: { value: text } })

describe('Composer draft', () => {
  it('keeps the text after a remount and starts another key empty', () => {
    const first = render(<Composer draft="a" label="Write" onSend={() => Promise.resolve(true)} />)
    type('half a thought')
    first.unmount()
    const again = render(<Composer draft="a" label="Write" onSend={() => Promise.resolve(true)} />)
    expect(box().value).toBe('half a thought')
    again.unmount()
    render(<Composer draft="b" label="Write" onSend={() => Promise.resolve(true)} />)
    expect(box().value).toBe('')
  })

  it('clears the draft only when the send went', async () => {
    const onSend = vi.fn<() => Promise<boolean>>().mockResolvedValueOnce(false).mockResolvedValueOnce(true)
    render(<Composer draft="a" label="Write" ask={3} onSend={onSend} />)
    type('hello')
    fireEvent.keyDown(box(), { key: 'Enter', metaKey: true })
    await waitFor(() => expect(onSend).toHaveBeenCalledTimes(1))
    await waitFor(() => expect(localStorage.getItem('patrol:draft:a')).toBe('"hello"'))
    expect(box().value).toBe('hello')
    fireEvent.keyDown(box(), { key: 'Enter', metaKey: true })
    await waitFor(() => expect(box().value).toBe(''))
    expect(localStorage.getItem('patrol:draft:a')).toBeNull()
    expect(box().readOnly).toBe(false)
  })
})

describe('Composer answer', () => {
  const answerBox = (go: () => Promise<boolean>, ask?: number) => (
    <Composer
      draft="a"
      label="Write"
      ask={ask}
      actions={d => (
        <button type="button" aria-busy={d.busy} onClick={() => d.submit(go)}>
          {d.text ? 'Rework' : 'Ship'}
        </button>
      )}
    />
  )
  const button = () => screen.getByRole('button')

  it('stays busy with its text after ok and sends once', async () => {
    const go = vi.fn(() => Promise.resolve(true))
    render(answerBox(go, 4))
    type('hello')
    await act(async () => {
      fireEvent.click(button())
    })
    expect(localStorage.getItem('patrol:draft:a')).toBeNull()
    expect(box().value).toBe('hello')
    expect(box().readOnly).toBe(true)
    expect(button().textContent).toBe('Rework')
    expect(button().getAttribute('aria-busy')).toBe('true')
    await act(async () => {
      fireEvent.click(button())
    })
    expect(go).toHaveBeenCalledTimes(1)
    expect(box().value).toBe('hello')
  })

  it('frees an empty box when the ask changes, goes or the box remounts', async () => {
    const go = () => Promise.resolve(true)
    for (const [ask, next] of [
      [4, 5],
      [7, undefined],
    ]) {
      const view = render(answerBox(go, ask))
      type('hello')
      await act(async () => {
        fireEvent.click(button())
      })
      view.rerender(answerBox(go, next))
      expect(box().value).toBe('')
      expect(box().readOnly).toBe(false)
      expect(button().getAttribute('aria-busy')).toBe('false')
      view.unmount()
    }
    render(answerBox(go, 6))
    expect(box().value).toBe('')
  })

  it('is still held with its text after a remount on the same ask', async () => {
    const go = vi.fn(() => Promise.resolve(true))
    const first = render(answerBox(go, 4))
    type('hello')
    await act(async () => {
      fireEvent.click(button())
    })
    first.unmount()
    render(answerBox(go, 4))
    expect(box().value).toBe('hello')
    expect(box().readOnly).toBe(true)
    expect(button().getAttribute('aria-busy')).toBe('true')
    fireEvent.click(button())
    expect(go).toHaveBeenCalledTimes(1)
  })

  it('frees the box with its text when the answer fails', async () => {
    render(answerBox(() => Promise.resolve(false), 4))
    type('hello')
    await act(async () => {
      fireEvent.click(button())
    })
    expect(box().value).toBe('hello')
    expect(box().readOnly).toBe(false)
    expect(button().getAttribute('aria-busy')).toBe('false')
  })
})
