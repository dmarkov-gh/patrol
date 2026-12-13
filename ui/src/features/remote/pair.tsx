import { useEffect, useRef, useState, type ReactNode } from 'react'

import {
  addPasskey,
  claimPairing,
  Cmd,
  entryTransport,
  forgetDevice,
  installed,
  onTailnet,
  pairFixture,
  passkeyState,
  pollPairing,
  tailnetLogin,
  ToneText,
} from '../../sdk'

export const POLL_MS = 2000

const FIXTURE_CODE = '482913'

type Phase = { at: 'claiming' } | { at: 'code'; code: string } | { at: 'gone' } | { at: 'unpaired' }

// The pairing key the QR put in the URL fragment.
function keyOf(hash: string): string {
  return /[#&]pair=([^&]+)/.exec(hash)?.[1] ?? ''
}

// The phone's page before it is paired: it claims the key from the QR, shows the code the user types on the Mac and
// waits for the approval, then reloads as the paired pocket page.
const reloadPage = () => location.reload()

export function PairPage({ onPaired = reloadPage }: { onPaired?: () => void }) {
  const [key] = useState(() => keyOf(location.hash))
  const fixture = pairFixture()
  const block = entryTransport() === 'lan' ? 'LAN' : 'Tailnet'
  const [phase, setPhase] = useState<Phase>(() => {
    if (fixture && !installed()) return { at: 'code', code: FIXTURE_CODE }
    return key ? { at: 'claiming' } : { at: 'unpaired' }
  })
  const claimed = useRef(false)

  useEffect(() => {
    if (!key || fixture || claimed.current) return
    claimed.current = true
    history.replaceState(null, '', location.pathname + location.search)
    void claimPairing(key).then(code => setPhase(code ? { at: 'code', code } : { at: 'gone' }))
  }, [key, fixture])

  const waiting = phase.at === 'code' && !fixture
  useEffect(() => {
    if (!waiting) return
    const t = setInterval(() => {
      void pollPairing().then(state => {
        if (state === 'approved') onPaired()
        else if (state === 'gone') setPhase({ at: 'gone' })
      })
    }, POLL_MS)
    return () => clearInterval(t)
  }, [waiting, onPaired])

  // The app has its own cookies, so pairing in Safari does not reach it.
  const app = phase.at === 'unpaired' && installed()

  return (
    <main className="mx-auto w-full max-w-[430px] pt-[var(--safe-top)] pb-[calc(1.5rem+var(--safe-bottom))]">
      <h1 className="border-b border-line px-3 pt-4 pb-2 text-[15px] font-semibold text-fg">
        {app ? 'Pair this app' : 'Pair this phone'}
      </h1>
      <div className="flex flex-col gap-3 px-3 pt-3 text-[13px]">
        {phase.at === 'claiming' && <p className="text-mute">Claiming the pairing…</p>}
        {phase.at === 'code' && (
          <>
            <p className="text-mute">Type this code on your computer</p>
            <p className="font-mono text-[40px] font-semibold tracking-[0.2em] text-fg tabular-nums" data-pair-code>
              {phase.code}
            </p>
            <p className="text-[11.5px] text-mute">
              Waiting for Approve in the {block} block of the Patrol page. This page opens once you approve.
            </p>
          </>
        )}
        {phase.at === 'gone' && (
          <p className="text-fail">
            This pairing link no longer works. Press Pair phone on the computer and scan the new code.
          </p>
        )}
        {phase.at === 'unpaired' && !app && (
          <p className="text-mute">
            This phone is not paired. Press Pair phone in the {block} block of the Patrol page on the computer and scan
            the QR code.
          </p>
        )}
        {app && (
          <>
            <p className="text-mute">iOS keeps the cookies of this app apart from Safari, so it has no device yet.</p>
            <ol className="flex list-decimal flex-col gap-2 pl-5 text-fg">
              <li>
                On the computer, press Pair phone in the {block} block of the Patrol page. Scan the QR code with the
                camera and finish pairing in Safari.
              </li>
              <li>Delete this patrol icon from the home screen.</li>
              <li>In Safari, tap Share, then Add to Home Screen.</li>
            </ol>
          </>
        )}
      </div>
    </main>
  )
}

// A paired phone without a passkey: the button that adds one, or past its 10 minutes how to pair again.
export function PasskeyBlock({ onAdded = reloadPage }: { onAdded?: () => void }) {
  const [busy, setBusy] = useState(false)
  const [refused, setRefused] = useState('')
  const state = passkeyState()
  if (state !== 'add' && state !== 'late') return null
  const add = async () => {
    setBusy(true)
    setRefused('')
    const a = await addPasskey()
    if (a.ok) return onAdded()
    setBusy(false)
    setRefused(a.flash)
  }
  return (
    <div className="flex flex-col items-start gap-2 border-b border-line px-3 py-3 text-[13px]" data-passkey={state}>
      <p className="font-medium">
        <ToneText tone="you">No passkey on this phone</ToneText>
      </p>
      <p className="text-mute">
        {state === 'add'
          ? 'Reading works without it. To answer and approve, add one within 10 minutes of pairing.'
          : 'The 10 minutes to add one have passed. Press Forget this device at the end of the page, then pair again from the Mac.'}
      </p>
      {state === 'add' && (
        <Cmd
          cmd=""
          size="md"
          className="min-h-10"
          label="Add passkey"
          tone="you"
          outline
          busy={busy}
          onPress={() => void add()}
        />
      )}
      {refused && (
        <p role="alert" className="t-fail tone break-words">
          {refused}
        </p>
      )}
    </div>
  )
}

// The paired phone forgets itself, after which the page reloads as the pair page. `children` share the button's row.
export function ForgetDevice({ children }: { children?: ReactNode }) {
  const [busy, setBusy] = useState(false)
  if (!onTailnet()) return children ? <div className="px-3 py-4">{children}</div> : null
  const forget = async () => {
    setBusy(true)
    if (await forgetDevice()) reloadPage()
    else setBusy(false)
  }
  return (
    <div className="flex flex-col items-start gap-2 border-t border-line px-3 py-4">
      <p className="text-[11.5px] text-mute">
        {entryTransport() === 'lan' ? (
          'Paired over LAN'
        ) : (
          <>
            Paired as <span className="font-mono">{tailnetLogin()}</span>
          </>
        )}
      </p>
      <div className="flex w-full flex-wrap items-center justify-between gap-2">
        {children}
        <Cmd
          cmd=""
          label="Forget this device"
          outline
          tone="fail"
          busy={busy}
          confirm="Forget this device? Pair it again from the Mac to read the page."
          onPress={() => void forget()}
        />
      </div>
    </div>
  )
}
