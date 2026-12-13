import { act, cleanup, renderHook } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { dropLocks, useHeld } from './held'

const board = vi.hoisted(() => ({ change: (_b: unknown) => {} }))
vi.mock('../lib/store', async orig => ({
  ...(await orig<typeof import('../lib/store')>()),
  watchBoard: (l: (b: unknown) => void) => {
    board.change = l
    return () => {}
  },
}))

describe('useHeld in ?state=sent', () => {
  afterEach(() => {
    cleanup()
    dropLocks('ask:')
    document.querySelector('meta[name="patrol-fixture"]')?.remove()
    history.replaceState(null, '', '/')
  })

  it('stays held on a board change without calling over', async () => {
    const m = document.createElement('meta')
    m.name = 'patrol-fixture'
    document.head.append(m)
    history.replaceState(null, '', '/?state=sent')
    const over = vi.fn(async () => true)
    const { result } = renderHook(() => useHeld(1))
    await act(() => result.current.send(async () => true, undefined, over))
    await act(async () => board.change({ commands: [] }))
    expect(over).not.toHaveBeenCalled()
    expect(result.current.held).toBe(true)
  })
})
