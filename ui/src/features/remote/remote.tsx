import { CommandBlock, fixtureState, LabelRow, Section, useNow } from '../../sdk'
import { Devices, Entry, hasPhone, PageQr, Pairing, transportOf, useOwnPairing } from './devices'

import type { RemoteView } from '../../sdk'
import type { Qr } from './devices'

const ENTRY_HEAD: Record<string, { word: string; tone: string }> = {
  running: { word: 'on', tone: 'text-done' },
  failed: { word: 'failed', tone: 'text-fail' },
}

export const TAILNET_WARNING = 'Opens the page to your tailnet through tailscale serve. A phone still needs pairing.'
export const TAILNET_NO_HOST = 'The tailnet entry is off. Set remote.host in config.yml to turn it on.'

function entryText(v: RemoteView): { text: string; tone: string } {
  switch (v.state) {
    case 'running':
      if (v.serve && v.serve !== 'ok')
        return { text: 'tailscale serve is not as expected: see Serve below.', tone: 'text-fail' }
      return { text: v.serve ? 'Open to your tailnet only.' : 'Listening, serve not checked yet.', tone: 'text-mute' }
    case 'failed':
      return { text: v.error ?? 'failed', tone: 'text-fail' }
    default:
      if (v.off_reason === 'tailscale-stopped')
        return {
          text: 'Off: turned off because Tailscale was stopped. Turn on once it is connected.',
          tone: 'text-mute',
        }
      return { text: 'Off: the tailnet cannot reach the page.', tone: 'text-mute' }
  }
}

// What serve's verdict says; anything but ok is a fault.
function serveText(v: RemoteView): string {
  switch (v.serve) {
    case 'ok':
      return 'forwards https://' + v.host + ' here'
    case 'missing':
      return 'not set up for https://' + v.host
    case 'elsewhere':
      return 'forwards https://' + v.host + ' to ' + (v.serve_target ?? '?') + ', not here'
    case 'funnel':
      return 'Funnel is on: the entry is on the internet'
    case 'unknown':
      return 'status unreadable'
    default:
      return 'not checked yet'
  }
}

const inMinutes = (n: number) => Math.floor(Date.now() / 1000) + n

const FIXTURE: Record<string, Partial<RemoteView>> = {
  'remote-ok': { serve: 'ok', serve_target: undefined },
  'remote-missing': { serve: 'missing', serve_target: undefined },
  'remote-funnel': { serve: 'funnel', serve_target: undefined },
  'remote-unknown': { serve: 'unknown', serve_target: undefined },
  'remote-failed': {
    state: 'failed',
    serve: undefined,
    serve_target: undefined,
    error: 'listen tcp 127.0.0.1:7306: bind: address already in use by another process on this machine',
  },
  'remote-off': { state: 'off', enabled: false, serve: undefined, serve_target: undefined },
  'remote-stopped': {
    state: 'off',
    enabled: false,
    off_reason: 'tailscale-stopped',
    serve: undefined,
    serve_target: undefined,
  },
  'remote-paired': {
    serve: 'ok',
    serve_target: undefined,
    pairing: { open: false },
    devices: [
      {
        id: 1,
        kind: 'phone',
        name: 'iPhone',
        login: 'alice@example.com',
        node: '100.64.12.9',
        created: inMinutes(-3000),
        last_seen: inMinutes(-5),
        until: inMinutes(600000),
        passkey: true,
        push: true,
        push_error: 'the notification was not sent: Apple’s push service did not answer in time',
      },
    ],
  },
  'remote-pairing': {
    serve: 'ok',
    serve_target: undefined,
    pairing: { open: true, transport: 'serve', expires: inMinutes(110) },
  },
  'remote-claim': {
    serve: 'ok',
    serve_target: undefined,
    pairing: {
      open: true,
      transport: 'serve',
      expires: inMinutes(100),
      claim: { id: 'fixture-claim', login: 'alice@example.com', node: '100.64.12.9', name: '', at: inMinutes(-20) },
    },
  },
}

// The QR of the fixture's `remote-pairing`: a key no pairing holds.
const FIXTURE_QR: Qr = { url: 'https://patrol.tail0.ts.net/patrol#pair=fixture-key-not-live', expires: inMinutes(110) }

// The view under the preview's ?state=remote-*, over its running one whose serve forwards elsewhere.
export function remoteFixture(v?: RemoteView): RemoteView | undefined {
  const over: Partial<RemoteView> | undefined = FIXTURE[fixtureState() ?? '']
  return v && over ? { ...v, ...over } : v
}

function CommandRow({ label, command }: { label: string; command: string }) {
  return (
    <LabelRow label={label} className="px-4 py-1.5 text-12">
      <CommandBlock command={command} />
    </LabelRow>
  )
}

// The admitted desktop browsers: they come over loopback, so no entry switch reaches them.
export function DesktopBlock({ view: live }: { view?: RemoteView }) {
  const devices = (remoteFixture(live)?.devices ?? []).filter(d => d.kind === 'desktop')
  const count = <span className="tabular-nums">{devices.length}</span>
  return (
    <Section id="patrol-desktop" title="Desktop" count={count} fixed flush>
      <Devices devices={devices} canPair={false} />
    </Section>
  )
}

export function TailnetBlock({ view: live }: { view?: RemoteView }) {
  const view = remoteFixture(live)
  const now = useNow(30_000)
  const own = useOwnPairing('serve', fixtureState() === 'remote-pairing' ? FIXTURE_QR : null)
  const state = view?.state ?? 'off'
  const head = ENTRY_HEAD[state] ?? { word: 'off', tone: 'text-mute' }
  const count = <span className={head.tone}>{head.word}</span>
  const running = state === 'running'
  const ok = view?.serve === 'ok'
  const devices = (view?.devices ?? []).filter(d => transportOf(d) === 'serve' && d.kind !== 'desktop')
  return (
    <Section id="patrol-tailnet" title="Tailnet" count={count} fixed flush>
      <Pairing via="serve" pairing={view?.pairing} own={own} />
      {view?.host && (
        <Entry
          on={view.enabled}
          state={state}
          cmd={{ on: 'remote-tailnet-on', off: 'remote-tailnet-off' }}
          warning={TAILNET_WARNING}
          {...entryText(view)}
          address={running ? 'https://' + view.host : undefined}
        />
      )}
      {running && view?.host && !view.pairing.open && hasPhone(devices, now) && (
        <PageQr url={'https://' + view.host + '/patrol'} />
      )}
      <div className="border-b border-line">
        <Devices devices={devices} canPair={running && !view?.pairing.open} own={own} />
      </div>
      <div className="py-1">
        {!view?.host && <div className="px-4 py-1.5 text-12 text-mute">{TAILNET_NO_HOST}</div>}
        {view?.addr && (
          <LabelRow label="Listener" className="px-4 py-1.5 text-12">
            {view.addr}
          </LabelRow>
        )}
        {running && view && (
          <LabelRow label="Serve" className="px-4 py-1.5 text-12">
            <span data-serve={view.serve ?? ''} className={ok || !view.serve ? 'text-mute' : 'text-fail'}>
              {serveText(view)}
            </span>
          </LabelRow>
        )}
        {running && view && !ok && view.on && <CommandRow label="Serve on" command={view.on} />}
        {view?.off && <CommandRow label="Serve off" command={view.off} />}
      </div>
    </Section>
  )
}
