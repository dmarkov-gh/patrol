import { cleanup, fireEvent, renderHook } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../fixtures/test-board'
import { PUSH_ROW } from '../lib/entry'
import { BEAT_MS, usePresence } from './presence'
import { usePushRow } from './push-row'
import { moveGroups, OPEN_MOVES } from './your-move'

vi.mock('./your-move', async importOriginal => ({
  ...(await importOriginal<typeof import('./your-move')>()),
  moveGroups: vi.fn(),
}))

const board = testBoard()
const waiting = (rows: number[]) =>
  vi
    .mocked(moveGroups)
    .mockReturnValue([
      ['Files', [{ key: 'a', title: '', tone: 'you', icon: null, verb: '', meta: [], rows, to: '#/issues/issue/7' }]],
    ])

afterEach(() => {
  cleanup()
  vi.useRealTimers()
  vi.unstubAllGlobals()
  sessionStorage.clear()
  history.replaceState(null, '', '/')
})

describe('usePushRow', () => {
  it.each(['query', 'storage'])('lands on the row from the %s and posts nothing', from => {
    const fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)
    if (from === 'query') history.replaceState(null, '', '/patrol?from=push&row=12')
    else sessionStorage.setItem(PUSH_ROW, '12')
    waiting([12])
    renderHook(() => usePushRow(board))
    expect(location.hash).toBe('#/issues/issue/7')
    expect(location.search).not.toContain('row')
    expect(sessionStorage.getItem(PUSH_ROW)).toBeNull()
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('opens Your move for a row that is gone', () => {
    history.replaceState(null, '', '/patrol?row=13')
    waiting([12])
    const opened = vi.fn()
    addEventListener(OPEN_MOVES, opened)
    renderHook(() => usePushRow(board))
    removeEventListener(OPEN_MOVES, opened)
    expect(opened).toHaveBeenCalledTimes(1)
    expect(location.hash).toBe('')
  })
})

describe('usePresence', () => {
  it('beats on a move on a visible page, once per interval', () => {
    vi.useFakeTimers()
    const fetchMock = vi.fn(async () => new Response('{"ok":true}'))
    vi.stubGlobal('fetch', fetchMock)
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
    renderHook(() => usePresence(true))
    fireEvent.keyDown(document.body, { key: 'a' })
    expect(fetchMock).not.toHaveBeenCalled()
    visibility.mockReturnValue('visible')
    vi.advanceTimersByTime(BEAT_MS)
    expect(fetchMock).not.toHaveBeenCalled()
    fireEvent.pointerMove(document.body)
    fireEvent.keyDown(document.body, { key: 'a' })
    expect(fetchMock).toHaveBeenCalledTimes(1)
    vi.advanceTimersByTime(BEAT_MS)
    fireEvent.wheel(document.body)
    expect(fetchMock).toHaveBeenCalledTimes(2)
    visibility.mockRestore()
  })
})
