import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
// @ts-expect-error -- the UI has no @types/node
import { createHash, webcrypto } from 'node:crypto'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { LANBlock } from './lan'
import { DesktopBlock, TailnetBlock } from './remote'

import type { LANStepView, LANView, RemoteView } from '../../sdk'

const qr = vi.hoisted((): { values: string[] } => ({ values: [] }))

vi.mock('qrcode.react', async load => {
  const real = await load<typeof import('qrcode.react')>()
  return {
    ...real,
    QRCodeSVG: (p: Parameters<typeof real.QRCodeSVG>[0]) => {
      qr.values.push(String(p.value))
      return <real.QRCodeSVG {...p} />
    },
  }
})

const ON = 'tailscale serve --bg --https=443 http://127.0.0.1:7306'
const OFF = 'tailscale serve --https=443 off'

afterEach(() => {
  cleanup()
  qr.values = []
  vi.unstubAllGlobals()
})

const view = (v: Partial<RemoteView>): RemoteView => ({
  state: 'running',
  enabled: true,
  host: 'phone-mac.example.ts.net',
  addr: '127.0.0.1:7306',
  serve: 'ok',
  on: ON,
  off: OFF,
  devices: [],
  pairing: { open: false },
  lan: { made: false, name_now: 'mac-studio.local', steps: [], entry: { on: false, state: 'off' } },
  ...v,
})

const ok = (extra: object = {}) =>
  vi.fn(async (_url: string, _init?: RequestInit) => new Response(JSON.stringify({ ok: true, flash: '', ...extra })))

const posted = (f: ReturnType<typeof ok>) =>
  f.mock.calls.map(([url, init]) => ({ url, form: Object.fromEntries(new URLSearchParams(String(init?.body))) }))

const KEY = 'k3y-0f-the-pairing'

const LATER = Math.floor(Date.now() / 1000) + 86_400

