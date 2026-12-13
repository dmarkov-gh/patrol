import { renderHook } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../fixtures/test-board'
import { useFollowFocus } from './hooks'

import type { Board } from '../lib/types'

const route = vi.hoisted(() => ({ go: vi.fn(), dropAnchor: vi.fn(), href: vi.fn(), useAnchor: vi.fn() }))
vi.mock('../lib/route', () => route)
vi.mock('../lib/api', () => ({ run: vi.fn() }))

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
