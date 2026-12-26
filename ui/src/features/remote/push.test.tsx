import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { PairPage } from './pair'
import { PushBlock } from './push'

const KEY = 'vapid-public-key'
const ENDPOINT = 'https://web.push.apple.com/device'

const metas: HTMLMetaElement[] = []

function enter(tags: Record<string, string>) {
  for (const [name, content] of Object.entries(tags)) {
    const m = document.createElement('meta')
    m.name = name
    m.content = content
    document.head.append(m)
    metas.push(m)
  }
}

const paired = (push: 'on' | 'off', passkey = 'on') => ({
  'patrol-entry': 'tailnet',
  'patrol-transport': 'serve',
  'patrol-token': 'tail-tok',
  'patrol-passkey': passkey,
  'patrol-confirm': String(Math.floor(Date.now() / 1000) + 600),
  'patrol-push-key': KEY,
  'patrol-push': push,
})

const subscription = { toJSON: () => ({ endpoint: ENDPOINT, keys: { p256dh: 'point', auth: 'secret' } }) }

function phonePush(held: object | null = null) {
  const pm = { getSubscription: vi.fn(async () => held), subscribe: vi.fn(async () => subscription) }
  vi.stubGlobal('pushManager', pm)
  return pm
}

const answering = (...answers: object[]) =>
  vi.fn(async (_url: string, _init?: RequestInit) => {
    const a = answers.length > 1 ? answers.shift() : answers[0]
    return new Response(JSON.stringify(a))
  })

const posted = (f: ReturnType<typeof answering>) =>
  f.mock.calls.map(([url, init]) => ({ url, form: Object.fromEntries(new URLSearchParams(String(init?.body))) }))

const subscribePost = {
  url: '/patrol/api/remote/push/subscribe',
  form: { t: 'tail-tok', endpoint: ENDPOINT, p256dh: 'point', auth: 'secret' },
}

beforeEach(() => {
  vi.stubGlobal('matchMedia', () => ({ matches: false }))
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  for (const m of metas.splice(0)) m.remove()
  history.replaceState(null, '', '/')
})

