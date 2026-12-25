import { useEffect, useRef, useState } from 'react'

import { Cmd, errorText, pushKey, pushManager, pushState, subscribePush, testPush } from '../../sdk'

const DENIED =
  'iOS keeps notifications of patrol off. Allow them in Settings, Notifications, patrol, then press the button again.'

const subscribeError = (e: unknown) => {
  if (e instanceof Error && e.name === 'NotAllowedError') return DENIED
  return 'The phone did not subscribe: ' + errorText(e)
}

// The paired phone's notifications, on the tailnet entry only: the button that turns them on, then a test.
export function PushBlock() {
  const state = pushState()
  const [on, setOn] = useState(state === 'on')
  const [busy, setBusy] = useState(false)
  const [refused, setRefused] = useState('')
  const held = useRef<PushSubscription | null>(null)
  useEffect(() => {
    if (state !== 'off') return
    pushManager()
      ?.getSubscription()
      .then(
        sub => {
          held.current ??= sub
        },
        () => {},
      )
  }, [state])
  if (!state) return null

  // iOS asks the permission only within the tap, so subscribe comes before any other await.
  const turnOn = async () => {
    setBusy(true)
    setRefused('')
    try {
      held.current ??=
        (await pushManager()?.subscribe({ userVisibleOnly: true, applicationServerKey: pushKey() })) ?? null
    } catch (e) {
      setBusy(false)
      setRefused(subscribeError(e))
      return
    }
    const a = held.current && (await subscribePush(held.current))
    setBusy(false)
    if (a?.ok) setOn(true)
    else if (a) setRefused(a.cancelled ? 'Press once more and confirm with Face ID.' : a.flash)
  }
  const test = async () => {
    setBusy(true)
    await testPush()
    setBusy(false)
  }

  return (
    <div className="flex flex-col items-start gap-2 px-3 py-4" data-push={state === 'off' && on ? 'on' : state}>
      {state === 'none' ? (
        <p className="text-meta text-mute">
          Notifications need iOS 18.4 or later and patrol opened from the home screen: in Safari, tap Share, then Add to
          Home Screen.
        </p>
      ) : (
        <>
          <p className="text-meta text-mute">{on ? 'Notifications are on' : 'Notifications are off'}</p>
          {on ? (
            <Cmd key="test" cmd="" label="Send a test" outline busy={busy} onPress={() => void test()} />
          ) : (
            <Cmd key="on" cmd="" label="Turn on notifications" outline busy={busy} onPress={() => void turnOn()} />
          )}
        </>
      )}
      {refused && (
        <p role="alert" className="t-fail tone text-body break-words">
          {refused}
        </p>
      )}
    </div>
  )
}
