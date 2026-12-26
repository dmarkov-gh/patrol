import { act, renderHook } from '@testing-library/react'
import { createElement, type ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import {
  layoutOf,
  openWide,
  PanelContext,
  ROBOT_BELOW,
  setSearch,
  streamRoutes,
  useNarrow,
  usePageReport,
  usePanel,
  useWidth,
  useWindowWidth,
} from './route'

const api = vi.hoisted(() => ({
  run: vi.fn(async () => true),
  reportPage: vi.fn(async () => true),
  isDry: () => false,
}))
vi.mock('./api', () => api)

beforeEach(() => {
  api.run.mockClear()
  api.reportPage.mockClear()
})

afterEach(() => {
  vi.unstubAllGlobals()
  history.replaceState(null, '', '/')
})

const phoneMeta = () => {
  for (const [name, content] of [
    ['patrol-entry', 'tailnet'],
    ['patrol-transport', 'serve'],
    ['patrol-token', 'tok'],
  ]) {
    const meta = document.createElement('meta')
    meta.name = name
    meta.content = content
    document.head.append(meta)
  }
  return () => document.head.querySelectorAll('meta[name^="patrol-"]').forEach(m => m.remove())
}

describe('layoutOf', () => {
  it.each([
    [390, { kind: 'lookout' }],
    [1279, { kind: 'lookout' }],
    [1280, { kind: 'bridge' }],
    [2000, { kind: 'bridge' }],
  ])('maps %i to %j', (width, want) => {
    expect(layoutOf(width, false)).toEqual(want)
  })

  it('keeps a paired phone in Lookout', () => {
    expect(layoutOf(2000, true)).toEqual({ kind: 'lookout' })
  })
})

describe('usePanel', () => {
  it('follows the width, not `?bridge`', () => {
    history.replaceState(null, '', '/?bridge')
    vi.stubGlobal('innerWidth', 500)
    expect(renderHook(() => usePanel()).result.current).toBe(true)
    history.replaceState(null, '', '/')
    vi.stubGlobal('innerWidth', 1280)
    expect(renderHook(() => usePanel()).result.current).toBe(false)
  })

  it('is Lookout on a paired phone at any width', () => {
    const drop = phoneMeta()
    vi.stubGlobal('innerWidth', 1280)
    try {
      expect(renderHook(() => usePanel()).result.current).toBe(true)
    } finally {
      drop()
    }
  })
})

describe('useWidth', () => {
  it('is the window width with no cap', () => {
    vi.stubGlobal('innerWidth', 640)
    expect(renderHook(() => useWidth()).result.current).toBe(640)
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

  it('overrides the width either way', () => {
    vi.stubGlobal('innerWidth', 500)
    expect(renderHook(() => usePanel(), wrap(false)).result.current).toBe(false)
    vi.stubGlobal('innerWidth', 1280)
    expect(renderHook(() => usePanel(), wrap(true)).result.current).toBe(true)
  })

  it('caps the width at 430 when true and moves no robot screen', () => {
    vi.stubGlobal('innerWidth', 900)
    expect(renderHook(() => useWidth(), wrap(true)).result.current).toBe(430)
    expect(renderHook(() => useWidth(), wrap(false)).result.current).toBe(900)
    vi.stubGlobal('innerWidth', 500)
    expect(renderHook(() => useNarrow(), wrap(false)).result.current).toBeUndefined()
  })
})

describe('openWide', () => {
  it('switches to Bridge on the encoded route', () => {
    openWide('issues', 'issue', '7#issue-diff')
    expect(api.run).toHaveBeenCalledWith('bridge', { route: 'issues/issue/7%23issue-diff' })
  })

  it('goes in place in the Bridge tab', () => {
    history.replaceState(null, '', '/?in=cmux&bridge')
    try {
      openWide('issues', 'issue', '7')
      expect(api.run).not.toHaveBeenCalled()
      expect(location.hash).toBe('#/issues/issue/7')
    } finally {
      history.replaceState(null, '', '/')
    }
  })

  it('goes in place on a full phone', () => {
    const drop = phoneMeta()
    try {
      openWide('issues', 'issue', '7')
      expect(api.run).not.toHaveBeenCalled()
      expect(location.hash).toBe('#/issues/issue/7')
    } finally {
      drop()
    }
  })
})

describe('setSearch', () => {
  it('keeps a bare flag bare and the hash intact', () => {
    history.replaceState(null, '', '/?bridge#/team/designer/kit/rows#kit-rows-taskline')
    setSearch({ mode: 'wide+sidebar', item: 'Stage waits' })
    expect(location.search).toBe('?bridge&mode=wide%2Bsidebar&item=Stage+waits')
    expect(location.hash).toBe('#/team/designer/kit/rows#kit-rows-taskline')
    setSearch({ mode: null, item: null })
    expect(location.search).toBe('?bridge')
    setSearch({ bridge: null })
    expect(location.search).toBe('')
  })
})

describe('useNarrow', () => {
  it.each(['/', '/?bridge'])('has target 390 below 390 and none from 390 at %s', url => {
    history.replaceState(null, '', url)
    vi.stubGlobal('innerWidth', 389)
    expect(renderHook(() => useNarrow()).result.current).toEqual({ width: 389, target: ROBOT_BELOW })
    for (const w of [390, 500, 1279]) {
      vi.stubGlobal('innerWidth', w)
      expect(renderHook(() => useNarrow()).result.current).toBeUndefined()
    }
  })

  it('gives a paired phone none', () => {
    const drop = phoneMeta()
    vi.stubGlobal('innerWidth', 300)
    try {
      expect(renderHook(() => useNarrow()).result.current).toBeUndefined()
    } finally {
      drop()
    }
  })

  it('follows a resize across the threshold', () => {
    vi.stubGlobal('innerWidth', 1000)
    const { result } = renderHook(() => useNarrow())
    expect(result.current).toBeUndefined()
    vi.stubGlobal('innerWidth', 300)
    act(() => void dispatchEvent(new Event('resize')))
    expect(result.current).toEqual({ width: 300, target: 390 })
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
    [['patrol', 'feature', 'prompts', 'instructions'], ['patrol']],
    [['patrol', 'feature', 'app', 'settings'], ['patrol']],
    [['patrol', 'feature', 'app', 'config'], ['patrol']],
    [['patrol', 'feature', 'bus', 'deliveries'], ['patrol']],
    [['patrol', 'feature', 'bus', 'deliveries', 'planner'], ['patrol']],
    [['patrol', 'feature', 'bus', 'subscriptions'], ['patrol']],
    [['patrol', 'feature', 'events', 'events'], ['patrol']],
    [['patrol', 'feature', 'events', 'calls', 'status=failed'], ['patrol']],
    [['patrol', 'feature', 'store', 'job', 'sync', '7'], ['patrol']],
    [['patrol', 'feature', 'store', 'tab', 'access'], ['patrol']],
    [
      ['patrol', 'feature', 'repositories'],
      ['patrol', 'list'],
    ],
    [
      ['patrol', 'feature', 'repositories', 'list'],
      ['patrol', 'list'],
    ],
    [
      ['patrol', 'feature', 'repositories', 'list', 'g', 'app'],
      ['patrol', 'list'],
    ],
    [['patrol', 'critters', 'guard'], ['patrol']],
    [['critters'], ['patrol']],
    [['team'], ['patrol']],
  ])('maps %j to %j', (route, want) => {
    expect(streamRoutes(route)).toEqual(want)
  })

  it.each(['serve', 'lan'])('reads its own route on a paired %s phone at 390px, with no NarrowScreen', transport => {
    for (const [name, content] of [
      ['patrol-entry', 'tailnet'],
      ['patrol-transport', transport],
      ['patrol-token', 'tok'],
    ]) {
      const meta = document.createElement('meta')
      meta.name = name
      meta.content = content
      document.head.append(meta)
    }
    vi.stubGlobal('innerWidth', 390)
    try {
      expect(streamRoutes(['issues'])).toEqual(['issues'])
      expect(renderHook(() => useNarrow()).result.current).toBeUndefined()
    } finally {
      document.head.querySelectorAll('meta[name^="patrol-"]').forEach(m => m.remove())
    }
  })
})

describe('usePageReport', () => {
  it('reports the route on mount and on every change', () => {
    const { rerender } = renderHook(({ r }) => usePageReport(r, true, 'tok'), { initialProps: { r: ['tasks'] } })
    expect(api.reportPage).toHaveBeenLastCalledWith('tasks')
    rerender({ r: ['task', 'K-1'] })
    expect(api.reportPage).toHaveBeenLastCalledWith('task/K-1')
    expect(api.reportPage).toHaveBeenCalledTimes(2)
    rerender({ r: ['patrol', 'feature', 'events', 'calls', 'kind=git&target=a*b'] })
    expect(api.reportPage).toHaveBeenLastCalledWith('patrol/feature/events/calls/kind%3Dgit%26target%3Da%2Ab')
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
