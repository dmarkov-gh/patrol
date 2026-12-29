import { afterEach, describe, expect, it, vi } from 'vitest'

import { clearDraft, detach, draftStats, loadFiles, saveFiles } from './drafts'

afterEach(() => {
  localStorage.clear()
  vi.unstubAllGlobals()
})

// jsdom has no indexedDB: the reads of the drafts store over `entries`.
function stubIndexedDB(entries: [string, File[]][]) {
  const request = (result: unknown) => ({ result })
  const store = {
    getAllKeys: () => request(entries.map(([key]) => key)),
    getAll: () => request(entries.map(([, files]) => files)),
  }
  const db = {
    transaction: () => {
      const tx: { oncomplete?: () => void; objectStore: () => typeof store } = { objectStore: () => store }
      queueMicrotask(() => tx.oncomplete?.())
      return tx
    },
    close: () => undefined,
  }
  const open = () => {
    const req: { result: typeof db; onsuccess?: () => void } = { result: db }
    queueMicrotask(() => req.onsuccess?.())
    return req
  }
  return { open }
}

describe('draftStats', () => {
  it('counts each draft once with its bytes', async () => {
    localStorage.setItem('patrol:draft:a', '"héllo"')
    localStorage.setItem('patrol:draft:b', 'not json')
    localStorage.setItem('patrol:draft:issue:new:picked', '"bug"')
    localStorage.setItem('patrol:draft:issue:new:kind', '"bug"')
    localStorage.setItem('patrol:draft:issue:open', '{}')
    localStorage.setItem('patrol:theme', '"dark"')
    const file = (n: number) => new File(['x'.repeat(n)], 'f.txt')
    vi.stubGlobal(
      'indexedDB',
      stubIndexedDB([
        ['a', [file(10), file(5)]],
        ['only-files', [file(100)]],
      ]),
    )
    await expect(draftStats()).resolves.toEqual({ count: 3, bytes: 8 + 8 + 15 + 100 })
  })

  it('still counts text without indexedDB', async () => {
    localStorage.setItem('patrol:draft:a', '"héllo"')
    await expect(draftStats()).resolves.toEqual({ count: 1, bytes: 8 })
  })

  it('answers when indexedDB never does', async () => {
    vi.useFakeTimers()
    localStorage.setItem('patrol:draft:a', '"héllo"')
    vi.stubGlobal('indexedDB', { open: () => ({}) })
    const got = draftStats()
    await vi.advanceTimersByTimeAsync(2000)
    await expect(got).resolves.toEqual({ count: 1, bytes: 8 })
    vi.useRealTimers()
  })
})

describe('detach', () => {
  it('keeps name, type and bytes', async () => {
    const got = await detach(new File(['abc'], 'a.png', { type: 'image/png' }))
    expect(got?.name).toBe('a.png')
    expect(got?.type).toBe('image/png')
    expect(await got?.text()).toBe('abc')
  })

  it('gives null when the read fails', async () => {
    const f = new File(['abc'], 'a.png')
    f.arrayBuffer = () => Promise.reject(new Error('gone'))
    expect(await detach(f)).toBeNull()
  })
})

describe('drafts without indexedDB', () => {
  it('loads nothing and saves without throwing', async () => {
    expect(typeof indexedDB).toBe('undefined')
    await expect(loadFiles('a')).resolves.toEqual([])
    await expect(saveFiles('a', [new File(['x'], 'x.txt')])).resolves.toBeUndefined()
    await expect(loadFiles('a')).resolves.toEqual([])
  })

  it('clears the stored text', async () => {
    localStorage.setItem('patrol:draft:a', '"hello"')
    await clearDraft('a')
    expect(localStorage.getItem('patrol:draft:a')).toBeNull()
  })
})
