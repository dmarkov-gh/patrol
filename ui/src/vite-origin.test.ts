import { describe, expect, it, vi } from 'vitest'

import { devHead, devProxy } from '../vite.config'

vi.mock('@tailwindcss/vite', () => ({ default: () => ({ name: 'tailwind-stub' }) }))

const BINARY = 'http://127.0.0.1:7379'
const PAGE = 'http://[::1]:7363'
const FOREIGN = 'http://evil.example:7363'

type Hook = (out: { setHeader: (k: string, v: string) => void }, req: { headers: Record<string, string> }) => void

// The Origin the target gets through the proxy entry `path`.
function sent(env: Record<string, string>, path: string, headers: Record<string, string>) {
  const { configure } = devProxy(env)[path]
  let hook: Hook | undefined
  const on = (event: string, h: Hook) => {
    if (event === 'proxyReq') hook = h
  }
  Reflect.apply(configure ?? vi.fn(), undefined, [{ on }, {}])
  const out = { ...headers }
  hook?.({ setHeader: (k, v) => (out[k.toLowerCase()] = v) }, { headers })
  return out.origin
}

const PATHS = ['/patrol/api', '/patrol/theme.css', '^/patrol/[a-z-]+$']

describe('devHead', () => {
  it('adds the fixture meta only with PATROL_URL', () => {
    const html = '<head></head>'
    const link = '<link rel="stylesheet" href="/patrol/theme.css">'
    expect(devHead({ PATROL_URL: BINARY }, html)).toBe(
      `<head><meta name="patrol-fixture" content="live">${link}</head>`,
    )
    expect(devHead({}, html)).toBe(`<head>${link}</head>`)
  })
})

describe('devProxy', () => {
  it('covers every entry, with the preview or the real patrol as the target', () => {
    expect(Object.keys(devProxy({}))).toEqual(PATHS)
    for (const path of PATHS) {
      expect(devProxy({ PATROL_URL: BINARY })[path]).toMatchObject({ target: BINARY, changeOrigin: true })
      expect(devProxy({})[path].target).toBe('http://127.0.0.1:7307')
    }
  })

  it.each(PATHS)('sends the target’s own Origin on %s for the live page alone', path => {
    const env = { PATROL_URL: BINARY + '/patrol', PATROL_DEV_ORIGIN: PAGE }
    expect(sent(env, path, { origin: PAGE, host: '[::1]:7363' })).toBe(BINARY)
    expect(sent(env, path, { origin: FOREIGN, host: 'evil.example:7363' })).toBe(FOREIGN)
    expect(sent(env, path, { origin: 'http://[::1]:7364', host: '[::1]:7363' })).toBe('http://[::1]:7364')
    expect(sent(env, path, { host: '[::1]:7363' })).toBeUndefined()
  })

  it.each(PATHS)('rewrites no Origin on %s without both addresses', path => {
    expect(sent({ PATROL_DEV_ORIGIN: PAGE }, path, { origin: PAGE })).toBe(PAGE)
    expect(sent({ PATROL_URL: BINARY }, path, { origin: PAGE })).toBe(PAGE)
  })
})
