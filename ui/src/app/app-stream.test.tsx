import type { ReactNode } from 'react'

import { afterEach, describe, expect, it, vi } from 'vitest'

import type { LeaderCard } from '../api/web'
import type { ItemView } from '../lib/cards'

class FakeSource {
  static all: FakeSource[] = []
  static CLOSED = 2
  readyState = 1
  onmessage: ((ev: { data: string }) => void) | null = null
  onopen = null
  onerror: (() => void) | null = null
  private handlers = new Map<string, (ev: { data: string }) => void>()
  constructor() {
    FakeSource.all.push(this)
  }
  addEventListener(name: string, fn: (ev: { data: string }) => void) {
    this.handlers.set(name, fn)
  }
  close() {}
  emit(name: string, data: unknown) {
    const ev = { data: JSON.stringify(data) }
    if (name === 'message') this.onmessage?.(ev)
    else this.handlers.get(name)?.(ev)
  }
}

const card = (id: number, state: ItemView['state'], over: Partial<ItemView> = {}): ItemView => ({
  id,
  created: 1,
  updated: 1,
  kind: 'issue',
  category: 'bug',
  origin: 'user',
  title: 'T' + id,
  state,
  waiting: {},
  shape: { plan: true, review: 'none', rounds: 1, design: 'none', land: 'auto' },
  files: [],
  attempt: 1,
  ...over,
})

const steward = (cards: ItemView[]): LeaderCard => ({
  role: 'steward',
  name: 'Stewnick',
  intake: true,
  slots: 2,
  used: 1,
  busy: 1,
  cards,
})

const coding = { id: 1, item: 1, attempt: 1, step: 'code', round: 1, role: 'coder', started: 1, output: {} }
const CARDS = [card(1, 'working', { steps: [coding] }), card(2, 'groomed'), card(3, 'new'), card(4, 'done')]

const settle = () => new Promise(r => setTimeout(r, 30))
// Stream events already queued run before React's scheduled task: only microtasks pass between them.
const microtasks = async () => {
  for (let k = 0; k < 5; k++) await Promise.resolve()
}

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  history.replaceState(null, '', '/')
  FakeSource.all = []
})

describe('the Issues page on the live stream', () => {
  it('takes a burst of frames, identical ones included, with one commit each and no update loop', async () => {
    const fetched = vi.fn(async () => ({ json: async () => ({ ok: true, flash: '' }) }))
    vi.stubGlobal('fetch', fetched)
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
    vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', false)
    Element.prototype.scrollTo = () => {}
    vi.resetModules()
    history.replaceState(null, '', '/#/issues')
    const errors = vi.spyOn(console, 'error')
    const { Component, Profiler, createElement } = await import('react')
    const { createRoot } = await import('react-dom/client')
    const { App } = await import('./app-shell')
    // eslint-disable-next-line import-x/no-restricted-paths -- a preload names the module React.lazy imports
    await import('../features/issues/page')
    const { testBoard } = await import('../fixtures/test-board')
    const [src] = FakeSource.all

    let caught: unknown
    class Catch extends Component<{ children: ReactNode }, { failed: boolean }> {
      state = { failed: false }
      static getDerivedStateFromError() {
        return { failed: true }
      }
      componentDidCatch(e: unknown) {
        caught = e
      }
      render() {
        return this.state.failed ? null : this.props.children
      }
    }
    let commits = 0
    const host = document.createElement('div')
    document.body.append(host)
    const root = createRoot(host)
    root.render(
      createElement(
        Catch,
        null,
        createElement(Profiler, { id: 'page', onRender: () => commits++ }, createElement(App)),
      ),
    )

    const frame = (cards: ItemView[]) => testBoard({ routes: ['issues'], leaders: [steward(cards)] })
    const renamed = CARDS.map(c => (c.id === 2 ? { ...c, title: 'T2 renamed' } : c))
    for (const cards of [CARDS, CARDS, renamed]) {
      src.emit('message', frame(cards))
      await settle()
    }
    src.emit('patch', { set: { leaders: [steward(CARDS)] } })
    await settle()
    expect(host.querySelector('a[href*="/issue/1"]')).not.toBeNull()

    const before = commits
    const BURST = 60
    for (let n = 0; n < BURST; n++) {
      src.emit('message', frame(n % 2 ? renamed : CARDS))
      await microtasks()
    }
    await settle()

    const reports = fetched.mock.calls.filter(c => String(c).includes('page-error'))
    expect(reports).toEqual([])
    expect(caught).toBeUndefined()
    expect(errors).not.toHaveBeenCalled()
    expect(commits - before).toBeLessThanOrEqual(BURST * 2)
    root.unmount()
    host.remove()
  })
})
