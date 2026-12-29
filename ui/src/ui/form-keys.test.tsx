import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { useState } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { FormKeys } from './form-keys'

const sent = vi.fn()

function Form({ off, files: initial = ['a', 'b'] }: { off?: string; files?: string[] }) {
  const [text, setText] = useState('fix it')
  const [web, setWeb] = useState('two')
  const [kind, setKind] = useState('x')
  const [files, setFiles] = useState(initial)
  return (
    <div role="dialog">
      <FormKeys send="file">
        <textarea aria-label="Text" value={text} onChange={e => setText(e.target.value)} />
        {files.length > 0 && (
          <div data-form-row>
            {files.map(f => (
              <button key={f} type="button" onClick={() => setFiles(files.filter(x => x !== f))}>
                {'Remove ' + f}
              </button>
            ))}
          </div>
        )}
        <div role="radiogroup" aria-label="Browser">
          {['one', 'two', 'three'].map(id => (
            <button key={id} type="button" role="radio" aria-checked={id === web} onClick={() => setWeb(id)}>
              {id}
            </button>
          ))}
        </div>
        <select aria-label="Kind" value={kind} onChange={e => setKind(e.target.value)}>
          <option value="x">x</option>
          <option value="y" disabled>
            y
          </option>
          <option value="z">z</option>
        </select>
        <input type="checkbox" aria-label="Repo" />
        <button type="button">Other</button>
        <button type="button" data-form-send aria-disabled={!!off || undefined} title={off} onClick={() => sent()}>
          File
        </button>
      </FormKeys>
    </div>
  )
}

const press = (code: string, more: KeyboardEventInit = {}) =>
  fireEvent.keyDown(document.activeElement ?? document.body, { code, key: code, ...more })
const at = () => document.activeElement?.getAttribute('aria-label') ?? document.activeElement?.textContent
const text = () => screen.getByRole<HTMLTextAreaElement>('textbox')
const kind = () => screen.getByRole<HTMLSelectElement>('combobox')
const checked = () => screen.getByRole('radio', { checked: true }).textContent
const controls: Partial<Record<string, () => HTMLElement>> = {
  text,
  kind,
  repo: () => screen.getByRole('checkbox'),
  radio: () => screen.getByRole('radio', { checked: true }),
}
const of = (name: string) => controls[name]?.() ?? screen.getByRole('button', { name })

beforeEach(() => {
  sent.mockClear()
  vi.stubGlobal('innerWidth', 1280)
})

describe('FormKeys', () => {
  it('walks the rows', () => {
    render(<Form />)
    expect(at()).toBe('Text')
    text().setSelectionRange(2, 2)
    expect(press('ArrowDown')).toBe(true)
    expect(at()).toBe('Text')
    text().setSelectionRange(6, 6)
    const seen = Array.from({ length: 7 }, () => {
      press('ArrowDown')
      return at()
    })
    expect(seen).toEqual(['Remove a', 'two', 'Kind', 'Repo', 'Other', 'File', 'File'])
    press('Tab')
    expect(at()).toBe('Text')
    press('Tab', { shiftKey: true })
    expect(at()).toBe('File')
    for (let n = 0; n < 7; n++) press('ArrowUp')
    expect(at()).toBe('Text')
  })

  it('chooses with left and right', () => {
    render(<Form />)
    of('radio').focus()
    press('ArrowRight', { key: 'в' })
    expect([checked(), at()]).toEqual(['three', 'three'])
    press('ArrowRight')
    expect(checked()).toBe('three')
    press('ArrowLeft')
    expect(checked()).toBe('two')
    kind().focus()
    press('ArrowRight')
    expect(kind().value).toBe('z')
    press('ArrowLeft')
    expect(kind().value).toBe('x')
    expect(sent).not.toHaveBeenCalled()
  })

  it.each<[string, string, KeyboardEventInit, number]>([
    ['the text', 'text', {}, 1],
    ['a radio', 'radio', {}, 1],
    ['a select', 'kind', {}, 1],
    ['⌘⏎ on a checkbox', 'repo', { metaKey: true }, 1],
    ['⇧⏎ in the text', 'text', { shiftKey: true }, 0],
    ['a held press', 'text', { repeat: true }, 0],
    ['a held ⌘⏎', 'text', { repeat: true, metaKey: true }, 0],
    ['a composing press', 'text', { isComposing: true }, 0],
    ['another button', 'Other', {}, 0],
    ['a checkbox', 'repo', {}, 0],
  ])('Enter by %s', (_, on, more, times) => {
    render(<Form />)
    of(on).focus()
    press('Enter', more)
    expect(sent).toHaveBeenCalledTimes(times)
    expect(screen.getByRole<HTMLInputElement>('checkbox').checked).toBe(on === 'repo' && times === 0)
  })

  it('says why it does not send, until the next key', () => {
    render(<Form off="Text is too long" />)
    press('Enter')
    const said = () => screen.getByRole('status').textContent
    expect(said()).toBe('Text is too long')
    press('KeyA')
    expect(said()).toBe('')
    // As `Tips` leaves a focused button.
    of('File').dataset.tip = 'Text is too long'
    of('File').title = ''
    of('File').focus()
    expect(press('Enter')).toBe(false)
    expect(said()).toBe('Text is too long')
    expect(sent).not.toHaveBeenCalled()
  })

  it.each([false, true])('sends no empty text, with ⌘ %s', metaKey => {
    render(<Form />)
    fireEvent.change(text(), { target: { value: ' ' } })
    press('Enter', { metaKey })
    expect(screen.getByRole('status').textContent).toBe('No text')
    expect(sent).not.toHaveBeenCalled()
  })

  it('keeps the focus when an attachment is removed', async () => {
    render(<Form />)
    of('Remove b').focus()
    fireEvent.click(of('Remove b'))
    await waitFor(() => expect(at()).toBe('Remove a'))
    fireEvent.click(of('Remove a'))
    await waitFor(() => expect(at()).toBe('two'))
  })

  it('does nothing in Lookout', () => {
    vi.stubGlobal('innerWidth', 390)
    render(<Form />)
    expect(document.activeElement).toBe(document.body)
    expect(screen.queryByRole('status')).toBeNull()
    text().focus()
    expect(press('Enter')).toBe(true)
    expect(sent).not.toHaveBeenCalled()
  })
})
