// @vitest-environment node
import { expect, test, vi } from 'vitest'

import { dropNavigationNoise, type JsdomConsole } from './test-console'

test('drops only the navigation jsdomError', () => {
  const first = vi.fn()
  const second = vi.fn()
  let listeners = [first, second]
  const vc: JsdomConsole = {
    listeners: () => [...listeners],
    removeAllListeners: () => {
      listeners = []
    },
    on: (_, listener) => {
      listeners.push(vi.fn(listener))
    },
  }

  dropNavigationNoise(vc)

  const other = new Error("Not implemented: HTMLFormElement's requestSubmit() method")
  const unhandled = new Error('Uncaught [Error: boom]')
  for (const error of [new Error('Not implemented: navigation to another Document'), other, unhandled])
    for (const listener of listeners) listener(error)

  for (const listener of [first, second]) expect(listener.mock.calls).toEqual([[other], [unhandled]])
})