describe('TailnetBlock', () => {
  it('shows host, addr and only the off command when serve is ok', () => {
    const fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)
    const { container } = render(<TailnetBlock view={view({})} />)
    const text = container.textContent ?? ''
    expect(text).toContain('phone-mac.example.ts.net')
    expect(text).toContain('127.0.0.1:7306')
    expect(container.querySelector('[data-serve="ok"]')?.className).not.toContain('text-fail')
    expect(text).toContain(OFF)
    expect(text).not.toContain(ON)
    expect(text).toContain('No paired devices.')
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it.each([
    ['missing', undefined],
    ['elsewhere', 'http://127.0.0.1:3000'],
    ['funnel', undefined],
    ['unknown', undefined],
  ])('marks serve %s as a fault with the on command', (serve, target) => {
    const { container } = render(<TailnetBlock view={view({ serve, serve_target: target })} />)
    expect(container.querySelector(`[data-serve="${serve}"]`)?.className).toContain('text-fail')
    expect(container.textContent).toContain(ON)
    expect(container.textContent).not.toContain('tailnet only')
    if (target) expect(container.textContent).toContain(target)
  })

  it('still shows the off command while remote is off', () => {
    const off = view({ state: 'off', host: '', serve: undefined, lan: entryOn })
    const { container } = render(<TailnetBlock view={off} />)
    expect(container.textContent).toContain('The tailnet entry is off. Set remote.host')
    expect(container.textContent).toContain(OFF)
    expect(container.textContent).not.toContain(ON)
    expect(container.querySelector('[data-serve]')).toBeNull()
  })

  it('names a stopped Tailscale as why the entry is off, with Turn on', () => {
    const off = view({ state: 'off', enabled: false, off_reason: 'tailscale-stopped', serve: undefined })
    const { container } = render(<TailnetBlock view={off} />)
    expect(container.querySelector('[data-entry="off"]')?.textContent).toContain('Tailscale was stopped')
    expect(screen.getByRole('button', { name: 'Turn on' })).toBeTruthy()
  })

  it('Pair phone draws the QR of the answered URL, holding no title', async () => {
    const url = 'https://phone-mac.example.ts.net/patrol#pair=' + KEY
    const fetchMock = ok({ url, expires: Math.floor(Date.now() / 1000) + 120 })
    vi.stubGlobal('fetch', fetchMock)
    const { container, rerender } = render(<TailnetBlock view={view({})} />)
    fireEvent.click(screen.getByRole('button', { name: 'Pair phone' }))
    await waitFor(() => expect(fetchMock).toHaveBeenCalled())
    expect(posted(fetchMock).map(p => p.url)).toEqual(['/patrol/api/remote/pair'])
    rerender(<TailnetBlock view={view({ pairing: { open: true, expires: 1 } })} />)
    await waitFor(() => expect(container.querySelector('[data-pair-qr] svg')).toBeTruthy())
    expect(container.querySelector('[data-pair-qr] svg title')).toBeNull()
    expect(container.innerHTML).not.toContain(KEY)
    expect(screen.queryByRole('button', { name: 'Pair phone' })).toBeNull()
  })

  it('offers the page QR of a paired phone, not during a pairing', async () => {
    const d = { ...phoneOn(7, 'serve'), name: 'iPhone' }
    const page = 'https://phone-mac.example.ts.net/patrol'
    const { container, rerender } = render(<TailnetBlock view={view({ devices: [d] })} />)
    await waitFor(() => expect(container.querySelector('[data-pair-qr] svg')).toBeTruthy())
    expect(qr.values.at(-1)).toBe(page)
    expect(screen.getByRole('link', { name: page }).getAttribute('href')).toBe(page)
    expect(screen.getByRole('button', { name: 'Copy the text' })).toBeTruthy()
    for (const none of [
      view({ devices: [d], pairing: { open: true, expires: 1 } }),
      view({ devices: [{ ...d, kind: 'desktop' }] }),
      view({ devices: [d], host: '' }),
    ]) {
      rerender(<TailnetBlock view={none} />)
      expect(container.querySelector('[data-pair-qr]')).toBeNull()
    }
  })

  it('approves the claim with the typed code, and Cancel cancels', async () => {
    const fetchMock = ok()
    vi.stubGlobal('fetch', fetchMock)
    const claim = { id: 'c1', login: 'alice@example.com', node: '100.88.3.44', name: 'iPhone', at: 1 }
    const { container } = render(<TailnetBlock view={view({ pairing: { open: true, expires: 1, claim } })} />)
    expect(container.textContent).toContain('alice@example.com')
    expect(container.textContent).toContain('100.88.3.44')
    fireEvent.change(screen.getByRole('textbox', { name: 'Code the phone shows' }), { target: { value: '12 34 56' } })
    fireEvent.click(screen.getByRole('button', { name: 'Approve' }))
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))
    expect(posted(fetchMock).map(p => [p.url, p.form.claim, p.form.code])).toEqual([
      ['/patrol/api/remote/approve', 'c1', '123456'],
      ['/patrol/api/remote/cancel', undefined, undefined],
    ])
  })

  it('lists the devices and Forget posts the device id after its confirm', async () => {
    const fetchMock = ok()
    vi.stubGlobal('fetch', fetchMock)
    const d = {
      id: 7,
      kind: 'phone',
      name: 'iPhone',
      login: 'alice@example.com',
      node: '100.88.3.44',
      created: 1,
      last_seen: 2,
      until: LATER,
      passkey: true,
    }
    const { container, rerender } = render(<TailnetBlock view={view({ devices: [d] })} />)
    expect(container.textContent).toContain('100.88.3.44')
    expect(screen.getByText('passkey')).toBeTruthy()
    rerender(<TailnetBlock view={view({ devices: [{ ...d, passkey: false }] })} />)
    expect(screen.queryByText('passkey')).toBeNull()
    const forget = screen.getByRole('button', { name: 'Forget' })
    fireEvent.click(forget)
    expect(fetchMock).not.toHaveBeenCalled()
    fireEvent.click(forget)
    await waitFor(() => expect(fetchMock).toHaveBeenCalled())
    expect(posted(fetchMock)).toEqual([{ url: '/patrol/api/remote/forget', form: { t: '', id: '7' } }])
  })

  it('sends a test to a phone with notifications on, not to an expired one', async () => {
    const fetchMock = ok()
    vi.stubGlobal('fetch', fetchMock)
    const phones = [
      phoneOn(7, 'serve'),
      { ...phoneOn(8, 'serve'), push: true },
      { ...phoneOn(9, 'serve'), push: true, until: 1 },
    ]
    render(<TailnetBlock view={view({ devices: phones })} />)
    fireEvent.click(screen.getByRole('button', { name: 'Send a test' }))
    await waitFor(() => expect(fetchMock).toHaveBeenCalled())
    expect(posted(fetchMock)).toEqual([{ url: '/patrol/api/remote/push/test', form: { t: '', id: '8' } }])
  })

  it('on a phone a row Forget and Pair phone are inert with the Mac reason', () => {
    const fetchMock = ok()
    vi.stubGlobal('fetch', fetchMock)
    const meta = document.createElement('meta')
    meta.name = 'patrol-fixture'
    document.head.append(meta)
    history.replaceState(null, '', '/patrol?state=tailnet')
    try {
      render(<TailnetBlock view={view({ devices: [{ ...phoneOn(7, 'serve'), name: 'iPhone' }] })} />)
      for (const name of [/^Forget/, /^Pair phone/]) {
        const b = screen.getByRole('button', { name })
        expect([b.getAttribute('aria-disabled'), b.getAttribute('title')]).toEqual(['true', 'Do this on the Mac'])
        fireEvent.click(b)
      }
      expect(fetchMock).not.toHaveBeenCalled()
    } finally {
      meta.remove()
      history.replaceState(null, '', '/')
    }
  })

  it('lists a desktop device by its name and kind with Forget', async () => {
    const fetchMock = ok()
    vi.stubGlobal('fetch', fetchMock)
    const d = {
      id: 9,
      kind: 'desktop',
      name: 'Firefox',
      login: '',
      node: 'loopback',
      created: 1,
      last_seen: 2,
      until: LATER,
      passkey: false,
    }
    const tailnet = render(<TailnetBlock view={view({ devices: [d] })} />)
    expect(tailnet.container.textContent).not.toContain('Firefox')
    expect(tailnet.container.textContent).toContain('Devices 0')
    tailnet.unmount()
    const { container } = render(<DesktopBlock view={view({ devices: [d] })} />)
    expect(container.textContent).toContain('Firefox')
    expect(container.textContent).toContain('desktop')
    expect(container.textContent).not.toContain('passkey')
    expect(screen.queryByRole('button', { name: /^(Pair phone|Turn)/ })).toBeNull()
    const forget = screen.getByRole('button', { name: 'Forget' })
    fireEvent.click(forget)
    fireEvent.click(forget)
    await waitFor(() => expect(fetchMock).toHaveBeenCalled())
    expect(posted(fetchMock)).toEqual([{ url: '/patrol/api/remote/forget', form: { t: '', id: '9' } }])
  })

  it('draws the preview ?state=remote-failed over the served view', () => {
    const meta = document.createElement('meta')
    meta.name = 'patrol-fixture'
    document.head.appendChild(meta)
    history.replaceState(null, '', '/patrol?state=remote-failed')
    const { container } = render(<TailnetBlock view={view({ serve: 'elsewhere' })} />)
    meta.remove()
    history.replaceState(null, '', '/')
    expect(container.textContent).toContain('address already in use')
    expect(container.querySelector('.text-fail')?.textContent).toBe('failed')
    expect(container.querySelector('[data-serve]')).toBeNull()
  })

  it('Turn on posts only after its confirm; Turn off posts at once; no switch without a host', async () => {
    const fetchMock = ok()
    vi.stubGlobal('fetch', fetchMock)
    const { container, rerender } = render(<TailnetBlock view={view({ state: 'off', enabled: false })} />)
    const on = screen.getByRole('button', { name: 'Turn on' })
    fireEvent.click(on)
    expect(fetchMock).not.toHaveBeenCalled()
    expect(container.textContent).toContain('tailscale serve.')
    fireEvent.click(on)
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1))
    rerender(<TailnetBlock view={view({})} />)
    fireEvent.click(screen.getByRole('button', { name: 'Turn off' }))
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))
    expect(posted(fetchMock).map(p => p.url)).toEqual(['/patrol/remote-tailnet-on', '/patrol/remote-tailnet-off'])
    rerender(<TailnetBlock view={view({ state: 'off', host: '' })} />)
    expect(screen.queryByRole('button', { name: /^Turn/ })).toBeNull()
  })
})

