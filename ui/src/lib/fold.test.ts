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

  it('reads true for a fresh id in a wide tab, unless `initial` is false, and closes it untouched', () => {
    history.replaceState(null, '', '?wide')
    const { result } = renderHook(() => useFold('fresh'))
    const line = renderHook(() => useFold('line', false))
    expect(result.current[0]).toBe(true)
    expect(line.result.current[0]).toBe(false)
    act(() => setFold('fresh', false))
    expect(result.current[0]).toBe(false)
    history.replaceState(null, '', location.pathname)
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
