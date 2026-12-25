import { toast } from 'sonner'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import {
  addPasskey,
  answerAsk,
  answerTaskAsk,
  approvePairing,
  claimPairing,
  commentIssue,
  commentTask,
  flushUnsent,
  forgetDevice,
  getCard,
  isDry,
  newIssue,
  pollPairing,
  startPairing,
  POST_TIMEOUT_MS,
  postFindings,
  rejectInstruction,
  reportPage,
  reportPageError,
  run,
  sentByMe,
} from './api'
import { keepConfirm } from './entry'

vi.mock('sonner', () => ({ toast: { error: vi.fn(), success: vi.fn() } }))

const MR = 'https://git.example/g/r/-/merge_requests/1'

const reply = (ok: boolean, flash = '') => vi.fn(async () => new Response(JSON.stringify({ ok, flash })))

describe('run', () => {
  beforeEach(() => {
    vi.mocked(toast.error).mockClear()
  })

  it('toasts a plain error without an action', async () => {
    vi.stubGlobal('fetch', reply(false, 'boom'))
    expect(await run('stage', { mr: MR })).toBe(false)
    expect(toast.error).toHaveBeenCalledWith('boom')
  })

  it('posts the args as JSON and keeps the id patrol gave the command', async () => {
    const fetchMock = vi.fn(
      async (_url: string, _init?: RequestInit) => new Response(JSON.stringify({ ok: true, id: 'b1-7', flash: '' })),
    )
    vi.stubGlobal('fetch', fetchMock)
    expect(await run('merge', { mr: MR, sha: 'a'.repeat(40), minor: true })).toBe(true)
    expect(fetchMock.mock.calls[0]?.[0]).toBe('/patrol/merge')
    const body = new URLSearchParams(String(fetchMock.mock.calls[0]?.[1]?.body))
    expect(JSON.parse(body.get('args') ?? '')).toEqual({ mr: MR, sha: 'a'.repeat(40), minor: true })
    expect(sentByMe('b1-7')).toBe(true)
    expect(sentByMe('b1-8')).toBe(false)
  })
})

