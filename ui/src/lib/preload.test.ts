import { describe, expect, it, vi } from 'vitest'

import { installPreloadReload } from './preload'

function setup() {
  const target = new EventTarget()
  const store = new Map<string, string>()
  const reload = vi.fn()
  let t = 1_000_000
  installPreloadReload(
    {
      addEventListener: (type, listener) => target.addEventListener(type, listener),
      sessionStorage: {
        getItem: k => store.get(k) ?? null,
        setItem: (k, v) => void store.set(k, v),
      },
      location: { reload },
    },
    () => t,
  )
  const fail = () => {
    const e = new Event('vite:preloadError', { cancelable: true })
    target.dispatchEvent(e)
    return e
  }
  return { fail, reload, store, advance: (ms: number) => (t += ms) }
}

describe('installPreloadReload', () => {
  it('reloads once on the first failure', () => {
    const { fail, reload, store } = setup()
    const e = fail()
    expect(e.defaultPrevented).toBe(true)
    expect(reload).toHaveBeenCalledTimes(1)
    expect(store.get('preload:reloaded')).toBe('1000000')
  })

  it('lets a second failure inside the window through', () => {
    const { fail, reload, advance } = setup()
    fail()
    advance(2000)
    const e = fail()
    expect(e.defaultPrevented).toBe(false)
    expect(reload).toHaveBeenCalledTimes(1)
  })

  it('reloads again after the window', () => {
    const { fail, reload, advance } = setup()
    fail()
    advance(60_000)
    const e = fail()
    expect(e.defaultPrevented).toBe(true)
    expect(reload).toHaveBeenCalledTimes(2)
  })
})
