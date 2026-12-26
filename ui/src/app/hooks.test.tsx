import { cleanup, fireEvent, renderHook } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../fixtures/test-board'
import { useDeskKeys } from '../ui/desk-keys'
import { useFollowFocus, useShortcuts, useTextSize } from './hooks'

import type { Board } from '../lib/types'

const route = vi.hoisted(() => ({ go: vi.fn(), dropAnchor: vi.fn(), href: vi.fn(), useAnchor: vi.fn() }))
vi.mock('../lib/route', () => route)
vi.mock('../lib/api', () => ({ run: vi.fn() }))
const phone = vi.hoisted(() => ({ on: false }))
vi.mock('../lib/entry', async orig => ({
  ...(await orig<typeof import('../lib/entry')>()),
  fullPhone: () => phone.on,
}))

const board = (seq: number, focus = 'task/K', exact?: boolean) =>
  testBoard({ focus, focus_seq: seq, focus_exact: exact })

const follow = (path: string[], next: Board) => {
  const { rerender } = renderHook(({ b }) => useFollowFocus(b, path, true), {
    initialProps: { b: board(1) },
  })
  rerender({ b: next })
}

beforeEach(() => {
  route.go.mockClear()
})

describe('useTextSize', () => {
  it.each([
    ['the Mac', false, '1.3'],
    ['a paired phone', true, '1'],
  ])('sets the scale on %s', (_, paired, scale) => {
    phone.on = paired
    renderHook(() => useTextSize(testBoard({ text_size: { size: 'larger' } })))
    expect(document.documentElement.style.getPropertyValue('--text-scale')).toBe(scale)
    phone.on = false
  })
})

