import { act, renderHook } from '@testing-library/react'
import { createElement, type ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import {
  PanelContext,
  setSearch,
  streamRoutes,
  useNarrow,
  usePageReport,
  usePanel,
  useWidth,
  useWindowWidth,
  WIDE_MIN,
} from './route'

const api = vi.hoisted(() => ({ run: vi.fn(async () => true), reportPage: vi.fn(async () => true) }))
vi.mock('./api', () => api)

beforeEach(() => {
  api.run.mockClear()
  api.reportPage.mockClear()
})

afterEach(() => {
  vi.unstubAllGlobals()
  history.replaceState(null, '', '/')
})

describe('useWidth', () => {
  it('caps at 430 in panel mode and leaves the window width to useWindowWidth', () => {
    vi.stubGlobal('innerWidth', 640)
    expect(renderHook(() => useWidth()).result.current).toBe(430)
    expect(renderHook(() => useWindowWidth()).result.current).toBe(640)
  })

  it('is the window width in a wide tab', () => {
    history.replaceState(null, '', '/?wide')
    vi.stubGlobal('innerWidth', 1200)
    expect(renderHook(() => useWidth()).result.current).toBe(1200)
  })

  it('is 430 at exactly 430 and the window width below it', () => {
    vi.stubGlobal('innerWidth', 430)
    expect(renderHook(() => useWidth()).result.current).toBe(430)
    vi.stubGlobal('innerWidth', 300)
    expect(renderHook(() => useWidth()).result.current).toBe(300)
  })

  it('follows a resize', () => {
    vi.stubGlobal('innerWidth', 300)
    const { result } = renderHook(() => useWindowWidth())
    vi.stubGlobal('innerWidth', 500)
    act(() => void dispatchEvent(new Event('resize')))
    expect(result.current).toBe(500)
  })
})

describe('PanelContext', () => {
  const wrap = (value: boolean) => ({
    wrapper: ({ children }: { children: ReactNode }) => createElement(PanelContext.Provider, { value }, children),
  })

  it('overrides `?wide` either way', () => {
    expect(renderHook(() => usePanel(), wrap(false)).result.current).toBe(false)
    history.replaceState(null, '', '/?wide')
    expect(renderHook(() => usePanel(), wrap(true)).result.current).toBe(true)
    expect(renderHook(() => usePanel()).result.current).toBe(false)
  })

  it('moves the width cap and the narrow target with it', () => {
    vi.stubGlobal('innerWidth', 900)
    expect(renderHook(() => useWidth(), wrap(true)).result.current).toBe(430)
    history.replaceState(null, '', '/?wide')
    vi.stubGlobal('innerWidth', 500)
    expect(renderHook(() => useNarrow(), wrap(true)).result.current).toBeUndefined()
    expect(renderHook(() => useNarrow(), wrap(false)).result.current).toEqual({ width: 500, target: WIDE_MIN })
  })
})

describe('setSearch', () => {
  it('keeps a bare flag bare and the hash intact', () => {
    history.replaceState(null, '', '/?wide#/team/designer/kit/rows#kit-rows-taskline')
    setSearch({ mode: 'wide+sidebar', item: 'Stage waits' })
    expect(location.search).toBe('?wide&mode=wide%2Bsidebar&item=Stage+waits')
    expect(location.hash).toBe('#/team/designer/kit/rows#kit-rows-taskline')
    setSearch({ mode: null, item: null })
    expect(location.search).toBe('?wide')
    setSearch({ wide: null })
    expect(location.search).toBe('')
  })
})

describe('useNarrow', () => {
  it('has target 430 in a panel and is undefined at 430 and above', () => {
    vi.stubGlobal('innerWidth', 400)
    expect(renderHook(() => useNarrow()).result.current).toEqual({ width: 400, target: 430 })
    vi.stubGlobal('innerWidth', 430)
    expect(renderHook(() => useNarrow()).result.current).toBeUndefined()
    vi.stubGlobal('innerWidth', 1000)
    expect(renderHook(() => useNarrow()).result.current).toBeUndefined()
  })

  it('has target WIDE_MIN in a wide tab', () => {
    history.replaceState(null, '', '/?wide')
    vi.stubGlobal('innerWidth', WIDE_MIN - 1)
    expect(renderHook(() => useNarrow()).result.current).toEqual({ width: 767, target: 768 })
    vi.stubGlobal('innerWidth', WIDE_MIN)
    expect(renderHook(() => useNarrow()).result.current).toBeUndefined()
  })

  it('follows a resize across the threshold', () => {
    history.replaceState(null, '', '/?wide')
    vi.stubGlobal('innerWidth', 1000)
    const { result } = renderHook(() => useNarrow())
    expect(result.current).toBeUndefined()
    vi.stubGlobal('innerWidth', 500)
    act(() => void dispatchEvent(new Event('resize')))
    expect(result.current).toEqual({ width: 500, target: 768 })
  })
})

describe('streamRoutes', () => {
  it.each([
    [[], ['tasks']],
    [['tasks'], ['tasks']],
    [['task', 'K-1', 'overview'], ['tasks']],
    [['issues'], ['issues']],
    [['issues', 'issue', '7'], ['issues']],
    [['reviews', '12'], ['reviews']],
    [['patrol'], ['patrol']],
    [
      ['patrol', 'feature', 'store', 'disk'],
      ['patrol', 'disk'],
    ],
    [['patrol', 'critters', 'guard'], ['patrol']],
    [['critters'], ['patrol']],
    [['team'], ['patrol']],
    [['patrol', 'feature', 'pocket', 'pocket'], ['pocket']],
  ])('maps %j to %j', (route, want) => {
    expect(streamRoutes(route)).toEqual(want)
  })
})

describe('usePageReport', () => {
  it('reports the route on mount and on every change', () => {
    const { rerender } = renderHook(({ r }) => usePageReport(r, true, 'tok'), { initialProps: { r: ['tasks'] } })
    expect(api.reportPage).toHaveBeenLastCalledWith('tasks')
    rerender({ r: ['task', 'K-1'] })
    expect(api.reportPage).toHaveBeenLastCalledWith('task/K-1')
    expect(api.reportPage).toHaveBeenCalledTimes(2)
  })

  it('reports an empty route as tasks', () => {
    renderHook(() => usePageReport([], true, 'tok'))
    expect(api.reportPage).toHaveBeenLastCalledWith('tasks')
  })

  it('sends nothing for a repeated path or when the gate is off', () => {
    const { rerender } = renderHook(({ r }) => usePageReport(r, true, 'tok'), { initialProps: { r: ['tasks'] } })
    rerender({ r: ['tasks'] })
    expect(api.reportPage).toHaveBeenCalledTimes(1)
    renderHook(() => usePageReport(['tasks'], false, 'tok'))
    expect(api.reportPage).toHaveBeenCalledTimes(1)
  })

  it('waits for the board, then reports again when its token changes', () => {
    const { rerender } = renderHook(({ t }) => usePageReport(['tasks'], true, t), { initialProps: { t: '' } })
    expect(api.reportPage).not.toHaveBeenCalled()
    rerender({ t: 'a' })
    expect(api.reportPage).toHaveBeenCalledTimes(1)
    rerender({ t: 'b' })
    expect(api.reportPage).toHaveBeenCalledTimes(2)
    expect(api.reportPage).toHaveBeenLastCalledWith('tasks')
  })

  it('does not go through run when the report fails', () => {
    api.reportPage.mockResolvedValueOnce(false)
    renderHook(() => usePageReport(['tasks'], true, 'tok'))
    expect(api.reportPage).toHaveBeenCalledTimes(1)
    expect(api.run).not.toHaveBeenCalled()
  })
})
