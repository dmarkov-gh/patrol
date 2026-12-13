import { toast } from 'sonner'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import {
  addPasskey,
  answerAsk,
  answerTaskAsk,
  approvePairing,
  beaconWide,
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
  reportWide,
  run,
  sendAnswer,
  sendCommand,
  sendComment,
  sendIssue,
  sendTaskAnswer,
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
    expect(await reportWide('w', 'issues')).toBe(false)
    expect(held()).toEqual([])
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

  it('sends an opened command and both ask answers once with the tailnet page token', async () => {
    enter()
    const tok = document.createElement('meta')
    tok.name = 'patrol-token'
    tok.content = 'tail-tok'
    document.head.append(tok)
    const fetchMock = vi.fn(
      async (_url: string, _init?: RequestInit) => new Response(JSON.stringify({ ok: true, flash: '', id: 'b1-9' })),
    )
    vi.stubGlobal('fetch', fetchMock)
    try {
      expect(await sendCommand('delivery-read', { ids: [4] })).toMatchObject({ ok: true, id: 'b1-9' })
      expect(sentByMe('b1-9')).toBe(true)
      expect((await sendAnswer(17, 'Go', '')).ok).toBe(true)
      expect((await sendTaskAnswer('K-1', 9, '', 'yes')).ok).toBe(true)
      expect(fetchMock.mock.calls.map(([url]) => url)).toEqual([
        '/patrol/delivery-read',
        '/patrol/api/ask/17',
        '/patrol/api/task/K-1/ask/9',
      ])
      for (const [, init] of fetchMock.mock.calls)
        expect(new URLSearchParams(String(init?.body)).get('t')).toBe('tail-tok')
    } finally {
      tok.remove()
    }
  })

  it('refuses a closed command and a send with files without a fetch', async () => {
    enter()
    const fetchMock = reply(true)
    vi.stubGlobal('fetch', fetchMock)
    const file = new File(['x'], 'x.png', { type: 'image/png' })
    expect((await sendCommand('stage', { mr: MR })).ok).toBe(false)
    expect((await sendCommand('review-pick', { ids: [1] })).ok).toBe(false)
    expect(await answerAsk(1, 'ok', '', [file])).toBe(false)
    expect(await answerTaskAsk('K-1', 9, '', 'yes', [file])).toBe(false)
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('leaves nothing to send later of a press that never reached patrol', async () => {
    enter()
    vi.mocked(toast.error).mockClear()
    const fetchMock = vi.fn(async () => {
      throw new Error('Failed to fetch')
    })
    vi.stubGlobal('fetch', fetchMock)
    expect(await sendAnswer(17, 'Go', '')).toMatchObject({ ok: false, down: true })
    expect(await sendCommand('delivery-read', { ids: [4] })).toMatchObject({ ok: false, down: true })
    expect(toast.error).not.toHaveBeenCalled()
    expect(await run('delivery-read', { ids: [4] })).toBe(false)
    expect(await answerAsk(17, 'Go', '')).toBe(false)
    expect(sessionStorage.getItem('patrol:unsent')).toBeNull()
    await flushUnsent()
    expect(fetchMock).toHaveBeenCalledTimes(4)
  })

  it('sends no closed POST or beacon and holds nothing as unsent', async () => {
    enter()
    const unsent = [{ message: 'patrol not answering: /patrol/stage', detail: 'x' }]
    sessionStorage.setItem('patrol:unsent', JSON.stringify(unsent))
    const fetchMock = reply(true)
    const beacon = vi.fn(() => true)
    vi.stubGlobal('fetch', fetchMock)
    vi.stubGlobal('navigator', { ...navigator, sendBeacon: beacon })

    expect(await run('stage', { mr: MR })).toBe(false)
    expect(await reportWide('w', 'issues')).toBe(false)
    expect(await reportPage('issues')).toBe(false)
    await reportPageError('boom', 'detail')
    expect(beaconWide('w', 'issues')).toBe(false)
    await flushUnsent()

    expect(fetchMock).not.toHaveBeenCalled()
    expect(beacon).not.toHaveBeenCalled()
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
      const m = document.createElement('meta')
      m.name = 'patrol-passkey'
      m.content = 'on'
      document.head.append(m)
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
    const posted = (f: ReturnType<typeof patrol>) =>
      f.mock.calls.map(([url, init]) => [url, Object.fromEntries(new URLSearchParams(String(init?.body)))])
    const dismissed = () => Promise.reject(new DOMException('dismissed', 'NotAllowedError'))

    afterEach(() => {
      document.querySelector('meta[name="patrol-passkey"]')?.remove()
      vi.unstubAllGlobals()
    })

    it.each([undefined, { shots: 'h1' }, { tree: 't1' }])('signs what the phone showed: %o', async seen => {
      phone()
      const fetchMock = patrol()
      vi.stubGlobal('fetch', fetchMock)
      const { get } = credentials(async () => signature)
      const done = sendAnswer(17, 'Go', 'yes', seen)
      // Safari counts the tap only when nothing was awaited ahead of the first fetch.
      expect(fetchMock).toHaveBeenCalledTimes(1)
      expect((await done).ok).toBe(true)
      const form = { t: '', key: 'Go', text: 'yes', ...seen }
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
      expect(await sendAnswer(17, 'Go', '')).toMatchObject({ ok: false, cancelled: true })
      credentials(() => Promise.reject(new Error('no key')))
      const failed = await sendAnswer(17, 'Go', '')
      expect(failed).toMatchObject({ ok: false, flash: expect.stringContaining('no key') })
      expect(failed.down).toBeUndefined()
      expect(posted(fetchMock).map(([url]) => url)).toEqual([BASE + 'challenge', BASE + 'challenge'])

      const refusing = patrol({ [BASE + 'challenge']: { ok: false, flash: 'no passkey' } })
      vi.stubGlobal('fetch', refusing)
      const { get } = credentials(async () => signature)
      expect(await sendAnswer(17, 'Go', '')).toEqual({ ok: false, flash: 'no passkey' })
      expect(refusing).toHaveBeenCalledTimes(1)
      expect(get).not.toHaveBeenCalled()
    })

    it('sends a read mark unsigned while the confirm window is open, and any other action signed', async () => {
      vi.useFakeTimers({ toFake: ['Date'] })
      phone()
      const read = '/patrol/delivery-read'
      const fetchMock = patrol()
      vi.stubGlobal('fetch', fetchMock)
      const { get } = credentials(async () => signature)
      const urls = () => {
        const list = posted(fetchMock).map(([url]) => url)
        fetchMock.mockClear()
        return list
      }
      const mark = () => sendCommand('delivery-read', { ids: [4] })
      try {
        await mark()
        expect(urls()).toEqual([BASE + 'challenge', read])

        fetchMock.mockImplementation(
          async () => new Response(JSON.stringify({ ok: true, flash: '' }), { headers: { 'Patrol-Confirm': '600' } }),
        )
        await sendAnswer(17, 'Go', '')
        expect(urls()).toEqual([BASE + 'challenge', '/patrol/api/ask/17'])
        get.mockClear()

        fetchMock.mockImplementation(patrol())
        expect((await mark()).ok).toBe(true)
        expect(posted(fetchMock)).toEqual([[read, { t: '', args: '{"ids":[4]}' }]])
        fetchMock.mockClear()
        await sendCommand('review-seen', { ids: [1] })
        await sendCommand('seen', { task: 'K-1', upto: 3 })
        expect(urls()).toEqual(['/patrol/review-seen', '/patrol/seen'])
        expect(get).not.toHaveBeenCalled()

        await sendAnswer(17, 'Go', '')
        await sendCommand('area-ask', { id: 4, answer: 'refused' })
        expect(urls()).toEqual([BASE + 'challenge', '/patrol/api/ask/17', BASE + 'challenge', '/patrol/area-ask'])
        expect(get).toHaveBeenCalledTimes(2)

        vi.setSystemTime(Date.now() + 600_000)
        await mark()
        expect(urls()).toEqual([BASE + 'challenge', read])
      } finally {
        vi.useRealTimers()
        keepConfirm(0)
      }
    })

    it('signs a read mark patrol refused because the window closed, and no other refusal', async () => {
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
        expect(await sendCommand('delivery-read', { ids: [4] })).toMatchObject({ ok: false, flash: 'no' })
        expect(limited).toHaveBeenCalledTimes(1)
        expect(get).not.toHaveBeenCalled()

        const closed = refusing('0')
        vi.stubGlobal('fetch', closed)
        expect((await sendCommand('delivery-read', { ids: [4] })).ok).toBe(true)
        expect(posted(closed).map(([url]) => url)).toEqual([read, BASE + 'challenge', read])
        expect(get).toHaveBeenCalledTimes(1)

        closed.mockClear()
        await sendCommand('delivery-read', { ids: [4] })
        expect(posted(closed).map(([url]) => url)).toEqual([BASE + 'challenge', read])
      } finally {
        keepConfirm(0)
      }
    })

    it('signs a new issue and a comment even while the confirm window is open', async () => {
      phone()
      const filing = '/patrol/api/issue/new'
      const comment = '/patrol/api/issue/7/comment'
      const fetchMock = patrol({ [filing]: { ok: true, flash: '', issue: 96 } })
      vi.stubGlobal('fetch', fetchMock)
      const { get } = credentials(async () => signature)
      try {
        keepConfirm(600)
        expect(await sendIssue('bug', 'Title\nbody')).toMatchObject({ ok: true, issue: 96 })
        expect((await sendComment(7, 'more')).ok).toBe(true)
        expect(posted(fetchMock)).toEqual([
          [BASE + 'challenge', { t: '', kind: 'bug', text: 'Title\nbody', passkey_path: filing }],
          [filing, expect.objectContaining({ kind: 'bug', text: 'Title\nbody', passkey_signature: ab('signed') })],
          [BASE + 'challenge', { t: '', text: 'more', passkey_path: comment }],
          [comment, expect.objectContaining({ text: 'more', passkey_signature: ab('signed') })],
        ])
        expect(get).toHaveBeenCalledTimes(2)

        fetchMock.mockClear()
        const file = new File(['x'], 'x.png', { type: 'image/png' })
        expect(await newIssue('bug', 'text', [file])).toBe(false)
        expect(await commentIssue(7, 'text', [file])).toBe(false)
        expect(await commentTask('K-1', 'text')).toBe(false)
        expect(fetchMock).not.toHaveBeenCalled()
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
