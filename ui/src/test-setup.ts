import { afterEach, vi } from 'vitest'

import type { JsdomConsole } from './test-console'

declare const jsdom: { virtualConsole: JsdomConsole }

class ResizeObserverStub {
  observe() {}
  unobserve() {}
  disconnect() {}
}

class EventSourceStub {
  onmessage = null
  onerror = null
  addEventListener() {}
  close() {}
}

// A node-environment file loads neither the DOM stubs nor testing-library.
if (typeof window !== 'undefined') {
  const { cleanup, configure } = await import('@testing-library/react')
  const { dropNavigationNoise } = await import('./test-console')

  // Parallel lanes stretch waitFor and findBy* past their 1s default.
  configure({ asyncUtilTimeout: 10000 })

  dropNavigationNoise(jsdom.virtualConsole)

  vi.stubGlobal('ResizeObserver', ResizeObserverStub)
  // Set outright, so a test's unstubAllGlobals leaves the stream stub a hash change reopens.
  Reflect.set(globalThis, 'EventSource', EventSourceStub)
  // A render with no layout provider is Lookout, in a window that folds no hero; afterEach resets a test's size.
  const resetWindow = () => {
    Reflect.set(globalThis, 'innerWidth', 430)
    Reflect.set(globalThis, 'innerHeight', 800)
  }
  resetWindow()
  Element.prototype.scrollIntoView = () => {}
  HTMLCanvasElement.prototype.getContext = () => null

  const { resetFolds } = await import('./lib/fold')
  const { forgetPicks } = await import('./lib/desk-picks')
  afterEach(() => {
    cleanup()
    resetFolds()
    forgetPicks()
    resetWindow()
  })
}
