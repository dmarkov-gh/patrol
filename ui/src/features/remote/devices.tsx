import { lazy, Suspense, useEffect, useState, type ReactNode } from 'react'

import {
  Age,
  approvePairing,
  cancelPairing,
  Cmd,
  CopyText,
  Empty,
  field,
  forgetDevice,
  MAC_ONLY,
  onTailnet,
  startPairing,
  testPush,
  Until,
  useNow,
} from '../../sdk'

import type { ClaimView, DeviceView, PairingView, Transport } from '../../sdk'

// Pairing and forgetting another device are the Mac's: on a phone their buttons are inert with this reason.
const macWhy = () => (onTailnet() ? MAC_ONLY : undefined)

const QRCodeSVG = lazy(() => import('qrcode.react').then(m => ({ default: m.QRCodeSVG })))

// A QR with dark modules on a white ground in both themes, so every camera reads it.
export function QrCode({ value }: { value: string }) {
  return (
    <div className="flex-none rounded-lg bg-white p-1" data-pair-qr>
      <Suspense fallback={<div className="size-44" />}>
        <QRCodeSVG value={value} size={176} marginSize={4} bgColor="#ffffff" fgColor="#000000" />
      </Suspense>
    </div>
  )
}

// The QR of a page's plain address, for a phone that is already paired.
export function PageQr({ url }: { url: string }) {
  return (
    <div className="flex items-center gap-4 border-b border-line px-4 py-2">
      <QrCode value={url} />
      <div className="flex min-w-0 flex-1 flex-col items-start gap-2 text-12 text-mute">
        <h3 className="text-title font-medium text-fg">Open on the phone</h3>
        <div className="flex max-w-full items-center gap-1">
          <a href={url} target="_blank" rel="noreferrer" className="min-w-0 font-mono break-all text-accent">
            {url}
          </a>
          <CopyText text={url} />
        </div>
        <p>Only opens the page; it does not pair.</p>
        <p>
          Add to the home screen: in Safari, tap <span className="text-fg">Share</span>, then{' '}
          <span className="text-fg">Add to Home Screen</span>.
        </p>
      </div>
    </div>
  )
}

export function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex items-baseline gap-3 px-4 py-1.5 text-12">
      <span className="w-20 flex-none text-mute">{label}</span>
      <span className="min-w-0 break-words text-fg">{children}</span>
    </div>
  )
}

export const Label = ({ children }: { children: ReactNode }) => (
  <h3 className="text-label font-semibold tracking-wide text-mute uppercase">{children}</h3>
)

// An entry's switch: Turn on says before its second click whom the entry opens to.
export function Entry(p: {
  on: boolean
  state: string
  cmd: { on: 'remote-lan-on' | 'remote-tailnet-on'; off: 'remote-lan-off' | 'remote-tailnet-off' }
  warning: string
  text: string
  tone: string
  address?: string
}) {
  const [armed, setArmed] = useState(false)
  return (
    <div className="border-b border-line py-1" data-entry={p.state}>
      <div className="flex min-h-9 items-center gap-3 px-4 pt-1">
        <div className="flex-1">
          <Label>Entry</Label>
        </div>
        {p.on ? (
          <Cmd key="off" cmd={p.cmd.off} label="Turn off" outline />
        ) : (
          <Cmd
            key="on"
            cmd={p.cmd.on}
            label="Turn on"
            solid
            tone={armed ? 'you' : undefined}
            confirm={p.warning}
            onArm={setArmed}
          />
        )}
      </div>
      <p className={'px-4 py-1 text-12 break-words ' + (armed && !p.on ? 'text-you' : p.tone)}>
        {armed && !p.on ? p.warning : p.text}
      </p>
      {p.address && (
        <Row label="Address">
          <span className="font-mono break-all">{p.address}</span>
        </Row>
      )}
    </div>
  )
}

export type Qr = { url: string; expires: number }

