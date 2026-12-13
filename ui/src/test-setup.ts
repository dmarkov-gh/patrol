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
  Element.prototype.scrollIntoView = () => {}
  HTMLCanvasElement.prototype.getContext = () => null

  const { resetFolds } = await import('./lib/fold')
  afterEach(() => {
    cleanup()
    resetFolds()
  })
}
