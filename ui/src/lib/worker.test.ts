import { afterEach, describe, expect, it, vi } from 'vitest'

import source from '../../../app/internal/web/appfiles/sw.js?raw'
import { registerWorker } from './worker'

type Listener = (e: unknown) => void

function worker(net: () => Promise<Response>) {
  const on = new Map<string, Listener>()
  const self = { addEventListener: (name: string, f: Listener) => on.set(name, f), skipWaiting: vi.fn() }
  // eslint-disable-next-line @typescript-eslint/no-implied-eval -- runs the shipped worker against a fake self
  new Function('self', 'fetch', source)(self, net)
  return { on, self }
}

function asked(net: () => Promise<Response>, mode = 'navigate') {
  let answer: Promise<Response> | undefined
  worker(net).on.get('fetch')?.({ request: { mode }, respondWith: (r: Promise<Response>) => (answer = r) })
  return answer
}

const metas: HTMLMetaElement[] = []

afterEach(() => {
  for (const m of metas.splice(0)) m.remove()
  Reflect.deleteProperty(navigator, 'serviceWorker')
  vi.unstubAllEnvs()
})

describe('sw.js', () => {
  it('takes over at once', () => {
    const { on, self } = worker(async () => new Response())
    on.get('install')?.({})
    expect(self.skipWaiting).toHaveBeenCalled()
  })

  it.each([
    ['a rejected fetch', () => Promise.reject(new TypeError('offline'))],
    ['502', async () => new Response('', { status: 502 })],
    ['503', async () => new Response('', { status: 503 })],
    ['504', async () => new Response('', { status: 504 })],
  ])('answers %s with the offline screen', async (_, net) => {
    const r = await asked(net)
    expect(r?.headers.get('Content-Type')).toContain('text/html')
    const page = new DOMParser().parseFromString((await r?.text()) ?? '', 'text/html')
    expect(page.querySelector('svg')).not.toBeNull()
    expect(page.querySelector('a')?.getAttribute('href')).toBe('/patrol')
  })

  it.each([200, 403, 500])('keeps the network answer %d', async status => {
    const net = new Response('page', { status })
    expect(await asked(async () => net)).toBe(net)
  })

  it('leaves other requests alone', () => {
    expect(asked(async () => new Response(), 'cors')).toBeUndefined()
  })
})

describe('registerWorker', () => {
  const run = (phone: boolean) => {
    const register = vi.fn(async () => Promise.reject(new Error('refused')))
    Object.defineProperty(navigator, 'serviceWorker', { value: { register }, configurable: true })
    vi.stubEnv('DEV', false)
    if (phone)
      for (const [name, content] of [
        ['patrol-entry', 'tailnet'],
        ['patrol-token', 'tail-tok'],
      ])
        metas.push(document.head.appendChild(Object.assign(document.createElement('meta'), { name, content })))
    registerWorker()
    return register
  }

  it('registers on a paired phone over the whole page', () => {
    expect(run(true)).toHaveBeenCalledWith('/patrol/assets/app/sw.js', { scope: '/patrol' })
  })

  it('registers nothing elsewhere', () => {
    expect(run(false)).not.toHaveBeenCalled()
  })
})
