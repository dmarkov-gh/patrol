import { act, fireEvent, renderHook } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { usePullReload } from './pull'

const reconnect = vi.hoisted(() => vi.fn())
vi.mock('./store', () => ({ reconnect }))
const reload = vi.hoisted(() => vi.fn())
vi.mock('./entry', async load => ({ ...(await load<typeof import('./entry')>()), reloadPage: reload }))

const metas: HTMLMetaElement[] = []
let root: HTMLElement

beforeEach(() => {
  for (const [name, content] of [
    ['patrol-entry', 'tailnet'],
    ['patrol-token', 'tail-tok'],
  ]) {
    const m = document.head.appendChild(document.createElement('meta'))
    m.name = name
    m.content = content
    metas.push(m)
  }
  root = document.body.appendChild(document.createElement('main'))
  root.innerHTML = '<div id="box"><p id="text">t</p></div><textarea></textarea><div data-drag><i>pin</i></div>'
})

afterEach(() => {
  for (const m of metas.splice(0)) m.remove()
  root.remove()
  vi.restoreAllMocks()
  vi.clearAllMocks()
})

const at = (x: number, y: number) => ({ touches: [{ clientX: x, clientY: y }] })

function pull(el: Element, x: number, y: number) {
  act(() => {
    fireEvent.touchStart(el, at(0, 0))
    fireEvent.touchMove(el, at(x, y))
  })
}

const release = (el: Element) => act(() => void fireEvent.touchEnd(el, { touches: [] }))

function found(selector: string): Element {
  const el = document.querySelector(selector)
  if (!el) throw new Error('no ' + selector)
  return el
}

const text = () => found('#text')

function drawn(connected = true) {
  const ref = { current: root }
  return renderHook(() => usePullReload(ref, connected))
}

describe('usePullReload', () => {
  it('reloads on a release past the threshold, and not short of it', () => {
    const { result } = drawn()
    pull(text(), 0, 40)
    expect(result.current).toEqual({ progress: 0.5, reload: true })
    release(text())
    expect(reload).not.toHaveBeenCalled()
    pull(text(), 0, 120)
    expect(result.current.progress).toBe(1)
    release(text())
    expect(reload).toHaveBeenCalledTimes(1)
    expect(reconnect).not.toHaveBeenCalled()
    expect(result.current.progress).toBe(0)
  })

  it.each([
    ['patrol is lost', false, true],
    ['the phone is offline', true, false],
  ])('only reconnects while %s', (_, connected, online) => {
    vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(online)
    const { result } = drawn(connected)
    pull(text(), 0, 120)
    expect(result.current.reload).toBe(false)
    release(text())
    expect(reconnect).toHaveBeenCalledTimes(1)
    expect(reload).not.toHaveBeenCalled()
  })

  it.each([
    ['a scrolled box under the finger', '#box', text, 0, 120],
    ['a scrolled page', 'main', text, 0, 120],
    ['a text field', '', () => found('textarea'), 0, 120],
    ['a draggable widget', '', () => found('[data-drag] i'), 0, 120],
    ['a sideways swipe', '', text, 120, 90],
    ['a swipe up', '', text, 0, -120],
  ])('ignores %s', (_, scrolled, target, x, y) => {
    if (scrolled) found(scrolled).scrollTop = 5
    const { result } = drawn()
    pull(target(), x, y)
    expect(result.current.progress).toBe(0)
    release(target())
    expect(reload).not.toHaveBeenCalled()
  })

  it('drops the pull at a second finger', () => {
    const { result } = drawn()
    pull(text(), 0, 120)
    act(() => void fireEvent.touchStart(text(), { touches: [{}, {}] }))
    release(text())
    expect(result.current.progress).toBe(0)
    expect(reload).not.toHaveBeenCalled()
  })

  it('is off the phone', () => {
    for (const m of metas.splice(0)) m.remove()
    const { result } = drawn()
    pull(text(), 0, 120)
    release(text())
    expect(result.current.progress).toBe(0)
    expect(reload).not.toHaveBeenCalled()
  })
})
