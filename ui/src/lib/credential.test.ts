import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const KEPT = 'patrol:credential'

type Sent = { path: string; headers: Headers }

function answerWith(answer: (path: string) => Response | Promise<Response>) {
  const sent: Sent[] = []
  vi.stubGlobal('fetch', async (path: string, init?: RequestInit) => {
    sent.push({ path, headers: new Headers(init?.headers) })
    return answer(path)
  })
  return sent
}

function load(url: string, keyed = true) {
  document.head.innerHTML = keyed ? '<meta name="patrol-keyed">' : ''
  history.replaceState(null, '', url)
  vi.resetModules()
  return import('./credential')
}

const refusal = () => new Response('open the page again\n', { status: 403, headers: { 'Patrol-Refused': '1' } })

describe('the page credential', () => {
  beforeEach(() => localStorage.clear())
  afterEach(() => {
    vi.unstubAllGlobals()
    document.head.innerHTML = ''
    history.replaceState(null, '', '/')
  })

  it('trades the key of the URL and holds every request for the answer', async () => {
    localStorage.setItem(KEPT, 'old')
    const sent = answerWith(path => new Response(path === '/patrol/api/open' ? 'new\n' : 'ok'))
    const { pageFetch } = await load('/patrol?in=cmux&k=once&bridge=a%2Fb#/tasks')
    expect(location.search + location.hash).toBe('?in=cmux&bridge=a%2Fb#/tasks')

    await pageFetch('/patrol/api/board', { headers: { Accept: 'application/json' } })
    await pageFetch('/other')
    expect(sent.map(s => [s.path, s.headers.get('Patrol-Key'), s.headers.get('Patrol-Credential')])).toEqual([
      ['/patrol/api/open', 'once', 'old'],
      ['/patrol/api/board', null, 'new'],
      ['/other', null, null],
    ])
    expect(sent[1].headers.get('Accept')).toBe('application/json')
    expect(localStorage.getItem(KEPT)).toBe('new')
  })

  it('keeps the stored credential when the key is refused', async () => {
    localStorage.setItem(KEPT, 'old')
    const sent = answerWith(path => (path === '/patrol/api/open' ? refusal() : new Response('ok')))
    const { pageFetch, refused } = await load('/patrol?k=spent')
    await pageFetch('/patrol/api/board')
    expect(sent[1].headers.get('Patrol-Credential')).toBe('old')
    expect(refused()).toBe('')
  })

  it('serves this load from memory when the storage is blocked', async () => {
    vi.stubGlobal('patrolStorage', {
      getItem: () => null,
      setItem: () => {
        throw new Error('blocked')
      },
    })
    const sent = answerWith(path => new Response(path === '/patrol/api/open' ? 'new' : 'ok'))
    const { pageFetch } = await load('/patrol?k=once')
    await pageFetch('/patrol/api/board')
    expect(sent[1].headers.get('Patrol-Credential')).toBe('new')
  })

  it('reports a refusal until another tab brings a credential', async () => {
    answerWith(refusal)
    const { onAdmitted, pageFetch, refused } = await load('/patrol')
    const admitted = vi.fn()
    onAdmitted(admitted)
    const r = await pageFetch('/patrol/api/board')
    expect(refused()).toBe('open the page again')
    expect(await r.text()).toBe('open the page again\n')

    dispatchEvent(new StorageEvent('storage', { key: 'other', newValue: 'x' }))
    expect(admitted).not.toHaveBeenCalled()
    dispatchEvent(new StorageEvent('storage', { key: KEPT, newValue: 'new' }))
    expect(refused()).toBe('')
    expect(admitted).toHaveBeenCalledTimes(1)
  })

  it('ignores a refusal of a credential another tab has replaced since', async () => {
    localStorage.setItem(KEPT, 'old')
    answerWith(() => {
      localStorage.setItem(KEPT, 'new')
      return refusal()
    })
    const { pageFetch, refused } = await load('/patrol')
    await pageFetch('/patrol/api/board')
    expect(refused()).toBe('')
  })

  it('leaves a page that needs no credential alone', async () => {
    localStorage.setItem(KEPT, 'old')
    const sent = answerWith(() => new Response('ok'))
    const { pageFetch } = await load('/patrol?k=once', false)
    await pageFetch('/patrol/api/board')
    expect(location.search).toBe('?k=once')
    expect(sent.map(s => [s.path, s.headers.get('Patrol-Credential')])).toEqual([['/patrol/api/board', null]])
  })
})
