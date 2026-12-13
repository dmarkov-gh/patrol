import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { ForgetDevice, PairPage, PasskeyBlock, POLL_MS } from './pair'

const KEY = 'k3y-0f-the-pairing'

beforeEach(() => {
  vi.stubGlobal('matchMedia', () => ({ matches: false }))
})

afterEach(() => {
  cleanup()
  vi.useRealTimers()
  vi.unstubAllGlobals()
  history.replaceState(null, '', '/')
})

// fetch answering each path's queue in turn, the last answer repeating.
function answers(byPath: Record<string, object[]>) {
  return vi.fn(async (url: string, _init?: RequestInit) => {
    const q = byPath[url] ?? [{ ok: false, flash: 'no' }]
    return new Response(JSON.stringify(q.length > 1 ? q.shift() : q[0]))
  })
}

describe('PairPage', () => {
  it('drops the key from the URL, claims with it, shows the code and reloads once approved', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    history.replaceState(null, '', '/patrol#pair=' + KEY)
    const reload = vi.fn()
    const fetchMock = answers({
      '/patrol/api/remote/claim': [{ ok: true, code: '482913' }],
      '/patrol/api/remote/poll': [
        { ok: true, state: 'waiting' },
        { ok: true, state: 'approved' },
      ],
    })
    vi.stubGlobal('fetch', fetchMock)
    const { container } = render(<PairPage onPaired={reload} />)
    await waitFor(() => expect(container.querySelector('[data-pair-code]')?.textContent).toBe('482913'))
    expect(window.location.href).not.toContain(KEY)
    expect(new URLSearchParams(String(fetchMock.mock.calls[0][1]?.body)).get('key')).toBe(KEY)
    await act(async () => vi.advanceTimersByTimeAsync(2 * POLL_MS))
    await waitFor(() => expect(reload).toHaveBeenCalled())
    expect(fetchMock.mock.calls.map(([u]) => u)).toEqual([
      '/patrol/api/remote/claim',
      '/patrol/api/remote/poll',
      '/patrol/api/remote/poll',
    ])
  })

  it('says the link no longer works when the claim is gone', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    history.replaceState(null, '', '/patrol#pair=' + KEY)
    vi.stubGlobal(
      'fetch',
      answers({
        '/patrol/api/remote/claim': [{ ok: true, code: '482913' }],
        '/patrol/api/remote/poll': [{ ok: true, state: 'gone' }],
      }),
    )
    const { container } = render(<PairPage />)
    await waitFor(() => expect(container.querySelector('[data-pair-code]')).toBeTruthy())
    await act(async () => vi.advanceTimersByTimeAsync(POLL_MS))
    await waitFor(() => expect(container.querySelector('[data-pair-code]')).toBeNull())
    expect(container.querySelector('.text-fail')).toBeTruthy()
  })

  it('claims nothing without a key', () => {
    const fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)
    const { container } = render(<PairPage />)
    expect(container.querySelector('[data-pair-code]')).toBeNull()
    expect(fetchMock).not.toHaveBeenCalled()
  })
})

it.each([
  ['serve', 'Tailnet', 'Paired as alice@example.com'],
  ['lan', 'LAN', 'Paired over LAN'],
])('a phone on %s is sent to its own block and says what it is paired as', (transport, block, paired) => {
  const metas = Object.entries({
    'patrol-entry': 'tailnet',
    'patrol-transport': transport,
    'patrol-login': 'alice@example.com',
  }).map(([name, content]) => {
    const m = document.createElement('meta')
    m.name = name
    m.content = content
    document.head.append(m)
    return m
  })
  const unpaired = render(<PairPage />).container.textContent
  const end = render(<ForgetDevice />).container.textContent
  for (const m of metas) m.remove()
  expect(unpaired).toContain('in the ' + block + ' block')
  expect(end).toContain(paired)
})

it.each([
  ['serve', 'Tailnet'],
  ['lan', 'LAN'],
])('the app on the home screen without a device on %s names its block in the steps', (transport, block) => {
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(display-mode: standalone)' }))
  const m = document.createElement('meta')
  m.name = 'patrol-transport'
  m.content = transport
  document.head.append(m)
  const { container } = render(<PairPage />)
  m.remove()
  expect(container.querySelectorAll('ol li')).toHaveLength(3)
  expect(container.querySelector('ol li')?.textContent).toContain('in the ' + block + ' block')
})

describe('PasskeyBlock', () => {
  const metas: HTMLMetaElement[] = []
  const enter = (passkey: string) => {
    for (const [name, content] of [
      ['patrol-entry', 'tailnet'],
      ['patrol-passkey', passkey],
    ]) {
      const m = document.createElement('meta')
      m.name = name
      m.content = content
      document.head.append(m)
      metas.push(m)
    }
  }
  const closes = (seconds: number) => String(Math.floor(Date.now() / 1000) + seconds)

  afterEach(() => {
    for (const m of metas.splice(0)) m.remove()
  })

  it('offers the button while the registration is open, and only the way to pair again after it', () => {
    enter(closes(60))
    const open = render(<PasskeyBlock />)
    expect(screen.getByRole('button', { name: 'Add passkey' })).toBeTruthy()
    open.unmount()
    for (const m of metas.splice(0)) m.remove()
    enter(closes(-1))
    const { container } = render(<PasskeyBlock />)
    expect(container.querySelector('[data-passkey="late"]')).toBeTruthy()
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('draws nothing with a passkey or off the tailnet entry', () => {
    expect(render(<PasskeyBlock />).container.innerHTML).toBe('')
    enter('on')
    expect(render(<PasskeyBlock />).container.innerHTML).toBe('')
  })

  it('keeps the button and says why after a refusal', async () => {
    enter(closes(60))
    const added = vi.fn()
    vi.stubGlobal('fetch', answers({ '/patrol/api/remote/passkey/options': [{ ok: false, flash: 'too late' }] }))
    render(<PasskeyBlock onAdded={added} />)
    fireEvent.click(screen.getByRole('button', { name: 'Add passkey' }))
    expect((await screen.findByRole('alert')).textContent).toBe('too late')
    expect(screen.getByRole('button', { name: 'Add passkey' }).getAttribute('aria-disabled')).toBeNull()
    expect(added).not.toHaveBeenCalled()
  })
})