describe('PushBlock', () => {
  it('draws nothing where patrol names no push key', () => {
    phonePush()
    enter({ 'patrol-entry': 'tailnet', 'patrol-transport': 'lan', 'patrol-token': 'tail-tok', 'patrol-passkey': 'on' })
    expect(render(<PushBlock />).container.innerHTML).toBe('')
  })

  it('names iOS 18.4 and the home screen on a phone without window.pushManager', () => {
    enter(paired('off'))
    const { container } = render(<PushBlock />)
    expect(container.textContent).toContain('iOS 18.4')
    expect(container.textContent).toContain('Home Screen')
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('subscribes with the key within the tap, posts the subscription and then sends a test', async () => {
    const pm = phonePush()
    const fetchMock = answering({ ok: true, flash: '' })
    vi.stubGlobal('fetch', fetchMock)
    enter(paired('off'))
    render(<PushBlock />)
    fireEvent.click(screen.getByRole('button', { name: 'Turn on notifications' }))
    expect(pm.subscribe).toHaveBeenCalledWith({ userVisibleOnly: true, applicationServerKey: KEY })
    fireEvent.click(await screen.findByRole('button', { name: 'Send a test' }))
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))
    expect(posted(fetchMock)).toEqual([subscribePost, { url: '/patrol/api/remote/push/test', form: { t: 'tail-tok' } }])
  })

  it('keeps the button after a failed post, and the next tap posts the same subscription', async () => {
    const pm = phonePush()
    const fetchMock = answering({ ok: false, flash: 'not now' }, { ok: true, flash: '' })
    vi.stubGlobal('fetch', fetchMock)
    enter(paired('off'))
    render(<PushBlock />)
    fireEvent.click(screen.getByRole('button', { name: 'Turn on notifications' }))
    expect((await screen.findByRole('alert')).textContent).toBe('not now')
    fireEvent.click(screen.getByRole('button', { name: 'Turn on notifications' }))
    await screen.findByRole('button', { name: 'Send a test' })
    expect(pm.subscribe).toHaveBeenCalledTimes(1)
    expect(posted(fetchMock)).toEqual([subscribePost, subscribePost])
  })

  it('keeps notifications on after it mounts again', async () => {
    phonePush()
    vi.stubGlobal('fetch', answering({ ok: true, flash: '' }))
    enter(paired('off'))
    const first = render(<PushBlock />)
    fireEvent.click(screen.getByRole('button', { name: 'Turn on notifications' }))
    await screen.findByRole('button', { name: 'Send a test' })
    first.unmount()
    const { container } = render(<PushBlock />)
    expect(container.querySelector('[data-push]')?.getAttribute('data-push')).toBe('on')
  })

  it('reuses the subscription the phone holds from before', async () => {
    const pm = phonePush(subscription)
    const fetchMock = answering({ ok: true, flash: '' })
    vi.stubGlobal('fetch', fetchMock)
    enter(paired('off'))
    render(<PushBlock />)
    await waitFor(() => expect(pm.getSubscription).toHaveResolved())
    fireEvent.click(screen.getByRole('button', { name: 'Turn on notifications' }))
    await screen.findByRole('button', { name: 'Send a test' })
    expect(pm.subscribe).not.toHaveBeenCalled()
    expect(posted(fetchMock)).toEqual([subscribePost])
  })

  it('says why after a denied permission and posts nothing', async () => {
    const pm = phonePush()
    pm.subscribe.mockRejectedValue(new DOMException('denied', 'NotAllowedError'))
    const fetchMock = answering({ ok: true })
    vi.stubGlobal('fetch', fetchMock)
    enter(paired('off'))
    render(<PushBlock />)
    fireEvent.click(screen.getByRole('button', { name: 'Turn on notifications' }))
    expect((await screen.findByRole('alert')).textContent).toContain('Settings')
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it.each(['on', 'off'] as const)('is inert without a passkey, notifications %s', push => {
    const pm = phonePush()
    enter(paired(push, '1'))
    render(<PushBlock />)
    const b = screen.getByRole('button')
    expect(b.getAttribute('aria-disabled')).toBe('true')
    expect(b.getAttribute('title')).toContain('passkey')
    fireEvent.click(b)
    expect(pm.subscribe).not.toHaveBeenCalled()
  })
})

describe('PairPage opened by a notification', () => {
  const reopened = (url: string) => {
    history.replaceState(null, '', url)
    vi.stubGlobal('fetch', answering({ ok: false, flash: 'gone' }))
    const reopen = vi.fn()
    const page = render(<PairPage onReopen={reopen} />)
    page.rerender(<PairPage onReopen={path => reopen(path)} />)
    return reopen.mock.calls
  }

  it('opens the plain page once, without the query and the fragment', () => {
    expect(reopened('/patrol?from=push&x=1#/issues')).toEqual([['/patrol']])
  })

  it('keeps the row across the retry', () => {
    expect(reopened('/patrol?from=push&row=12')).toEqual([['/patrol']])
    expect(sessionStorage.getItem('patrol:push-row')).toBe('12')
    sessionStorage.clear()
  })

  it.each(['/patrol', '/patrol?from=push#pair=k3y', '/patrol?from=qr'])('stays on %s', url => {
    expect(reopened(url)).toEqual([])
  })
})

it('has one service worker, registered in one place, with no push and no cache', () => {
  const sources = {
    ...import.meta.glob<string>(['../../**/*.{ts,tsx}', '!../../**/*.test.{ts,tsx}'], {
      query: '?raw',
      import: 'default',
      eager: true,
    }),
    ...import.meta.glob<string>(['../../../index.html', '../../../../app/internal/web/appfiles/manifest.webmanifest'], {
      query: '?raw',
      import: 'default',
      eager: true,
    }),
  }
  expect(Object.keys(sources).filter(f => /index\.html$|webmanifest$/.test(f))).toHaveLength(2)
  expect(Object.keys(sources).length).toBeGreaterThan(100)
  const using = Object.entries(sources).filter(([, src]) => /serviceWorker|service_worker/.test(src))
  expect(using.map(([file]) => file)).toEqual(['../../lib/worker.ts'])
  const [sw] = Object.values(
    import.meta.glob<string>('../../../../app/internal/web/appfiles/sw.js', {
      query: '?raw',
      import: 'default',
      eager: true,
    }),
  )
  expect(sw).toContain("addEventListener('fetch'")
  expect(sw).not.toMatch(/\bcaches\b|'push'|notification/i)
})
