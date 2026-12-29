import { useEffect, useState, type ReactNode } from 'react'

import { Age, Cmd, CommandBlock, Dot, fixtureState, LabelRow, Section, Until, useNow } from '../../sdk'
import { Devices, Entry, hasPhone, Label, PageQr, Pairing, QrCode, transportOf, useOwnPairing } from './devices'

import type { LANEntryView, LANStepView, LANView, RemoteView } from '../../sdk'
import type { Qr } from './devices'

const STEPS = [
  ['tls', 'TLS handshake'],
  ['page', 'Page opened'],
  ['register', 'Passkey registered'],
  ['assert', 'Passkey asserted'],
] as const

type Key = { text: string; sha256: string }

const FIXTURE_KEY: Key = { text: 'fixture-key-not-live', sha256: 'fixture' }

const nowPlus = (n: number) => Math.floor(Date.now() / 1000) + n
const DAY = 86_400

const OFF: LANEntryView = { on: false, state: 'off' }
const ON: LANEntryView = {
  on: true,
  state: 'running',
  address: 'https://mac-studio.local:7443',
  listen: '192.168.1.20:7443',
  interface: 'en0',
}

const MADE: LANView = {
  made: true,
  name: 'mac-studio.local',
  ends: nowPlus(816 * DAY),
  ca: btoa('patrol preview CA'),
  reveal: '/usr/bin/open -R /Users/alice/patrol/.run/remote-lan/ca.cer',
  steps: [],
  entry: OFF,
}

const passed = (...steps: string[]): LANStepView[] => steps.map(step => ({ step, outcome: 'ok', at: nowPlus(-120) }))

const FIXTURE: Record<string, LANView> = {
  'remote-lan-none': { made: false, name_now: 'mac-studio.local', steps: [], entry: OFF },
  'remote-lan-made': MADE,
  'remote-lan-expiring': { ...MADE, ends: nowPlus(10 * DAY + 60), expiring: true },
  'remote-lan-renamed': { ...MADE, name_now: 'mac-studio-2.local' },
  'remote-lan-check': {
    ...MADE,
    check: { origin: 'https://mac-studio.local:7443', until: nowPlus(590), sha256: FIXTURE_KEY.sha256 },
    steps: passed('tls', 'page'),
  },
  'remote-lan-passed': { ...MADE, steps: passed('tls', 'page', 'register', 'assert') },
  'remote-lan-failed': {
    ...MADE,
    steps: [
      ...passed('tls', 'page'),
      {
        step: 'register',
        outcome: 'failed',
        error:
          'NotAllowedError: The request is not allowed by the user agent or the platform in the current context, possibly because the user denied permission.',
        at: nowPlus(-120),
      },
    ],
  },
  'remote-lan-entry-off': MADE,
  'remote-lan-entry-on': { ...MADE, entry: ON },
  'remote-lan-entry-qr': { ...MADE, entry: ON },
  'remote-lan-entry-claim': { ...MADE, entry: ON },
  'remote-lan-entry-closed': {
    ...MADE,
    entry: {
      on: true,
      state: 'closed',
      interface: 'en0',
      why: 'this Mac is on another network. Opens again on the one it was turned on in.',
    },
  },
  'remote-lan-entry-failed': {
    ...MADE,
    entry: {
      on: true,
      state: 'failed',
      why: 'the LAN entry: listen on the LAN: listen tcp4 192.168.1.20:7443: bind: address already in use',
    },
  },
}

// The QR of the fixture's `remote-lan-entry-qr`: a key no pairing holds.
const FIXTURE_QR: Qr = { url: ON.address + '/patrol#pair=fixture-key-not-live', expires: nowPlus(110) }

// The view under the preview's ?state=remote-lan-*, with no pairing open but in -qr and -claim.
export function lanFixture(v: RemoteView): RemoteView {
  const state = fixtureState() ?? ''
  const lan: LANView | undefined = FIXTURE[state]
  if (!lan) return v
  const claimed = state === 'remote-lan-entry-claim'
  return {
    ...v,
    lan,
    pairing: {
      open: claimed || state === 'remote-lan-entry-qr',
      transport: 'lan',
      expires: nowPlus(110),
      claim: claimed
        ? {
            id: 'fixture-claim',
            login: '',
            node: '192.168.1.23',
            name: 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_7 like Mac OS X) AppleWebKit/605.1.15',
            at: nowPlus(-20),
          }
        : undefined,
    },
  }
}

