import { act, render, screen } from '@testing-library/react'
import { Profiler } from 'react'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../fixtures/test-board'
import { GONE_MS } from '../lib/board'

class FakeSource {
  static all: FakeSource[] = []
  onmessage: ((ev: { data: string }) => void) | null = null
  onopen: (() => void) | null = null
  onerror: (() => void) | null = null
  constructor(readonly url: string) {
    FakeSource.all.push(this)
  }
  addEventListener() {}
  close() {}
}

function stubBrowser() {
  vi.stubGlobal('EventSource', FakeSource)
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  )
  vi.stubGlobal('NavigateEvent', class extends Event {})
  vi.stubGlobal('navigation', new EventTarget())
  Element.prototype.scrollTo = () => {}
  history.replaceState(null, '', '/#/team/member')
}

// The app graph loads once, under real timers: the store opens its stream at import.
type Store = typeof import('../lib/store')
let store: Store
let App: typeof import('./app-shell').App

beforeAll(async () => {
  stubBrowser()
  store = await import('../lib/store')
  ;({ App } = await import('./app-shell'))
})

// The real store and App on a quiet stream: one board frame, then only the clock moves.
function openApp() {
  stubBrowser()
  store.reconnect()
  const renders = vi.fn()
  const view = render(
    <Profiler id="app" onRender={renders}>
      <App />
    </Profiler>,
  )
  const src = FakeSource.all[FakeSource.all.length - 1]
  const b = { ...testBoard(), routes: ['patrol'] }
  Reflect.deleteProperty(b, 'research')
  act(() => src.onmessage?.({ data: JSON.stringify(b) }))
  return { src, renders, view, STALE_MS: store.STALE_MS }
}

// Each case re-imports the whole app, which outlasts 30 s on a loaded machine.
describe('App on a quiet clock', { timeout: 120_000 }, () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date(2026, 0, 1, 12, 0))
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
    history.replaceState(null, '', '/')
    FakeSource.all = []
  })

  it('renders at most once in 3 s with no board change', () => {
    const { renders } = openApp()
    renders.mockClear()
    act(() => {
      vi.advanceTimersByTime(3000)
    })
    expect(renders.mock.calls.length).toBeLessThanOrEqual(1)
  })

  it('turns the pill stale at STALE_MS after the last frame, not before', () => {
    const { STALE_MS } = openApp()
    act(() => {
      vi.advanceTimersByTime(STALE_MS - 1)
    })
    expect(screen.queryByLabelText(/this page is stale/)).toBeNull()
    act(() => {
      vi.advanceTimersByTime(1)
    })
    expect(screen.getByLabelText(/this page is stale/)).toBeTruthy()
  })

  it('shows the down screen GONE_MS after the stream is lost, not before', () => {
    const { src } = openApp()
    act(() => src.onerror?.())
    act(() => {
      vi.advanceTimersByTime(GONE_MS - 1)
    })
    expect(screen.queryByText('patrol is not answering')).toBeNull()
    act(() => {
      vi.advanceTimersByTime(1)
    })
    expect(screen.getByText('patrol is not answering')).toBeTruthy()
  })
})
