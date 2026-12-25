import { act, renderHook } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { resetFolds, setFold, useFold } from './fold'

describe('fold store', () => {
  beforeEach(() => {
    localStorage.clear()
    resetFolds()
  })

  it('reads false for a fresh id', () => {
    const { result } = renderHook(() => useFold('fresh'))
    expect(result.current[0]).toBe(false)
  })

  it('reads false for a fresh id at Bridge width', () => {
    Reflect.set(globalThis, 'innerWidth', 1280)
    const { result } = renderHook(() => useFold('fresh'))
    expect(result.current[0]).toBe(false)
  })

  it('opens one id and stores nothing', () => {
    const { result } = renderHook(() => useFold('a'))
    const other = renderHook(() => useFold('b'))
    act(() => setFold('a', true))
    expect(result.current[0]).toBe(true)
    expect(other.result.current[0]).toBe(false)
    expect(localStorage.length).toBe(0)
  })

  it('removes legacy fold keys at load and keeps the others', async () => {
    localStorage.setItem('patrol:fold:a', 'true')
    localStorage.setItem('patrol:other', 'x')
    vi.resetModules()
    await import('./fold')
    expect(localStorage.getItem('patrol:fold:a')).toBeNull()
    expect(localStorage.getItem('patrol:other')).toBe('x')
  })
})
