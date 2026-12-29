import { act, fireEvent, render, renderHook } from '@testing-library/react'
import { createElement } from 'react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { Tips } from '../ui/tip'
import { askAgain, edge, missed, unavailable, useKeyEcho, watchKeys } from './key-echo'

let on = true
let stop: () => void
let said: () => string | undefined
const listener = vi.fn((e: KeyboardEvent) => missed(e))

beforeEach(() => {
  vi.useFakeTimers()
  on = true
  document.body.innerHTML =
    '<main style="overflow-y: auto"><button id="b">b</button><button id="off" aria-disabled="true" title="CI runs">o</button><input id="f"><input id="c" type="checkbox"><div id="block" tabindex="-1"></div></main>'
  stop = watchKeys(() => on)
  addEventListener('keydown', listener)
  const { result } = renderHook(() => useKeyEcho())
  said = () => result.current && `${result.current.key ?? ''}: ${result.current.text}`
})
afterEach(() => {
  stop()
  removeEventListener('keydown', listener)
  listener.mockReset().mockImplementation(e => missed(e))
  document.body.innerHTML = ''
  vi.useRealTimers()
})

const at = (id: string) => document.getElementById(id) ?? document.body
const pass = (ms: number) => act(() => void vi.advanceTimersByTime(ms))
const press = (code: string, more: KeyboardEventInit = {}) => {
  fireEvent.keyDown(document.activeElement ?? document.body, { code, key: code, ...more })
  pass(20)
}

it('names a key nothing took for 1.5s, once while held', () => {
  const { result } = renderHook(() => useKeyEcho())
  press('KeyQ')
  const first = result.current
  expect(said()).toBe('q: no action here')
  press('KeyQ', { repeat: true })
  expect(result.current).toBe(first)
  pass(1_500)
  expect(said()).toBeUndefined()
  press('KeyQ', { repeat: true })
  expect(said()).toBeUndefined()
  press('KeyG', { shiftKey: true })
  expect(said()).toBe('⇧G: no action here')
  press('Slash', { shiftKey: true })
  expect(said()).toBe('?: no action here')
})

it.each<[string, string, KeyboardEventInit, (() => void)?]>([
  ['in a text field', 'KeyQ', {}, () => at('f').focus()],
  ['with ⌘', 'KeyQ', { metaKey: true }],
  ['with ⌃', 'KeyQ', { ctrlKey: true }],
  ['with ⌥', 'KeyQ', { altKey: true }],
  ['on a bare modifier', 'ShiftLeft', { key: 'Shift' }],
  ['during an IME composition', 'KeyQ', { isComposing: true }],
  ['under a menu', 'KeyQ', {}, () => document.body.insertAdjacentHTML('beforeend', '<div role="menu"></div>')],
  ['under a dialog', 'KeyQ', {}, () => document.body.insertAdjacentHTML('beforeend', '<div role="dialog"></div>')],
  ['while off', 'KeyQ', {}, () => void (on = false)],
  ['on Enter over a button', 'Enter', {}, () => at('b').focus()],
  ['on Enter over a checkbox', 'Enter', {}, () => at('c').focus()],
  [
    'on a key a later listener takes',
    'KeyQ',
    {},
    () =>
      listener.mockImplementation(e => {
        missed(e)
        e.preventDefault()
      }),
  ],
  [
    'on ↓ with room to scroll',
    'ArrowDown',
    {},
    () => {
      Object.defineProperty(document.querySelector('main'), 'scrollHeight', { value: 500 })
      at('block').focus()
    },
  ],
])('stays silent %s', (_, code, more, before) => {
  before?.()
  press(code, more)
  expect(listener).toHaveBeenCalledOnce()
  expect([said(), document.querySelector('[data-nudge]')]).toEqual([undefined, null])
})

it('names why a focused control is off until the next key', () => {
  at('off').focus()
  press('Enter')
  expect(said()).toBe('⏎: CI runs')
  pass(5_000)
  expect(said()).toBe('⏎: CI runs')
  listener.mockImplementation(e => e.preventDefault())
  press('KeyJ')
  expect(said()).toBeUndefined()
})

it('names the reason the tip layer parked off the title', () => {
  const { unmount } = render(createElement(Tips))
  fireEvent.pointerOver(at('off'))
  at('off').focus()
  expect(at('off').title).toBe('')
  press('Enter')
  expect(said()).toBe('⏎: CI runs')
  unmount()
})

it('shows a reason without a key until a press of the mouse', () => {
  unavailable('No findings', 'idle')
  expect(renderHook(() => useKeyEcho()).result.current?.text).toBe('No findings')
  fireEvent.pointerDown(document.body)
  expect(renderHook(() => useKeyEcho()).result.current).toBeUndefined()
})

it.each([
  ['Enter', 'enter'],
  ['Space', 'space'],
  ['KeyQ', 'key'],
])('marks the focused element for a refused %s', (code, kind) => {
  at('block').focus()
  press(code)
  expect(at('block').getAttribute('data-nudge')).toBe(kind)
  pass(300)
  expect(at('block').hasAttribute('data-nudge')).toBe(false)
})

it('shows the second press a key asks for without marking the focused element', () => {
  at('block').focus()
  listener.mockImplementation(e => {
    askAgain('again', 'fail')
    e.preventDefault()
  })
  press('KeyQ')
  expect([said(), document.querySelector('[data-nudge]')]).toEqual(['q: again', null])
})

it('nudges the element at the edge once while held', () => {
  const nudged = () => [...document.querySelectorAll('[data-nudge]')].map(el => [el.id, el.getAttribute('data-nudge')])
  at('block').focus()
  fireEvent.keyDown(at('block'), { code: 'ArrowDown', key: 'ArrowDown' })
  pass(20)
  expect([nudged(), said()]).toEqual([[['block', 'down']], undefined])
  pass(150)
  expect(nudged()).toEqual([])
  press('ArrowDown', { repeat: true })
  expect(nudged()).toEqual([])
  listener.mockImplementation(() => edge(at('b')))
  press('KeyK')
  expect(nudged()).toEqual([['b', 'up']])
  listener.mockImplementation(() => edge(null))
  press('KeyK')
  expect(said()).toBe('k: no action here')
})