// A check's key: patrol gets its sha256 alone, the key stays in this tab and its QR.
async function newKey(): Promise<Key> {
  const text = btoa(String.fromCharCode(...crypto.getRandomValues(new Uint8Array(32))))
    .replace(/\+/g, '-')
    .replace(/\//g, '_')
    .replace(/=+$/, '')
  const digest = new Uint8Array(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(text)))
  return { text, sha256: Array.from(digest, b => b.toString(16).padStart(2, '0')).join('') }
}

// A page served over plain http from another host has no crypto.subtle, so it can open no check.
const canDigest = () => 'subtle' in crypto && !!crypto.subtle

// The key of this tab's next check, kept while that check is open and drawn anew after it.
function useCheckKey(open: boolean): Key | null {
  const [key, setKey] = useState<Key | null>(null)
  useEffect(() => {
    if (open || !canDigest()) return
    let live = true
    void newKey().then(k => {
      if (live) setKey(k)
    })
    return () => {
      live = false
    }
  }, [open])
  return fixtureState() === 'remote-lan-check' ? FIXTURE_KEY : key
}

function download(ca: string) {
  const url = URL.createObjectURL(
    new Blob([Uint8Array.from(atob(ca), c => c.charCodeAt(0))], { type: 'application/x-x509-ca-cert' }),
  )
  const a = document.createElement('a')
  a.href = url
  a.download = 'patrol-lan-ca.cer'
  a.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

const dayOf = (epoch: number) =>
  new Date(epoch * 1000).toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: 'numeric' })

const ENTRY_HEAD: Record<string, { word: string; tone: string }> = {
  running: { word: 'on', tone: 'text-done' },
  closed: { word: 'closed', tone: 'text-mute' },
  failed: { word: 'failed', tone: 'text-fail' },
}

function headOf(v: LANView): { word: string; tone: string } {
  if (v.check) return { word: 'check open', tone: 'text-accent' }
  if (v.error) return { word: 'unreadable', tone: 'text-fail' }
  if (!v.made) return { word: 'no certificate', tone: 'text-mute' }
  if (v.name_now) return { word: 'name changed', tone: 'text-fail' }
  if (v.entry.on && v.entry.state in ENTRY_HEAD) return ENTRY_HEAD[v.entry.state]
  if (v.expiring) return { word: 'ends soon', tone: 'text-you' }
  return { word: 'off', tone: 'text-mute' }
}

const Mono = ({ children }: { children: ReactNode }) => <span className="font-mono">{children}</span>

export const LAN_WARNING =
  'Opens a port to everyone on the home network, on your responsibility. A phone still needs pairing and a passkey.'

function entryText(e: LANEntryView): { text: string; tone: string } {
  switch (e.state) {
    case 'running':
      return { text: 'Open to this home network only.', tone: 'text-mute' }
    case 'closed':
      return { text: 'Closed: ' + (e.why ?? ''), tone: 'text-fg' }
    case 'failed':
      return { text: e.why ?? 'failed', tone: 'text-fail' }
    default:
      return { text: 'Off: patrol listens on this Mac only.', tone: 'text-mute' }
  }
}

function Setup({ v }: { v: LANView }) {
  const ca = v.ca
  return (
    <div className="flex min-w-0 flex-col gap-2 px-4 py-3 text-12">
      <Label>Set up the iPhone</Label>
      <ol className="flex list-decimal flex-col gap-2 pl-6 text-fg marker:text-mute">
        <li>
          AirDrop the CA file to the iPhone.
          <div className="flex flex-col items-start gap-1.5 pt-1.5">
            {ca && <Cmd cmd="" label="Download CA file" outline local onPress={() => download(ca)} />}
            {v.reveal && <CommandBlock command={v.reveal} className="w-full" />}
          </div>
        </li>
        <li>Settings › Profile Downloaded › Install.</li>
        <li>Settings › General › About › Certificate Trust Settings › turn on full trust for the patrol CA.</li>
      </ol>
    </div>
  )
}

