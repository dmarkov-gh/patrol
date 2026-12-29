import { useSyncExternalStore } from 'react'

import { fixtureState } from '../fixtures/fixture'

// The preview states that show a paired phone, and the passkey each has.
const PAIRED_FIXTURES = new Map<string, PasskeyState>([
  ['tailnet', 'on'],
  ['tailnet-lan', 'on'],
  ['passkey-cancel', 'on'],
  ['confirm-open', 'on'],
  ['passkey-add', 'add'],
  ['passkey-late', 'late'],
  ['installed', 'on'],
  ['push-off', 'on'],
  ['push-on', 'on'],
  ['push-none', 'on'],
  ['phone-outdated', 'on'],
  ['phone-gone', 'on'],
])

// The preview states that draw the page as the app on the home screen.
const INSTALLED_FIXTURES = ['installed', 'pair-installed', 'phone-outdated', 'phone-gone']

export const installedFixture = () => INSTALLED_FIXTURES.includes(fixtureState() ?? '')

// The page runs as the app added to the home screen.
export const installed = () => installedFixture() || matchMedia('(display-mode: standalone)').matches

const pairedFixture = () => PAIRED_FIXTURES.get(fixtureState() ?? '')

const meta = (name: string) => document.querySelector(`meta[name="${name}"]`)?.getAttribute('content')

// The preview shows the page of a phone that is not paired yet.
export const pairFixture = () => ['pair', 'pair-lan', 'pair-installed'].includes(fixtureState() ?? '')

// The page came in on an entry for a phone: patrol's head tag says so, or a fixture state of a phone.
export const onTailnet = () => meta('patrol-entry') === 'tailnet' || !!pairedFixture() || pairFixture()

// The page is the read-only view a chat opens: patrol refuses its posts.
export const onView = () => meta('patrol-entry') === 'view'

// How a phone reaches patrol: through tailscale serve, or over the home network.
export type Transport = 'serve' | 'lan'

// The transport this phone's page came by.
export const entryTransport = (): Transport =>
  (meta('patrol-transport') ?? (fixtureState()?.endsWith('-lan') ? 'lan' : '')) === 'lan' ? 'lan' : 'serve'

// The page token patrol gives a paired device's page.
export const tailnetToken = () => meta('patrol-token') ?? (pairedFixture() ? 'fixture' : '')

// A paired phone, on either transport: it draws the full page.
export const fullPhone = () => onTailnet() && !!tailnetToken()

// The login a paired device is paired as, or its browser's name on the LAN.
export const tailnetLogin = () => meta('patrol-login') ?? (pairedFixture() ? 'alice@example.com' : '')

// Whether a paired phone has its passkey, may still add one or is too late for it; '' where the page knows of none.
export type PasskeyState = '' | 'on' | 'add' | 'late'

export function passkeyState(): PasskeyState {
  const fixture = pairedFixture()
  if (fixture) return fixture
  const state = onTailnet() && meta('patrol-passkey')
  if (!state) return ''
  if (state === 'on') return 'on'
  return Number(state) * 1000 > Date.now() ? 'add' : 'late'
}

// The patrol file this page shows alone, from its `file` query field, else ''.
export function rawFile(): string {
  const path = new URLSearchParams(location.search).get('file') ?? ''
  return path.startsWith('/patrol/api/') ? path : ''
}

// jsdom redefines neither `location` nor its `reload`: a test mocks this.
export const reloadPage = () => location.reload()

// Declarative Web Push needs no service worker: iOS 18.4 and up, only in the app on the home screen.
export function pushManager(): PushManager | undefined {
  const w: Window & { pushManager?: PushManager } = window
  return w.pushManager
}

// A paired phone's notifications: '' where patrol offers none, 'none' on a phone that cannot subscribe.
export type PushState = '' | 'off' | 'on' | 'none'

const PUSH_FIXTURES = new Map<string, PushState>([
  ['push-off', 'off'],
  ['push-on', 'on'],
  ['push-none', 'none'],
])

// The key the phone subscribes with, base64url; patrol names it only on the tailnet entry.
export const pushKey = () => meta('patrol-push-key') ?? ''

export function pushState(): PushState {
  const fixture = PUSH_FIXTURES.get(fixtureState() ?? '')
  if (fixture) return fixture
  if (!pushKey()) return ''
  if (!pushManager()) return 'none'
  return meta('patrol-push') === 'on' ? 'on' : 'off'
}

// Marks the notifications on in their head tag, which patrol writes only when the page loads.
export function keepPush() {
  let tag = document.querySelector<HTMLMetaElement>('meta[name="patrol-push"]')
  if (!tag) {
    tag = document.head.appendChild(document.createElement('meta'))
    tag.name = 'patrol-push'
  }
  tag.content = 'on'
}

// Where the row a tapped notification names waits out a second load of the page.
export const PUSH_ROW = 'patrol:push-row'

// The row the query names, digits only.
export const rowOf = (search: string) => {
  const row = new URLSearchParams(search).get('row') ?? ''
  return /^\d+$/.test(row) ? row : ''
}

// When the phone's confirm window ends, in epoch ms: the head tag's end until an action's answer says another.
let confirmEnd: number | undefined
let confirmTimer: ReturnType<typeof setTimeout> | undefined
const confirmListeners = new Set<() => void>()

const FIXTURE_CONFIRM_END = Date.now() + 10 * 60_000

const pageConfirmEnd = () =>
  fixtureState() === 'confirm-open' ? FIXTURE_CONFIRM_END : Number(meta('patrol-confirm') ?? 0) * 1000

// The end of the open window, 0 when it is closed.
function confirmUntil(): number {
  const end = confirmEnd ?? pageConfirmEnd()
  return end > Date.now() ? end : 0
}

export const confirmOpen = () => confirmUntil() > 0

function armConfirm() {
  clearTimeout(confirmTimer)
  const end = confirmUntil()
  if (end && confirmListeners.size) confirmTimer = setTimeout(emitConfirm, end - Date.now())
}

function emitConfirm() {
  armConfirm()
  confirmListeners.forEach(l => l())
}

// Keeps how long patrol said the window stays open, in seconds.
export function keepConfirm(left: number) {
  confirmEnd = Date.now() + left * 1000
  emitConfirm()
}

const watchConfirm = (l: () => void) => {
  confirmListeners.add(l)
  armConfirm()
  return () => {
    confirmListeners.delete(l)
    armConfirm()
  }
}

// confirmUntil that renders again when the window opens or ends.
export const useConfirmUntil = () => useSyncExternalStore(watchConfirm, confirmUntil)
