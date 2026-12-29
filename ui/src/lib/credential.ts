import { useSyncExternalStore } from 'react'

import { fixtureState } from '../fixtures/fixture'

const OPEN = '/patrol/api/open'
const KEPT = 'patrol:credential'

// The page needs a credential: the desktop's, a preview's with a key and the read-only view.
export const keyed = () => !!document.querySelector('meta[name="patrol-keyed"]')

// A preview page's localStorage is its tab's own; patrolStorage is the one its tabs share.
function storage(): Storage {
  const w: Window & { patrolStorage?: Storage } = window
  return w.patrolStorage ?? localStorage
}

// Holds the credential of a page whose storage is full or blocked.
let unkept = ''

function credential(): string {
  try {
    return storage().getItem(KEPT) ?? unkept
  } catch {
    return unkept
  }
}

function keep(got: string) {
  unkept = got
  try {
    storage().setItem(KEPT, got)
  } catch {
    /* unkept serves this load of the page */
  }
}

// Takes the one-time key out of the URL, the rest of it untouched.
function takeKey(): string {
  const parts = location.search.slice(1).split('&')
  const isKey = (p: string) => p === 'k' || p.startsWith('k=')
  const key = parts.find(isKey)
  if (key === undefined) return ''
  const rest = parts.filter(p => !isKey(p)).join('&')
  history.replaceState(history.state, '', location.pathname + (rest && '?' + rest) + location.hash)
  return key.slice(2)
}

// A failed trade leaves the kept credential, which may still be live.
async function trade(key: string) {
  const headers = new Headers({ 'Patrol-Key': key })
  const kept = credential()
  if (kept) headers.set('Patrol-Credential', kept)
  try {
    const r = await fetch(OPEN, { cache: 'no-store', headers })
    const got = r.ok ? (await r.text()).trim() : ''
    if (got) keep(got)
  } catch {
    /* patrol is not answering */
  }
}

const key = keyed() ? takeKey() : ''
const opened = key ? trade(key) : Promise.resolve()

let refusal = fixtureState() === 'refused' ? 'open the page from the patrol menu' : ''
const watchers = new Set<() => void>()
const admitted = new Set<() => void>()

const setRefusal = (text: string) => {
  refusal = text
  watchers.forEach(l => l())
}

// patrol's words when it refused this page's credential, else ''.
export const refused = () => refusal

const watch = (l: () => void) => {
  watchers.add(l)
  return () => {
    watchers.delete(l)
  }
}

export const useRefused = () => useSyncExternalStore(watch, refused)

// Calls l when another tab's credential ends the refusal.
export function onAdmitted(l: () => void): () => void {
  admitted.add(l)
  return () => {
    admitted.delete(l)
  }
}

addEventListener('storage', e => {
  if (e.key !== KEPT || !e.newValue || !refusal) return
  setRefusal('')
  admitted.forEach(l => l())
})

async function keyedFetch(path: string, init?: RequestInit): Promise<Response> {
  await opened
  const sent = credential()
  const headers = new Headers(init?.headers)
  if (sent && path.startsWith('/patrol/')) headers.set('Patrol-Credential', sent)
  const r = await fetch(path, { ...init, headers })
  // Another tab may have brought a new credential since.
  if (r.headers.has('Patrol-Refused') && credential() === sent)
    setRefusal((await r.clone().text()).trim() || 'patrol refused this page')
  return r
}

// fetch for patrol's routes, with the credential where the page needs one.
export function pageFetch(path: string, init?: RequestInit): Promise<Response> {
  if (keyed()) return keyedFetch(path, init)
  return init ? fetch(path, init) : fetch(path)
}