function StepRows({ steps, open }: { steps: LANStepView[]; open: boolean }) {
  return (
    <ul className="flex flex-col gap-1.5" aria-label="Phone check steps">
      {STEPS.map(([id, label]) => {
        const s = steps.find(x => x.step === id)
        const failed = s?.outcome === 'failed'
        const tone = failed ? 'fail' : 'done'
        return (
          <li key={id} data-step={id} data-outcome={s?.outcome ?? ''} className="flex min-w-0 items-baseline gap-2">
            <Dot tone={s ? tone : 'idle'} title={s?.outcome ?? 'not run'} />
            <div className="min-w-0 flex-1">
              <span className={s ? 'text-fg' : 'text-mute'}>{label}</span>
              {!s && <span className="pl-3 text-mute">{open ? 'waiting' : 'not reached'}</span>}
              {failed && <div className="break-words text-fail">{s.error || 'failed'}</div>}
            </div>
          </li>
        )
      })}
    </ul>
  )
}

function Outcome({ steps }: { steps: LANStepView[] }) {
  const failed = steps.some(s => s.outcome === 'failed')
  const passedAll = !failed && steps.length === STEPS.length
  const word = failed ? 'Failed' : 'Not finished'
  return (
    <p className="text-mute">
      {passedAll ? 'Passed' : word} <Age epoch={Math.max(...steps.map(s => s.at))} />
    </p>
  )
}

// Why this page opens no check now.
function noCheck(v: LANView): string | undefined {
  if (v.entry.on) return 'the entry is on'
  return canDigest() ? undefined : 'needs the page on localhost or over https'
}

function Check({ v }: { v: LANView }) {
  const inert = noCheck(v)
  const check = v.check
  const key = useCheckKey(!!check)
  const ran = v.steps.length > 0
  const mine = !!check && !!key && check.sha256 === key.sha256
  return (
    <div className="flex min-w-0 flex-col items-start gap-2 px-4 py-3 text-12">
      <Label>Check the phone</Label>
      {check && mine && (
        <div className="flex items-center gap-4">
          <QrCode value={check.origin + '/#' + key.text} />
          <div className="flex min-w-0 flex-1 flex-col items-start gap-2 text-mute">
            <h4 className="text-title font-medium text-you">Scan with the iPhone</h4>
            <p>
              Closes in <Until epoch={check.until} className="text-fg tabular-nums" />
            </p>
            <p className="font-mono break-all">{check.origin}</p>
            <p>Allow incoming connections if macOS asks.</p>
            <Cmd cmd="remote-lan-check" args={{ sha256: '-' }} label="Stop" outline />
          </div>
        </div>
      )}
      {check && !mine && (
        <div className="flex flex-wrap items-center gap-3 text-mute">
          <span>The check was opened in another tab.</span>
          <Cmd cmd="remote-lan-check" args={{ sha256: '-' }} label="Stop" outline />
        </div>
      )}
      {(check || ran) && <StepRows steps={v.steps} open={!!check} />}
      {!check && ran && <Outcome steps={v.steps} />}
      {!check && !ran && (
        <p className="text-mute">Opens a test page on the home network for 10 minutes, with no patrol data.</p>
      )}
      {!check && v.entry.on && (
        <p className="text-mute">The check shares the entry’s port: turn the entry off to run it.</p>
      )}
      {!check && (
        <Cmd
          cmd="remote-lan-check"
          args={{ sha256: key?.sha256 ?? '-' }}
          label="Check the phone"
          outline
          disabled={!key}
          inert={!!inert}
          title={inert}
        />
      )}
    </div>
  )
}

function Remove() {
  const [armed, setArmed] = useState(false)
  return (
    <div className="flex min-h-7 items-center gap-3 border-t border-line px-4 py-2 text-12">
      <Cmd
        cmd="remote-lan-remove"
        label="Remove certificate"
        outline
        tone="fail"
        confirm="Remove the certificate and its key? Delete the patrol profile from the phone too."
        onArm={setArmed}
      />
      {armed && <span className="min-w-0 text-fail">Delete the profile from the phone too.</span>}
    </div>
  )
}