describe('useShortcuts', () => {
  type Over = { keysOpen?: boolean; clears?: boolean; up?: () => void; leaveField?: (el: HTMLElement) => void }
  const shortcuts = (over: Over = {}) => {
    const actions = {
      togglePalette: vi.fn(),
      clearFilter: vi.fn(() => !!over.clears),
      focusFilter: vi.fn(),
      openPage: vi.fn(),
      toggleKeys: vi.fn(),
      back: vi.fn(),
      up: over.up,
      leaveField: over.leaveField,
      blockKey: vi.fn(() => true),
      focusCrew: vi.fn(),
      keysOpen: !!over.keysOpen,
      enabled: true,
    }
    renderHook(() => useShortcuts(actions))
    return actions
  }
  const press = (key: string, code = '', target: Element = document.body) => fireEvent.keyDown(target, { key, code })

  beforeEach(() => {
    Element.prototype.scrollIntoView = vi.fn()
    document.body.innerHTML =
      '<main><a data-list-row href="#a">a</a><button data-list-row>b</button></main><textarea></textarea>'
  })
  afterEach(() => {
    cleanup()
    document.body.innerHTML = ''
  })

  it('moves focus across rows with j/k and opens a page with 1-4', () => {
    const a = shortcuts()
    const focused = () => document.activeElement?.textContent
    press('j', 'KeyJ')
    expect(focused()).toBe('a')
    press('j', 'KeyJ')
    press('j', 'KeyJ')
    expect(focused()).toBe('b')
    press('k', 'KeyK')
    expect(focused()).toBe('a')
    press('3', 'Digit3')
    expect(a.openPage).toHaveBeenCalledWith(3)
    fireEvent.keyDown(document.body, { key: '#', code: 'Digit3', shiftKey: true })
    expect(a.openPage).toHaveBeenCalledOnce()
  })

  it.each([
    ['Digit4', '4', '4', 'openPage'],
    ['Slash', '/', '.', 'focusFilter'],
    ['KeyC', 'c', 'с', 'focusCrew'],
  ] as const)('runs %s from an English and a Russian keyboard', (code, en, ru, action) => {
    const a = shortcuts()
    press(en, code)
    press(ru, code)
    expect(a[action]).toHaveBeenCalledTimes(2)
  })

  it('acts once on a held page key and steps the rows with a held j', () => {
    const a = shortcuts()
    const again = (code: string, key: string) => fireEvent.keyDown(document.body, { code, key, repeat: true })
    expect([again('Digit1', '1'), again('Numpad1', '1'), again('KeyC', 'c')]).toEqual([false, false, false])
    for (const f of [a.openPage, a.focusCrew, a.blockKey]) expect(f).not.toHaveBeenCalled()
    again('KeyJ', 'j')
    again('KeyJ', 'j')
    expect(document.activeElement?.textContent).toBe('b')
  })

  it('hands a block the keys no page key takes, and Escape goes up instead of back', () => {
    const up = vi.fn()
    const a = shortcuts({ up })
    press(' ', 'Space')
    press('1', 'Digit1')
    expect(a.blockKey).toHaveBeenCalledOnce()
    const row = document.querySelector<HTMLElement>('[data-list-row]') ?? document.body
    press('Escape', 'Escape')
    press('Escape', 'Escape', row)
    press('Escape', 'Escape', document.getElementsByTagName('textarea')[0])
    expect(up).toHaveBeenCalledTimes(2)
    expect(a.back).not.toHaveBeenCalled()
  })

  it('leaves a field on Escape and takes a checkbox’s arrows on a page that asks for it', () => {
    const [up, leaveField] = [vi.fn(), vi.fn()]
    const a = shortcuts({ up, leaveField })
    const field = document.getElementsByTagName('textarea')[0]
    for (const ignored of [{ repeat: true }, { isComposing: true }, { keyCode: 229 }])
      for (const target of [field, document.body])
        fireEvent.keyDown(target, { key: 'Escape', code: 'Escape', ...ignored })
    for (const f of [leaveField, up, a.clearFilter]) expect(f).not.toHaveBeenCalled()
    press('Escape', 'Escape', field)
    expect(leaveField).toHaveBeenCalledWith(field)
    expect(up).not.toHaveBeenCalled()
    const box = document.body.appendChild(document.createElement('input'))
    box.type = 'checkbox'
    press(' ', 'Space', box)
    field.value = 'ab'
    field.setSelectionRange(1, 1)
    press('ArrowDown', 'ArrowDown', field)
    expect(a.blockKey).not.toHaveBeenCalled()
    press('ArrowDown', 'ArrowDown', box)
    expect(a.blockKey).toHaveBeenCalledOnce()
  })

  it('gives a desk its own keys and keeps 1-4', () => {
    const a = shortcuts()
    const desk = vi.fn()
    renderHook(() =>
      useDeskKeys(
        [
          { code: 'KeyJ', run: desk },
          { code: 'Slash', run: desk },
        ],
        true,
      ),
    )
    press('j', 'KeyJ')
    press('/', 'Slash')
    expect(desk).toHaveBeenCalledTimes(2)
    expect(document.activeElement).toBe(document.body)
    expect(a.focusFilter).not.toHaveBeenCalled()
    press('2', 'Digit2')
    expect(a.openPage).toHaveBeenCalledWith(2)
  })

  it('moves between block heads with Shift+J/K and follows the focused block’s open link on o', () => {
    shortcuts()
    const open = vi.fn((e: Event) => e.preventDefault())
    document
      .querySelector('main')
      ?.insertAdjacentHTML(
        'beforeend',
        '<section data-block-root><header><div data-block-head tabindex="-1">A</div><a data-block-open href="#/a">Open A</a></header>' +
          '<div data-block="fix">row</div></section>' +
          '<section data-block-root><header><button data-block-head>B</button></header></section>',
      )
    document.querySelector('[data-block-open]')?.addEventListener('click', open)
    const shift = (key: string, code: string) => fireEvent.keyDown(document.body, { key, code, shiftKey: true })
    const focused = () => document.activeElement?.textContent
    shift('J', 'KeyJ')
    expect(focused()).toBe('A')
    shift('J', 'KeyJ')
    expect(focused()).toBe('B')
    press('o', 'KeyO')
    expect(open).not.toHaveBeenCalled()
    shift('K', 'KeyK')
    expect(focused()).toBe('A')
    press('o', 'KeyO')
    press('щ', 'KeyO')
    expect(open).toHaveBeenCalledTimes(2)
    press('o', 'KeyO', document.getElementsByTagName('textarea')[0])
    expect(open).toHaveBeenCalledTimes(2)
    // In Bridge, which has a level up, `o` never opens.
    cleanup()
    shortcuts({ up: vi.fn() })
    press('o', 'KeyO')
    expect(open).toHaveBeenCalledTimes(2)
  })

  it('is silent in a text field and under a dialog, but `?` closes the key list', () => {
    const a = shortcuts({ keysOpen: true })
    const field = document.getElementsByTagName('textarea')[0]
    const silent = (target?: Element) => {
      for (const code of ['Digit1', 'KeyJ', 'KeyC', 'Space', 'ArrowDown']) press('x', code, target)
    }
    silent(field)
    document.body.insertAdjacentHTML('beforeend', '<div role="dialog"></div>')
    silent()
    press('Escape', 'Escape')
    for (const f of [a.openPage, a.back, a.focusCrew, a.blockKey]) expect(f).not.toHaveBeenCalled()
    expect(document.activeElement).toBe(document.body)
    for (const key of ['?', ',']) fireEvent.keyDown(document.body, { key, code: 'Slash', shiftKey: true })
    expect(a.toggleKeys).toHaveBeenCalledTimes(2)
  })

  it.each([
    ['from the body', false, false, 1],
    ['after another handler took Escape', true, false, 0],
    ['after it cleared the filter', false, true, 0],
  ])('goes back on Escape %s', (_, prevented, clears, times) => {
    const a = shortcuts({ clears })
    const taken = (e: Event) => e.preventDefault()
    if (prevented) document.addEventListener('keydown', taken)
    press('Escape')
    document.removeEventListener('keydown', taken)
    expect(a.back).toHaveBeenCalledTimes(times)
  })
})

describe('useFollowFocus', () => {
  it('exact show leaves part page', () => {
    follow(['task', 'K', 'part', '5'], board(2, 'task/K', true))
    expect(route.go).toHaveBeenCalledWith('task', 'K')
  })

  it('workspace follow keeps part page', () => {
    follow(['task', 'K', 'part', '5'], board(2))
    expect(route.go).not.toHaveBeenCalled()
  })

  it('exact show on same route stays', () => {
    follow(['task', 'K'], board(2, 'task/K', true))
    expect(route.go).not.toHaveBeenCalled()
  })
})
