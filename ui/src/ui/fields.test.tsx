import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { Fields, type Field } from './fields'

const NOW = 1_700_000_000

beforeEach(() => {
  localStorage.clear()
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(NOW * 1000)
})
afterEach(() => {
  cleanup()
  vi.useRealTimers()
})

const open = () => fireEvent.click(screen.getByRole('button', { name: /Fields/ }))

const EMPTY: Field[] = [
  { key: 'a', value: null },
  { key: 'b', value: '' },
  { key: 'c', value: [] },
  { key: 'd', value: {} },
]

describe('Fields', () => {
  it('is folded by default and lists the rows in the given order once opened', () => {
    render(
      <Fields
        id="f1"
        fields={[
          { key: 'zeta', value: 'z' },
          { key: 'alpha', value: 'a' },
        ]}
      />,
    )
    expect(screen.queryByText('zeta')).toBeNull()
    open()
    const keys = screen.getAllByRole('term').map(t => t.textContent)
    expect(keys).toEqual(['zeta', 'alpha'])
  })

  it('hides null, empty text, [] and {} behind Show empty N', () => {
    render(<Fields id="f2" fields={[{ key: 'kept', value: 1 }, ...EMPTY]} />)
    open()
    expect(screen.queryByText('a')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Show empty 4' }))
    expect(screen.getAllByRole('term').map(t => t.textContent)).toEqual(['kept', 'a', 'b', 'c', 'd'])
    fireEvent.click(screen.getByRole('button', { name: 'Hide empty' }))
    expect(screen.queryByText('a')).toBeNull()
  })

  it('has no toggle when nothing is empty', () => {
    render(<Fields id="f3" fields={[{ key: 'kept', value: 1 }]} />)
    open()
    expect(screen.queryByRole('button', { name: /empty/ })).toBeNull()
  })

  it('pretty-prints an object and a JSON string, and Copy writes the pretty text', async () => {
    const writeText = vi.fn(() => Promise.resolve())
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } })
    render(
      <Fields
        id="f4"
        fields={[
          { key: 'obj', value: { a: 1 } },
          { key: 'str', value: '{"b":[1,2]}' },
        ]}
      />,
    )
    open()
    const pre = document.querySelectorAll('pre')
    expect(pre[0].textContent).toBe('{\n  "a": 1\n}')
    expect(pre[1].textContent).toBe(JSON.stringify({ b: [1, 2] }, null, 2))
    fireEvent.click(screen.getAllByRole('button', { name: 'Copy' })[1])
    await waitFor(() => expect(writeText).toHaveBeenCalledWith(JSON.stringify({ b: [1, 2] }, null, 2)))
  })

  it('keeps a plain string that is not JSON as text', () => {
    render(<Fields id="f5" fields={[{ key: 'n', value: '{not json' }]} />)
    open()
    expect(document.querySelector('pre')).toBeNull()
    expect(screen.getByText('{not json')).toBeTruthy()
  })

  it('draws a ref as a RecordLink, a deleted one without a link, and a time as an age with its date', () => {
    const at = NOW - 7200
    render(
      <Fields
        id="f6"
        fields={[
          { key: 'cause', value: null, ref: { kind: 'event', id: 340, href: '#/e' } },
          { key: 'gone', value: null, ref: { kind: 'delivery', id: 9, deleted: true } },
          { key: 'created', value: at, time: true },
        ]}
      />,
    )
    open()
    expect(screen.getByRole('link', { name: 'E340' }).getAttribute('href')).toBe('#/e')
    expect(screen.getByText('D9').className).toContain('line-through')
    const time = screen.getByText('2h')
    expect(time.tagName).toBe('TIME')
    expect(time.getAttribute('title')).toBeTruthy()
  })

  it('draws a future time as the time left and a past one as its age', () => {
    const now = NOW
    render(
      <Fields
        id="f7"
        fields={[
          { key: 'due', value: now + 7200, time: true },
          { key: 'created', value: now - 7200, time: true },
        ]}
      />,
    )
    open()
    const [due, created] = screen.getAllByRole('definition').map(d => d.querySelector('time'))
    expect(due?.textContent).toBe('2h')
    expect(created?.textContent).toBe('2h')
    expect(due?.getAttribute('title')).not.toBe(created?.getAttribute('title'))
  })
})