function Make({ v }: { v: LANView }) {
  return (
    <div className="flex flex-col items-start gap-2 px-4 py-3 text-12 text-mute">
      {v.error && <p className="break-words text-fail">{v.error}</p>}
      <p>
        Make a certificate for {v.name_now ? <Mono>{v.name_now}</Mono> : 'this Mac'}, so a phone on the home network can
        open patrol over https.
      </p>
      <Cmd cmd="remote-lan-make" label="Make certificate" solid />
    </div>
  )
}

// The certificate with its setup and check, under top: the pairing, the entry and its devices.
function Made({ v, top }: { v: LANView; top: ReactNode }) {
  return (
    <>
      {v.name_now && (
        <div role="alert" className="t-fail chip-t border-b border-line px-4 py-2 text-12">
          <h3 className="text-title font-medium text-fail">This Mac was renamed</h3>
          <p className="text-fg">
            The certificate is for <Mono>{v.name}</Mono>, the Mac is now <Mono>{v.name_now}</Mono>. Remove it, make a
            new one and install the new profile on the phone.
          </p>
        </div>
      )}
      {top}
      <div className="py-1">
        <LabelRow label="Name" className="px-4 py-1.5 text-12">
          <Mono>{v.name}</Mono>
        </LabelRow>
        <LabelRow label="Ends" className="px-4 py-1.5 text-12">
          <span className={v.expiring ? 'text-you' : undefined}>
            {dayOf(v.ends ?? 0)} · in <Until epoch={v.ends ?? 0} />
          </span>
          {v.expiring && (
            <div className="text-mute">Remove it and make a new one; the phone needs the new profile.</div>
          )}
        </LabelRow>
        {v.error && (
          <LabelRow label="Error" className="px-4 py-1.5 text-12">
            <span className="text-fail">{v.error}</span>
          </LabelRow>
        )}
      </div>
      {!v.name_now && (
        <div className="grid border-t border-line @3xl:grid-cols-2">
          <Setup v={v} />
          <div className="min-w-0 border-t border-line @3xl:border-t-0 @3xl:border-l">
            <Check v={v} />
          </div>
        </div>
      )}
      <Remove />
    </>
  )
}

// The LAN entry with its pairing and phones, then the LAN certificate of this Mac and the check that a phone takes a
// passkey on it, whatever the tailnet entry does.
export function LANBlock({ view: live }: { view?: RemoteView }) {
  const own = useOwnPairing('lan', fixtureState() === 'remote-lan-entry-qr' ? FIXTURE_QR : null)
  const now = useNow(30_000)
  if (!live) return null
  const view = lanFixture(live)
  const v = view.lan
  const { word, tone } = headOf(v)
  const devices = view.devices.filter(d => transportOf(d) === 'lan')
  const usable = v.made && !v.name_now
  const running = v.entry.state === 'running'
  const top = (
    <>
      <Pairing via="lan" pairing={view.pairing} own={own} />
      {(usable || v.entry.on) && (
        <Entry
          on={v.entry.on}
          state={v.entry.state}
          cmd={{ on: 'remote-lan-on', off: 'remote-lan-off' }}
          warning={LAN_WARNING}
          {...entryText(v.entry)}
          address={v.entry.address}
        />
      )}
      {running && v.entry.address && !view.pairing.open && hasPhone(devices, now) && (
        <PageQr url={v.entry.address + '/patrol'} />
      )}
      {(usable || devices.length > 0) && (
        <div className="border-b border-line">
          <Devices devices={devices} canPair={running && !view.pairing.open} own={own} />
        </div>
      )}
    </>
  )
  return (
    <Section id="patrol-lan" title="LAN" count={<span className={tone}>{word}</span>} fixed flush>
      {v.made ? (
        <Made v={v} top={top} />
      ) : (
        <>
          {top}
          <Make v={v} />
        </>
      )}
    </Section>
  )
}
