import { routeOf } from '../lib/hash'
import { keepForEntry } from '../lib/history-store'
import { goHash } from '../lib/route'
import { goBack } from '../ui/page-head'
import { entryId } from './hooks'

// The desk pin a page was opened from, kept per history entry; `at` is its place among the pins, `wide` Pins widened.
export type PinOrigin = { route: string; id: number; at: number; wide: boolean }

const STORE = 'pin:'

let pending: PinOrigin | undefined

const pathOf = (hash: string) => routeOf(hash).join('/')

const keep = (origin: Kept) => {
  const entry = entryId()
  keepForEntry(entry, STORE + entry, JSON.stringify(origin))
}

// `own` marks the entry the pin itself opened, not a deeper one.
type Kept = PinOrigin & { own?: boolean }

const isOrigin = (x: unknown): x is Kept => !!x && typeof x === 'object' && 'route' in x && typeof x.route === 'string'

function kept(): Kept | undefined {
  const raw: unknown = JSON.parse(sessionStorage.getItem(STORE + entryId()) ?? 'null')
  return isOrigin(raw) ? raw : undefined
}

export function openFromPin(origin: PinOrigin) {
  goHash(origin.route)
  if (pathOf(location.hash) === pathOf(origin.route)) keep({ ...origin, own: true })
}

// A page that rewrites the pin's address in its own entry stays the pin's page.
if (typeof window !== 'undefined')
  addEventListener('hashchange', e => {
    const origin = kept()
    if (origin?.own && pathOf(new URL(e.oldURL).hash) === pathOf(origin.route))
      keep({ ...origin, route: location.hash })
  })

// The current entry's origin when `href` is its route.
export function pinOrigin(href: string): PinOrigin | undefined {
  const origin = kept()
  return origin && pathOf(origin.route) === pathOf(href) ? origin : undefined
}

// Runs `navigate` to `next`, marking the new entry when `next` is under the current one's pin route.
export function carryPinOrigin(next: string, navigate: () => void) {
  const origin = kept()
  navigate()
  if (!origin || pathOf(location.hash) !== pathOf(next)) return
  if ((pathOf(next) + '/').startsWith(pathOf(origin.route) + '/')) keep({ ...origin, own: false })
}

export function backToPin(origin: PinOrigin) {
  pending = origin
  const to = origin.wide ? '#/patrol/pins' : '#/patrol'
  if (!goBack(hash => pathOf(hash) === pathOf(to))) goHash(to)
}

export function takePinReturn(): PinOrigin | undefined {
  const origin = pending
  pending = undefined
  return origin
}