describe('?state=sent', () => {
  const fixtureMeta = () => {
    const m = document.createElement('meta')
    m.name = 'patrol-fixture'
    document.head.append(m)
  }

  afterEach(() => {
    document.querySelector('meta[name="patrol-fixture"]')?.remove()
    history.replaceState(null, '', '/')
  })

  it('answers ok to a fixture POST without fetch and still reads', async () => {
    fixtureMeta()
    history.replaceState(null, '', '/?state=sent')
    const fetchMock = vi.fn(async (_url: string) => new Response(JSON.stringify({ chats: [] })))
    vi.stubGlobal('fetch', fetchMock)
    expect(await answerAsk(1, 'ok', '')).toBe(true)
    expect(await postFindings('r', {}, [])).toBe(true)
    expect(await rejectInstruction(1, 'no')).toBe(true)
    expect(fetchMock).not.toHaveBeenCalled()
    expect(isDry()).toBe(false)
    await getCard('chats')
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it('posts on the real page', async () => {
    history.replaceState(null, '', '/?state=sent')
    const fetchMock = reply(true)
    vi.stubGlobal('fetch', fetchMock)
    expect(await answerAsk(1, 'ok', '')).toBe(true)
    expect(fetchMock).toHaveBeenCalledWith('/patrol/api/ask/1', expect.objectContaining({ method: 'POST' }))
  })
})

describe('the unsent queue', () => {
  const down = () =>
    vi.fn(async (_url: string, _init?: RequestInit) => {
      throw new Error('Failed to fetch')
    })
  const held = () => JSON.parse(sessionStorage.getItem('patrol:unsent') ?? '[]')

  beforeEach(() => {
    sessionStorage.clear()
    vi.mocked(toast.error).mockClear()
  })

  it('queues a press that failed to fetch once, flushes it as a page error and keeps one that fails again', async () => {
    vi.stubGlobal('fetch', down())
    expect(await run('stage', { mr: MR })).toBe(false)
    expect(await run('stage', { mr: MR })).toBe(false)
    expect(toast.error).toHaveBeenCalledTimes(2)
    expect(held()).toEqual([
      { message: 'patrol not answering: /patrol/stage', detail: expect.stringContaining('patrol not answering') },
    ])

    await flushUnsent()
    expect(held()).toHaveLength(1)

    const fetchMock = reply(true)
    vi.stubGlobal('fetch', fetchMock)
    await flushUnsent()
    expect(fetchMock).toHaveBeenCalledWith('/patrol/api/page-error', expect.objectContaining({ method: 'POST' }))
    expect(held()).toEqual([])
  })

  it('does not queue a silent post', async () => {
    vi.stubGlobal('fetch', down())
    await reportPageError('boom', 'detail')
    expect(held()).toEqual([])
  })
})

describe('the read-only view', () => {
  it('refuses a press with a toast and sends nothing', async () => {
    const entry = document.createElement('meta')
    entry.name = 'patrol-entry'
    entry.content = 'view'
    document.head.append(entry)
    vi.mocked(toast.error).mockClear()
    const fetchMock = reply(true)
    vi.stubGlobal('fetch', fetchMock)
    try {
      expect(await run('stage', { mr: MR })).toBe(false)
      expect(toast.error).toHaveBeenCalledTimes(1)
      expect(await answerAsk(1, 'ok', '')).toBe(false)
      expect(await reportPage('issues')).toBe(false)
      expect(fetchMock).not.toHaveBeenCalled()
    } finally {
      entry.remove()
    }
  })
})

describe('the tailnet entry', () => {
  afterEach(() => {
    document.querySelector('meta[name="patrol-entry"]')?.remove()
    sessionStorage.clear()
  })

  const enter = () => {
    const m = document.createElement('meta')
    m.name = 'patrol-entry'
    m.content = 'tailnet'
    document.head.append(m)
  }

  const passkey = () => {
    const m = document.createElement('meta')
    m.name = 'patrol-passkey'
    m.content = 'on'
    document.head.append(m)
  }

  it('sends a command, both ask answers and an issue with the tailnet page token in the confirm window', async () => {
    enter()
    passkey()
    const tok = document.createElement('meta')
    tok.name = 'patrol-token'
    tok.content = 'tail-tok'
    document.head.append(tok)
    const fetchMock = vi.fn(
      async (_url: string, _init?: RequestInit) => new Response(JSON.stringify({ ok: true, flash: '', id: 'b1-9' })),
    )
    vi.stubGlobal('fetch', fetchMock)
    try {
      keepConfirm(600)
      expect(await run('delivery-read', { ids: [4] })).toBe(true)
      expect(sentByMe('b1-9')).toBe(true)
      expect(await answerAsk(17, 'Go', '')).toBe(true)
      expect(await answerTaskAsk('K-1', 9, '', 'yes')).toBe(true)
      expect(await run('stage', { mr: MR })).toBe(true)
      expect(fetchMock.mock.calls.map(([url]) => url)).toEqual([
        '/patrol/delivery-read',
        '/patrol/api/ask/17',
        '/patrol/api/task/K-1/ask/9',
        '/patrol/stage',
      ])
      for (const [, init] of fetchMock.mock.calls)
        expect(new URLSearchParams(String(init?.body)).get('t')).toBe('tail-tok')
    } finally {
      keepConfirm(0)
      tok.remove()
      document.querySelector('meta[name="patrol-passkey"]')?.remove()
    }
  })

  it('refuses a Mac-only command, and any action without a passkey, without a fetch', async () => {
    enter()
    const fetchMock = reply(true)
    vi.stubGlobal('fetch', fetchMock)
    const file = new File(['x'], 'x.png', { type: 'image/png' })
    expect(await run('remote-lan-on')).toBe(false)
    expect(await run('delivery-read', { ids: [4] })).toBe(false)
    expect(await answerAsk(1, 'ok', '', [file])).toBe(false)
    expect(await newIssue('bug', 'text')).toBe(false)
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('leaves nothing to send later of a press that never reached patrol', async () => {
    enter()
    passkey()
    const fetchMock = vi.fn(async () => {
      throw new Error('Failed to fetch')
    })
    vi.stubGlobal('fetch', fetchMock)
    try {
      keepConfirm(600)
      expect(await run('delivery-read', { ids: [4] })).toBe(false)
      expect(await answerAsk(17, 'Go', '')).toBe(false)
      expect(sessionStorage.getItem('patrol:unsent')).toBeNull()
      await flushUnsent()
      expect(fetchMock).toHaveBeenCalledTimes(2)
    } finally {
      keepConfirm(0)
      document.querySelector('meta[name="patrol-passkey"]')?.remove()
    }
  })

  it('sends no Mac-only POST and holds nothing as unsent', async () => {
    enter()
    const unsent = [{ message: 'patrol not answering: /patrol/stage', detail: 'x' }]
    sessionStorage.setItem('patrol:unsent', JSON.stringify(unsent))
    const fetchMock = reply(true)
    vi.stubGlobal('fetch', fetchMock)

    expect(await run('remote-lan-on')).toBe(false)
    expect(await reportPage('issues')).toBe(false)
    await reportPageError('boom', 'detail')
    await flushUnsent()

    expect(fetchMock).not.toHaveBeenCalled()
    expect(JSON.parse(sessionStorage.getItem('patrol:unsent') ?? '[]')).toEqual(unsent)
  })

  it('sends the claim, the poll and forget, forget with the tailnet page token', async () => {
    const entry = document.createElement('meta')
    entry.name = 'patrol-entry'
    entry.content = 'tailnet'
    const tok = document.createElement('meta')
    tok.name = 'patrol-token'
    tok.content = 'tail-tok'
    document.head.append(entry, tok)
    const fetchMock = vi.fn(
      async (_url: string, _init?: RequestInit) =>
        new Response(JSON.stringify({ ok: true, flash: '', code: '123456', state: 'waiting' })),
    )
    vi.stubGlobal('fetch', fetchMock)
    try {
      expect(await claimPairing('k1')).toBe('123456')
      expect(await pollPairing()).toBe('waiting')
      expect(await forgetDevice()).toBe(true)
      expect(await startPairing('lan')).toBeNull()
      expect(await approvePairing('c', '123456')).toBe(false)
      expect(fetchMock.mock.calls.map(([url]) => url)).toEqual([
        '/patrol/api/remote/claim',
        '/patrol/api/remote/poll',
        '/patrol/api/remote/forget',
      ])
      expect(String(fetchMock.mock.calls[2][1]?.body)).toBe('t=tail-tok')
    } finally {
      tok.remove()
    }
  })

  describe('on a phone with a passkey', () => {
    const BASE = '/patrol/api/remote/passkey/'
    const bytes = (s: string) => new TextEncoder().encode(s).buffer
    const ab = (s: string) => btoa(s).replace(/=+$/, '')
    const signature = {
      id: 'cred',
      response: {
        clientDataJSON: bytes('client'),
        authenticatorData: bytes('auth'),
        signature: bytes('signed'),
      },
    }
    const made = {
      id: 'cred',
      response: {
        clientDataJSON: bytes('client'),
        getAuthenticatorData: () => bytes('auth'),
        getPublicKey: () => bytes('spki'),
        getPublicKeyAlgorithm: () => -7,
      },
    }
    const phone = () => {
      enter()
      passkey()
    }
    const credentials = (answer: () => Promise<object>) => {
      const calls = { get: vi.fn(answer), create: vi.fn(answer) }
      vi.stubGlobal('navigator', { ...navigator, credentials: calls })
      return calls
    }
    const patrol = (over: Record<string, object> = {}) =>
      vi.fn(async (url: string, _init?: RequestInit) => {
        const given = {
          ok: true,
          flash: '',
          challenge: ab('challenge'),
          rp: 'host',
          credential: ab('cred'),
          handle: ab('u'),
        }
        return new Response(JSON.stringify(over[url] ?? given))
      })
    const fields = (body: unknown) =>
      body instanceof FormData
        ? Object.fromEntries([...body].map(([k, v]) => [k, typeof v === 'string' ? v : v.name]))
        : Object.fromEntries(new URLSearchParams(String(body)))
    const posted = (f: ReturnType<typeof patrol>) => f.mock.calls.map(([url, init]) => [url, fields(init?.body)])
    const dismissed = () => Promise.reject(new DOMException('dismissed', 'NotAllowedError'))

    afterEach(() => {
      document.querySelector('meta[name="patrol-passkey"]')?.remove()
      vi.unstubAllGlobals()
    })

    it('signs an action outside the confirm window, its files going with the signed send', async () => {
      phone()
      const fetchMock = patrol()
      vi.stubGlobal('fetch', fetchMock)
      const { get } = credentials(async () => signature)
      const file = new File(['x'], 'x.png', { type: 'image/png' })
      const done = answerAsk(17, 'Go', 'yes', [file])
      // Safari counts the tap only when nothing was awaited ahead of the first fetch.
      expect(fetchMock).toHaveBeenCalledTimes(1)
      expect(await done).toBe(true)
      const form = { t: '', key: 'Go', text: 'yes' }
      expect(posted(fetchMock)).toEqual([
        [BASE + 'challenge', { ...form, passkey_path: '/patrol/api/ask/17' }],
        [
          '/patrol/api/ask/17',
          {
            ...form,
            passkey_credential: 'cred',
            passkey_client: ab('client'),
            passkey_auth: ab('auth'),
            passkey_signature: ab('signed'),
            image: 'x.png',
          },
        ],
      ])
      expect(get).toHaveBeenCalledWith({
        publicKey: expect.objectContaining({ rpId: 'host', userVerification: 'required' }),
      })
    })

    it('posts no action after a cancelled Face ID, a failed passkey or a refused challenge', async () => {
      phone()
      const fetchMock = patrol()
      vi.stubGlobal('fetch', fetchMock)
      credentials(dismissed)
      expect(await answerAsk(17, 'Go', '')).toBe(false)
      credentials(() => Promise.reject(new Error('no key')))
      expect(await answerAsk(17, 'Go', '')).toBe(false)
      expect(toast.error).toHaveBeenLastCalledWith(expect.stringContaining('no key'))
      expect(posted(fetchMock).map(([url]) => url)).toEqual([BASE + 'challenge', BASE + 'challenge'])

      const refusing = patrol({ [BASE + 'challenge']: { ok: false, flash: 'no passkey' } })
      vi.stubGlobal('fetch', refusing)
      const { get } = credentials(async () => signature)
      expect(await answerAsk(17, 'Go', '')).toBe(false)
      expect(refusing).toHaveBeenCalledTimes(1)
      expect(get).not.toHaveBeenCalled()
    })

    it('sends every action unsigned while the confirm window is open, and signs again once it ends', async () => {
      vi.useFakeTimers({ toFake: ['Date'] })
      phone()
      const read = '/patrol/delivery-read'
      const filing = '/patrol/api/issue/new'
      const fetchMock = patrol({ [filing]: { ok: true, flash: '', issue: 96 } })
      vi.stubGlobal('fetch', fetchMock)
      const { get } = credentials(async () => signature)
      const urls = () => {
        const list = posted(fetchMock).map(([url]) => url)
        fetchMock.mockClear()
        return list
      }
      const mark = () => run('delivery-read', { ids: [4] })
      const file = new File(['x'], 'x.png', { type: 'image/png' })
      try {
        await mark()
        expect(urls()).toEqual([BASE + 'challenge', read])

        fetchMock.mockImplementationOnce(
          async () => new Response(JSON.stringify({ ok: true, flash: '' }), { headers: { 'Patrol-Confirm': '600' } }),
        )
        await answerAsk(17, 'Go', '')
        expect(urls()).toEqual([BASE + 'challenge', '/patrol/api/ask/17'])
        get.mockClear()

        expect(await mark()).toBe(true)
        expect(posted(fetchMock)).toEqual([[read, { t: '', args: '{"ids":[4]}' }]])
        fetchMock.mockClear()
        await answerAsk(17, 'Go', '')
        await run('area-ask', { id: 4, answer: 'refused' })
        expect(await newIssue('bug', 'Title\nbody', [file])).toBe(96)
        expect(await commentIssue(7, 'more')).toBe(true)
        expect(await commentTask('K-1', 'text')).toBe(true)
        expect(urls()).toEqual([
          '/patrol/api/ask/17',
          '/patrol/area-ask',
          filing,
          '/patrol/api/issue/7/comment',
          '/patrol/api/task/K-1/comment',
        ])
        expect(get).not.toHaveBeenCalled()

        vi.setSystemTime(Date.now() + 600_000)
        await mark()
        expect(urls()).toEqual([BASE + 'challenge', read])
      } finally {
        vi.useRealTimers()
        keepConfirm(0)
      }
    })

    it('signs an action patrol refused because the window closed, and no other refusal', async () => {
      phone()
      const read = '/patrol/delivery-read'
      const refusing = (left: string) => {
        const answers = patrol()
        return vi.fn(async (url: string, init?: RequestInit) =>
          url === read && !String(init?.body).includes('passkey_')
            ? new Response(JSON.stringify({ ok: false, flash: 'no' }), { headers: { 'Patrol-Confirm': left } })
            : answers(url, init),
        )
      }
      const { get } = credentials(async () => signature)
      try {
        keepConfirm(600)
        const limited = refusing('500')
        vi.stubGlobal('fetch', limited)
        expect(await run('delivery-read', { ids: [4] })).toBe(false)
        expect(limited).toHaveBeenCalledTimes(1)
        expect(get).not.toHaveBeenCalled()

        const closed = refusing('0')
        vi.stubGlobal('fetch', closed)
        expect(await run('delivery-read', { ids: [4] })).toBe(true)
        expect(posted(closed).map(([url]) => url)).toEqual([read, BASE + 'challenge', read])
        expect(get).toHaveBeenCalledTimes(1)

        closed.mockClear()
        await run('delivery-read', { ids: [4] })
        expect(posted(closed).map(([url]) => url)).toEqual([BASE + 'challenge', read])
      } finally {
        keepConfirm(0)
      }
    })

    it('asks no Face ID to claim, poll or forget', async () => {
      phone()
      const fetchMock = patrol()
      vi.stubGlobal('fetch', fetchMock)
      const { get } = credentials(async () => signature)
      await claimPairing('k1')
      await pollPairing()
      await forgetDevice()
      expect(get).not.toHaveBeenCalled()
      expect(fetchMock).toHaveBeenCalledTimes(3)
    })

    it('registers the new passkey, and nothing when its creation is cancelled or gives no public key', async () => {
      phone()
      const fetchMock = patrol()
      vi.stubGlobal('fetch', fetchMock)
      const { create } = credentials(async () => made)
      expect((await addPasskey()).ok).toBe(true)
      expect(posted(fetchMock)).toEqual([
        [BASE + 'options', { t: '' }],
        [
          BASE + 'register',
          {
            t: '',
            passkey_credential: 'cred',
            passkey_client: ab('client'),
            passkey_auth: ab('auth'),
            passkey_key: ab('spki'),
            passkey_alg: '-7',
          },
        ],
      ])
      expect(create).toHaveBeenCalledWith({
        publicKey: expect.objectContaining({
          attestation: 'none',
          pubKeyCredParams: [{ type: 'public-key', alg: -7 }],
          authenticatorSelection: expect.objectContaining({ userVerification: 'required' }),
        }),
      })

      fetchMock.mockClear()
      credentials(dismissed)
      expect(await addPasskey()).toMatchObject({ ok: false, cancelled: true })
      credentials(async () => ({ ...made, response: { ...made.response, getPublicKey: () => null } }))
      expect((await addPasskey()).ok).toBe(false)
      expect(posted(fetchMock).map(([url]) => url)).toEqual([BASE + 'options', BASE + 'options'])
    })
  })
})

describe('a hung POST', () => {
  it('answers down once the timeout signal aborts', async () => {
    sessionStorage.clear()
    const ctl = new AbortController()
    const timeout = vi.spyOn(AbortSignal, 'timeout').mockReturnValue(ctl.signal)
    vi.stubGlobal(
      'fetch',
      vi.fn(
        (_url: string, init?: RequestInit) =>
          new Promise((_, reject) => {
            init?.signal?.addEventListener('abort', () => reject(new Error('timed out')))
          }),
      ),
    )
    const done = run('stage', { mr: MR })
    expect(timeout).toHaveBeenCalledWith(POST_TIMEOUT_MS)
    ctl.abort()
    expect(await done).toBe(false)
    expect(JSON.parse(sessionStorage.getItem('patrol:unsent') ?? '[]')).toHaveLength(1)
    timeout.mockRestore()
    sessionStorage.clear()
  })
})

describe('getCard', () => {
  it('fetches the keys of one card', async () => {
    const fetchMock = vi.fn(async (_url: string) => new Response(JSON.stringify({ chats: [] })))
    vi.stubGlobal('fetch', fetchMock)
    expect(await getCard('chats')).toEqual({ chats: [] })
    expect(fetchMock.mock.calls[0]?.[0]).toBe('/patrol/api/card/chats')
  })
})

describe('reportPage', () => {
  it('posts the route to /patrol/page and swallows a refusal', async () => {
    const fetchMock = vi.fn(
      async (_url: string, _init?: RequestInit) =>
        new Response(JSON.stringify({ ok: false, flash: 'the page was stale' })),
    )
    vi.stubGlobal('fetch', fetchMock)
    vi.mocked(toast.error).mockClear()
    expect(await reportPage('task/K-1')).toBe(false)
    expect(fetchMock).toHaveBeenCalledWith('/patrol/page', expect.objectContaining({ method: 'POST' }))
    const body = String(fetchMock.mock.calls[0]?.[1]?.body)
    expect(JSON.parse(new URLSearchParams(body).get('args') ?? '')).toEqual({ route: 'task/K-1' })
    expect(toast.error).not.toHaveBeenCalled()
  })
})