const made: LANView = {
  made: true,
  name: 'mac-studio.local',
  ends: Math.floor(Date.now() / 1000) + 800 * 86_400,
  ca: btoa('der'),
  reveal: '/usr/bin/open -R /Users/alice/patrol/.run/remote-lan/ca.cer',
  steps: [],
  entry: { on: false, state: 'off' },
}

const ADDRESS = 'https://mac-studio.local:7443'
const entryOn: LANView = { ...made, entry: { on: true, state: 'running', address: ADDRESS, interface: 'en0' } }

const phoneOn = (id: number, transport: string): RemoteView['devices'][number] => ({
  id,
  kind: 'phone',
  transport,
  name: 'iPhone-' + transport,
  login: '',
  node: '192.168.1.' + id,
  created: 1,
  last_seen: 2,
  until: LATER,
  passkey: true,
})

const steps = (...outcomes: string[]): LANStepView[] =>
  outcomes.map((outcome, i) => ({
    step: ['tls', 'page', 'register', 'assert'][i] ?? '',
    outcome,
    error: outcome === 'failed' ? 'NotAllowedError: denied' : undefined,
    at: 1,
  }))

const sha256 = (text: string): string => createHash('sha256').update(text).digest('hex')

describe('LANBlock', () => {
  beforeEach(() => {
    vi.stubGlobal('crypto', webcrypto)
  })

  const states: [string, LANView, string[], string[]][] = [
    [
      'none',
      { made: false, name_now: 'mac-studio.local', steps: [], entry: { on: false, state: 'off' } },
      ['Make certificate'],
      ['Check the phone', 'Remove certificate', 'Download CA file'],
    ],
    ['made', made, ['Download CA file', 'Check the phone', 'Remove certificate'], ['Make certificate']],
    ['expiring', { ...made, expiring: true }, ['Check the phone', 'Remove certificate'], ['Make certificate']],
    [
      'renamed',
      { ...made, name_now: 'mac-studio-2.local' },
      ['Remove certificate'],
      ['Make certificate', 'Check the phone', 'Download CA file'],
    ],
  ]
  it.each(states)('%s offers its own actions', (name, lan, shown, hidden) => {
    const { container } = render(<LANBlock view={view({ lan })} />)
    for (const b of shown) expect(screen.getByRole('button', { name: b })).toBeTruthy()
    for (const b of hidden) expect(screen.queryByRole('button', { name: b })).toBeNull()
    expect(!!screen.queryByRole('alert')).toBe(name === 'renamed')
    expect(container.textContent?.includes('ends soon')).toBe(name === 'expiring')
    if (lan.reveal && name !== 'renamed') expect(container.textContent).toContain(lan.reveal)
  })

  it.each([
    ['passed', steps('ok', 'ok', 'ok', 'ok'), ['ok', 'ok', 'ok', 'ok']],
    ['failed', steps('ok', 'ok', 'failed'), ['ok', 'ok', 'failed', '']],
  ])('shows each step of a %s check', (name, ran, outcomes) => {
    const { container } = render(<LANBlock view={view({ lan: { ...made, steps: ran } })} />)
    const rows = [...container.querySelectorAll<HTMLElement>('[data-step]')]
    expect(rows.map(r => r.dataset.outcome)).toEqual(outcomes)
    expect(container.textContent?.includes('NotAllowedError: denied')).toBe(name === 'failed')
  })

  it('Check the phone posts only the digest of the key its QR holds', async () => {
    const fetchMock = ok()
    vi.stubGlobal('fetch', fetchMock)
    const { container, rerender } = render(<LANBlock view={view({ lan: made })} />)
    const button = screen.getByRole('button', { name: 'Check the phone' })
    await waitFor(() => expect(button.getAttribute('aria-disabled')).toBeNull())
    fireEvent.click(button)
    await waitFor(() => expect(fetchMock).toHaveBeenCalled())
    const sent = posted(fetchMock)
    const digest = /^\{"sha256":"([0-9a-f]{64})"\}$/.exec(sent[0]?.form.args ?? '')?.[1] ?? ''
    expect(sent).toEqual([{ url: '/patrol/remote-lan-check', form: { t: '', args: `{"sha256":"${digest}"}` } }])
    const origin = 'https://mac-studio.local:7443'
    const open = (sha: string) => view({ lan: { ...made, check: { origin, until: 9e8, sha256: sha } } })

    rerender(<LANBlock view={open('0'.repeat(64))} />)
    expect(container.querySelector('[data-pair-qr]')).toBeNull()
    expect(screen.getByRole('button', { name: 'Stop' })).toBeTruthy()

    rerender(<LANBlock view={open(digest)} />)
    await waitFor(() => expect(container.querySelector('[data-pair-qr] svg')).toBeTruthy())
    const [page, key = ''] = (qr.values.at(-1) ?? '').split('#')
    expect(page).toBe(origin + '/')
    expect(key.length).toBeGreaterThan(40)
    expect(sha256(key)).toBe(digest)
    expect(JSON.stringify(fetchMock.mock.calls.map(([url, init]) => [url, String(init?.body)]))).not.toContain(key)
    expect(container.innerHTML).not.toContain(key)
  })

  it('Remove posts only after its confirm, which names the profile on the phone', async () => {
    const fetchMock = ok()
    vi.stubGlobal('fetch', fetchMock)
    render(<LANBlock view={view({ lan: made })} />)
    const remove = screen.getByRole('button', { name: 'Remove certificate' })
    fireEvent.click(remove)
    expect(fetchMock).not.toHaveBeenCalled()
    expect(remove.getAttribute('aria-label')).toMatch(/profile.*phone/)
    fireEvent.click(remove)
    await waitFor(() => expect(fetchMock).toHaveBeenCalled())
    expect(JSON.stringify(posted(fetchMock))).toContain('remote-lan-remove')
  })

  it('Turn on posts only after its confirm, which names whom the port opens to; Turn off posts at once', async () => {
    const fetchMock = ok()
    vi.stubGlobal('fetch', fetchMock)
    const { container, rerender } = render(<LANBlock view={view({ lan: made })} />)
    const on = screen.getByRole('button', { name: 'Turn on' })
    expect(container.textContent).not.toContain('responsibility')
    expect(on.className).not.toMatch(/\bt-(you|fail)\b/)
    fireEvent.click(on)
    expect(on.className).toMatch(/\bt-you\b/)
    expect(fetchMock).not.toHaveBeenCalled()
    expect(container.textContent).toMatch(/home network, on your responsibility/)
    fireEvent.click(on)
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1))
    rerender(<LANBlock view={view({ lan: entryOn })} />)
    fireEvent.click(screen.getByRole('button', { name: 'Turn off' }))
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))
    expect(posted(fetchMock).map(p => p.url)).toEqual(['/patrol/remote-lan-on', '/patrol/remote-lan-off'])
  })

  const entries: [string, LANView['entry'], string][] = [
    ['off', { on: false, state: 'off' }, 'this Mac only'],
    ['running', entryOn.entry, ADDRESS],
    [
      'closed',
      { on: true, state: 'closed', why: 'this Mac is on another network' },
      'Closed: this Mac is on another network',
    ],
    ['failed', { on: true, state: 'failed', why: 'address already in use' }, 'address already in use'],
  ]
  it.each(entries)('a %s entry says its state, and only a running one pairs', (state, entry, text) => {
    vi.stubGlobal('fetch', ok())
    const { container } = render(<LANBlock view={view({ lan: { ...made, entry } })} />)
    expect(container.querySelector('[data-entry]')?.getAttribute('data-entry')).toBe(state)
    expect(container.textContent).toContain(text)
    expect(!!screen.queryByRole('button', { name: 'Pair phone' })).toBe(state === 'running')
    expect(!!screen.queryByRole('button', { name: 'Turn off' })).toBe(entry.on)
    const check = screen.getByRole('button', { name: /^Check the phone/ })
    if (entry.on) expect(check.getAttribute('aria-disabled')).toBe('true')
    expect(container.textContent?.includes('turn the entry off')).toBe(entry.on)
  })

  it('offers the page QR of a LAN phone while the entry runs, not during a pairing', async () => {
    const devices = [phoneOn(8, 'lan')]
    const page = ADDRESS + '/patrol'
    const { container, rerender } = render(<LANBlock view={view({ lan: entryOn, devices })} />)
    await waitFor(() => expect(container.querySelector('[data-pair-qr] svg')).toBeTruthy())
    expect(qr.values.at(-1)).toBe(page)
    expect(screen.getByRole('link', { name: page }).getAttribute('href')).toBe(page)
    for (const none of [
      view({ lan: entryOn, devices, pairing: { open: true, transport: 'serve', expires: 1 } }),
      view({ lan: entryOn, devices: [phoneOn(7, 'serve')] }),
      view({ lan: { ...entryOn, entry: { ...entryOn.entry, state: 'closed', address: undefined } }, devices }),
      view({ lan: made, devices }),
    ]) {
      rerender(<LANBlock view={none} />)
      expect(container.querySelector('[data-pair-qr]')).toBeNull()
    }
  })

  it('each block lists its own phones and draws its own pairing, which hides both Pair phone buttons', async () => {
    const fetchMock = ok({ url: ADDRESS + '/patrol#pair=' + KEY, expires: Math.floor(Date.now() / 1000) + 120 })
    vi.stubGlobal('fetch', fetchMock)
    const devices = [phoneOn(7, 'serve'), phoneOn(8, 'lan')]
    const lan = render(<LANBlock view={view({ lan: entryOn, devices })} />)
    const tailnet = render(<TailnetBlock view={view({ lan: entryOn, devices })} />)
    expect(lan.container.textContent).toContain('iPhone-lan')
    expect(lan.container.textContent).not.toContain('iPhone-serve')
    expect(tailnet.container.textContent).toContain('iPhone-serve')
    expect(tailnet.container.textContent).not.toContain('iPhone-lan')

    fireEvent.click(screen.getAllByRole('button', { name: 'Pair phone' })[0])
    await waitFor(() => expect(fetchMock).toHaveBeenCalled())
    expect(posted(fetchMock)[0].form.transport).toBe('lan')

    const draw = (pairing: RemoteView['pairing']) => {
      lan.rerender(<LANBlock view={view({ lan: entryOn, pairing })} />)
      tailnet.rerender(<TailnetBlock view={view({ lan: entryOn, pairing })} />)
    }
    draw({ open: true, transport: 'lan', expires: 1 })
    await waitFor(() => expect(lan.container.querySelector('[data-pair-qr] svg')).toBeTruthy())
    expect(qr.values.at(-1)).toBe(ADDRESS + '/patrol#pair=' + KEY)
    expect(tailnet.container.textContent).not.toContain('another tab')
    expect(screen.queryByRole('button', { name: 'Pair phone' })).toBeNull()

    const claim = { id: 'c2', login: '', node: '192.168.1.23', name: 'Mobile Safari', at: 1 }
    draw({ open: true, transport: 'lan', expires: 1, claim })
    expect(lan.container.textContent).toContain('Mobile Safari')
    expect(lan.container.textContent).toContain('192.168.1.23')
    expect(screen.getAllByRole('button', { name: /^Approve/ }).length).toBe(1)
    expect(tailnet.container.textContent).not.toContain('192.168.1.23')
  })

  it('marks an expired phone and draws no page QR for it', () => {
    const devices = [
      { ...phoneOn(7, 'serve'), until: 1 },
      { ...phoneOn(8, 'lan'), until: 1 },
    ]
    for (const Block of [TailnetBlock, LANBlock]) {
      const { container } = render(<Block view={view({ lan: entryOn, devices })} />)
      expect(screen.getByText('expired')).toBeTruthy()
      expect(container.querySelector('[data-pair-qr]')).toBeNull()
      cleanup()
    }
  })

  it('keeps the LAN phones and Turn off after a rename', () => {
    render(<LANBlock view={view({ lan: { ...entryOn, name_now: 'mac-2.local' }, devices: [phoneOn(8, 'lan')] })} />)
    expect(screen.getByRole('button', { name: 'Forget' })).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Turn off' })).toBeTruthy()
  })
})
