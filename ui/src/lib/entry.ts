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
])

// The preview states that draw the page as the app on the home screen.
const INSTALLED_FIXTURES = ['installed', 'pair-installed']

export const installedFixture = () => INSTALLED_FIXTURES.includes(fixtureState() ?? '')

// The page runs as the app added to the home screen.
export const installed = () => installedFixture() || matchMedia('(display-mode: standalone)').matches

const pairedFixture = () => PAIRED_FIXTURES.get(fixtureState() ?? '')

const meta = (name: string) => document.querySelector(`meta[name="${name}"]`)?.getAttribute('content')

// The preview shows the page of a phone that is not paired yet.
export const pairFixture = () => ['pair', 'pair-lan', 'pair-installed'].includes(fixtureState() ?? '')

// The page came in on an entry for a phone: patrol's head tag says so, or a fixture state of a phone.
export const onTailnet = () => meta('patrol-entry') === 'tailnet' || !!pairedFixture() || pairFixture()

// How a phone reaches patrol: through tailscale serve, or over the home network.
export type Transport = 'serve' | 'lan'

// The transport this phone's page came by.
export const entryTransport = (): Transport =>
  (meta('patrol-transport') ?? (fixtureState()?.endsWith('-lan') ? 'lan' : '')) === 'lan' ? 'lan' : 'serve'

// The page token patrol gives a paired device's page.
export const tailnetToken = () => meta('patrol-token') ?? (pairedFixture() ? 'fixture' : '')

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