// This tab's pairing on a transport: its QR until it expires, and the calls that open and cancel it.
export function useOwnPairing(via: Transport, fixture: Qr | null) {
  const [own, setOwn] = useState<Qr | null>(null)
  const [opening, setOpening] = useState(false)
  useEffect(() => {
    if (!own) return
    const t = setTimeout(() => setOwn(null), Math.max(0, own.expires * 1000 - Date.now()))
    return () => clearTimeout(t)
  }, [own])
  const open = async () => {
    setOpening(true)
    setOwn(await startPairing(via))
    setOpening(false)
  }
  const cancel = () => {
    setOwn(null)
    void cancelPairing()
  }
  return { qr: fixture ?? own, opening, open, cancel }
}

type OwnPairing = ReturnType<typeof useOwnPairing>

export const transportOf = (x: { transport?: string }): Transport => (x.transport === 'lan' ? 'lan' : 'serve')

const expired = (d: DeviceView, now: number) => d.until * 1000 <= now

export const hasPhone = (devices: DeviceView[], now: number) =>
  devices.some(d => d.kind === 'phone' && !expired(d, now))

function PairQr({ qr, onCancel }: { qr: Qr; onCancel: () => void }) {
  return (
    <div className="flex items-center gap-4 border-b border-line px-4 py-2">
      <QrCode value={qr.url} />
      <div className="flex min-w-0 flex-1 flex-col gap-2 text-12 text-mute">
        <h3 className="text-title font-medium text-you">Scan with the phone</h3>
        <p>
          Works once · expires in <Until epoch={qr.expires} className="text-fg tabular-nums" />
        </p>
        <p>Then type here the code the phone shows.</p>
        <Cmd cmd="" label="Cancel" outline onPress={onCancel} className="self-start" />
      </div>
    </div>
  )
}

// The phone that claimed the pairing: its login, or its browser on the LAN, and its address, and the code field the user
// approves it with.
function ClaimRow({ claim, via, expires }: { claim: ClaimView; via: Transport; expires: number }) {
  const [code, setCode] = useState('')
  const [busy, setBusy] = useState(false)
  const approve = async () => {
    setBusy(true)
    if (!(await approvePairing(claim.id, code))) setBusy(false)
  }
  const lan = via === 'lan'
  return (
    <div className="flex flex-col gap-2 border-b border-line px-4 py-2 text-12">
      <h3 className="text-title font-medium text-you">A phone asks to pair</h3>
      {lan && claim.name && (
        <p className="truncate font-mono text-fg" title={claim.name}>
          {claim.name}
        </p>
      )}
      <p className={lan ? 'text-mute' : 'text-fg'}>
        {lan ? <span>LAN</span> : <span className="font-mono">{claim.login}</span>}
        <span className="text-mute"> · </span>
        <span className="font-mono">{claim.node}</span>
        <span className="text-mute"> · expires in </span>
        <Until epoch={expires} className="text-mute tabular-nums" />
      </p>
      <div className="flex flex-wrap items-center gap-2">
        <input
          value={code}
          onChange={e => setCode(e.target.value.replace(/\D/g, '').slice(0, 6))}
          inputMode="numeric"
          autoComplete="one-time-code"
          aria-label="Code the phone shows"
          placeholder="Code"
          disabled={busy}
          onKeyDown={e => {
            if (e.key === 'Enter' && code.length === 6 && !busy) void approve()
          }}
          className={field + ' h-7 w-24 font-mono tabular-nums'}
        />
        <Cmd
          cmd=""
          label="Approve"
          solid
          tone="done"
          busy={busy}
          inert={!!macWhy() || code.length !== 6}
          title={macWhy() ?? (code.length !== 6 ? 'Type the 6-digit code the phone shows' : undefined)}
          onPress={() => void approve()}
        />
        <Cmd cmd="" label="Cancel" outline inert={!!macWhy()} title={macWhy()} onPress={() => void cancelPairing()} />
      </div>
      <p className="text-mute">Cancel if the phone shows no code: someone else claimed this pairing.</p>
    </div>
  )
}

