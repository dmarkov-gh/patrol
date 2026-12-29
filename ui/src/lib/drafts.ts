import { setPersistent } from './store'

const DB = 'patrol-drafts'
const STORE = 'files'

// A draft is best-effort: every IndexedDB failure resolves as if the store were empty.
function open(): Promise<IDBDatabase | null> {
  if (typeof indexedDB === 'undefined') return Promise.resolve(null)
  return new Promise(resolve => {
    try {
      const req = indexedDB.open(DB, 1)
      req.onupgradeneeded = () => req.result.createObjectStore(STORE)
      req.onsuccess = () => resolve(req.result)
      req.onerror = () => resolve(null)
      req.onblocked = () => resolve(null)
    } catch {
      resolve(null)
    }
  })
}

async function withStore<T>(mode: IDBTransactionMode, fallback: T, op: (s: IDBObjectStore) => IDBRequest): Promise<T> {
  const db = await open()
  if (!db) return fallback
  return new Promise<T>(resolve => {
    try {
      const tx = db.transaction(STORE, mode)
      const req = op(tx.objectStore(STORE))
      tx.oncomplete = () => {
        db.close()
        resolve(req.result ?? fallback)
      }
      tx.onerror = tx.onabort = () => {
        db.close()
        resolve(fallback)
      }
    } catch {
      db.close()
      resolve(fallback)
    }
  })
}

/** Rebuilds a stored File in memory; null when its blob cannot be read. */
export async function detach(f: File): Promise<File | null> {
  try {
    return new File([await f.arrayBuffer()], f.name, { type: f.type })
  } catch {
    return null
  }
}

export async function loadFiles(key: string): Promise<File[]> {
  const got = await withStore<unknown>('readonly', [], s => s.get(key))
  if (!Array.isArray(got)) return []
  const copies = await Promise.all(got.filter((f): f is File => f instanceof File).map(detach))
  return copies.filter((f): f is File => f !== null)
}

export async function saveFiles(key: string, files: File[]): Promise<void> {
  await withStore('readwrite', undefined, s => (files.length ? s.put(files, key) : s.delete(key)))
}

const TEXT_PREFIX = 'patrol:draft:'
// A picked kind and an open form, kept beside the drafts.
const NOT_DRAFTS = new Set(['issue:new:picked', 'issue:new:kind', 'issue:open'])

const STATS_WAIT_MS = 2000

// How many drafts this browser holds and their bytes: a key's text and files count as one draft.
export async function draftStats(): Promise<{ count: number; bytes: number }> {
  const sizes = new Map<string, number>()
  const add = (key: string, bytes: number) => {
    if (!NOT_DRAFTS.has(key)) sizes.set(key, (sizes.get(key) ?? 0) + bytes)
  }
  try {
    const utf8 = new TextEncoder()
    for (let i = 0; i < localStorage.length; i++) {
      const k = localStorage.key(i)
      if (k?.startsWith(TEXT_PREFIX))
        add(k.slice(TEXT_PREFIX.length), utf8.encode(localStorage.getItem(k) ?? '').length)
    }
  } catch {
    // Blocked storage holds no text.
  }
  let keys: IDBRequest<IDBValidKey[]> | undefined
  const read = withStore<unknown[]>('readonly', [], s => {
    keys = s.getAllKeys()
    return s.getAll()
  })
  // An IndexedDB that never answers must not hold the Runtime reading.
  let timer: ReturnType<typeof setTimeout> | undefined
  const silent = new Promise<unknown[]>(resolve => (timer = setTimeout(resolve, STATS_WAIT_MS, [])))
  const values = await Promise.race([read, silent])
  clearTimeout(timer)
  values.forEach((files, i) => {
    const key = keys?.result[i]
    if (typeof key !== 'string' || !Array.isArray(files)) return
    add(
      key,
      files.reduce<number>((sum, f) => sum + (f instanceof File ? f.size : 0), 0),
    )
  })
  return { count: sizes.size, bytes: [...sizes.values()].reduce((a, b) => a + b, 0) }
}

export async function clearDraft(key: string): Promise<void> {
  setPersistent('draft:' + key, '')
  await withStore('readwrite', undefined, s => s.delete(key))
}