// The open pairing on via, above the rest of its block: the claim to approve, this tab's QR or that another tab holds it.
export function Pairing({ via, pairing, own }: { via: Transport; pairing?: PairingView; own: OwnPairing }) {
  if (!pairing?.open || transportOf(pairing) !== via) return null
  const claim = pairing.claim
  if (claim) return <ClaimRow key={claim.id} claim={claim} via={via} expires={pairing.expires ?? 0} />
  if (own.qr) return <PairQr qr={own.qr} onCancel={own.cancel} />
  return (
    <div className="flex flex-wrap items-center gap-3 border-b border-line px-4 py-1.5 text-12 text-mute">
      <span>A pairing waits for a phone in another tab.</span>
      <Cmd cmd="" label="Cancel" outline inert={!!macWhy()} title={macWhy()} onPress={own.cancel} />
    </div>
  )
}

function DeviceRow({ d, expired }: { d: DeviceView; expired: boolean }) {
  const [testing, setTesting] = useState(false)
  const title = d.login || d.name
  const test = async () => {
    setTesting(true)
    await testPush(d.id)
    setTesting(false)
  }
  return (
    <li className="flex flex-wrap items-center gap-x-3 gap-y-1.5 border-t border-line px-4 py-1.5 first:border-t-0">
      <div className="min-w-0 flex-1 basis-64">
        <div className="truncate font-mono text-title font-medium" title={title}>
          {title}
        </div>
        <div className="flex flex-wrap gap-x-1 text-meta text-mute">
          {expired && (
            <>
              <span>expired</span>
              <span>·</span>
            </>
          )}
          <span>{d.kind}</span>
          <span>·</span>
          {d.passkey && (
            <>
              <span>passkey</span>
              <span>·</span>
            </>
          )}
          {transportOf(d) === 'lan' && (
            <>
              <span>LAN</span>
              <span>·</span>
            </>
          )}
          <span className="font-mono">{d.node}</span>
          {d.login && d.name && (
            <>
              <span>·</span>
              <span className="max-w-60 truncate" title={d.name}>
                {d.name}
              </span>
            </>
          )}
          <span>·</span>
          <span>
            seen <Age epoch={d.last_seen} className="text-time text-faint" />
          </span>
        </div>
        {d.push_error && <p className="t-fail tone text-meta break-words">{d.push_error}</p>}
      </div>
      <div className="flex flex-wrap items-center gap-3">
        {d.push && !expired && (
          <Cmd
            cmd=""
            label="Send a test"
            outline
            busy={testing}
            inert={!!macWhy()}
            title={macWhy()}
            onPress={() => void test()}
          />
        )}
        <Cmd
          cmd=""
          label="Forget"
          outline
          tone="fail"
          inert={!!macWhy()}
          title={macWhy()}
          confirm={'Forget ' + title + ' at ' + d.node + '?'}
          onPress={() => void forgetDevice(d.id)}
        />
      </div>
    </li>
  )
}

// The paired devices of a block, with Pair phone while canPair. Without own the block's head counts them.
export function Devices({ devices, canPair, own }: { devices: DeviceView[]; canPair: boolean; own?: OwnPairing }) {
  const now = useNow(30_000)
  return (
    <>
      {own && (
        <div className="flex min-h-9 items-center gap-3 px-4 pt-2 pb-1">
          <div className="flex-1">
            <Label>
              Devices <span className="tabular-nums">{devices.length}</span>
            </Label>
          </div>
          {canPair && (
            <Cmd
              cmd=""
              label="Pair phone"
              outline
              busy={own.opening}
              inert={!!macWhy()}
              title={macWhy()}
              onPress={() => void own.open()}
            />
          )}
        </div>
      )}
      {devices.length > 0 ? (
        <ul className="mb-1" aria-label="Paired devices">
          {devices.map(d => (
            <DeviceRow key={d.id} d={d} expired={expired(d, now)} />
          ))}
        </ul>
      ) : (
        <Empty compact>No paired devices.</Empty>
      )}
    </>
  )
}
