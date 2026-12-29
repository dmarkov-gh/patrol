import clsx from 'clsx'
import { ArrowDown, ArrowLeftRight, RotateCw } from 'lucide-react'
import { useEffect, useRef, type ReactNode, type RefObject } from 'react'

import { fullPhone, reloadPage } from '../lib/entry'
import { usePullReload } from '../lib/pull'
import { isBridgeTab } from '../lib/route'
import { reconnect, useNow } from '../lib/store'
import { Critter } from '../scene/critter'
import { Kbd } from '../ui/marks'

export const btn =
  'inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-lg border border-line bg-panel px-2.5 text-12 font-medium hover:bg-hover'

export function Broken({ title, text, children }: { title: string; text?: string; children: ReactNode }) {
  return (
    <div className="flex justify-center px-3 py-8">
      <div className="flex w-full max-w-[430px] flex-col items-center gap-3 rounded-lg border border-line bg-bg px-3 py-6 text-center">
        <span className="robot-rock inline-block">
          <Critter kind="patrol" name="patrol" mood="asks" size={72} />
        </span>
        <div className="text-14 font-semibold">{title}</div>
        {text && <pre className="max-w-full font-mono text-12 break-words whitespace-pre-wrap text-fail">{text}</pre>}
        <div className="flex gap-2">{children}</div>
      </div>
    </div>
  )
}

// patrol refused the page's credential; `text` names what opens it.
export function RefusedScreen({ text }: { text: string }) {
  const reload = useRef<HTMLButtonElement>(null)
  useEffect(() => reload.current?.focus(), [])
  return (
    <div role="alert" className="fixed inset-0 z-[70] flex flex-col justify-center overflow-auto bg-bg">
      <Broken title="patrol did not open this page" text={text}>
        <button ref={reload} type="button" className={btn} onClick={reloadPage}>
          <RotateCw className="size-3.5" />
          Reload
          {isBridgeTab() && <Kbd>⏎</Kbd>}
        </button>
      </Broken>
    </div>
  )
}

export function NarrowScreen({ width, target }: { width: number; target: number }) {
  const left = target - width
  return (
    <div role="alert" className="fixed inset-0 z-[70] flex flex-col justify-center overflow-auto bg-bg">
      <Broken title="Widen the window">
        <div className="flex w-full max-w-56 flex-col items-center gap-2 text-center text-12 text-mute">
          <div className="flex flex-wrap items-center justify-center gap-2">
            <ArrowLeftRight className="size-3.5 flex-none" />
            <span className="font-mono">
              {width} → {target}
            </span>
          </div>
          <div
            role="progressbar"
            aria-valuemin={0}
            aria-valuemax={target}
            aria-valuenow={width}
            className="h-2 w-full overflow-hidden rounded-full bg-line"
          >
            <div
              data-testid="narrow-bar"
              className="relative h-full overflow-hidden rounded-full bg-accent"
              style={{ width: Math.min(100, (width / target) * 100) + '%' }}
            >
              <span className="widen-glint absolute inset-y-0 w-1/3 bg-gradient-to-r from-transparent via-white/50 to-transparent" />
            </div>
          </div>
          <div>{left}px to go</div>
        </div>
      </Broken>
    </div>
  )
}

const two = (n: number) => String(n).padStart(2, '0')

const clock = (at: number) => {
  const d = new Date(at)
  return two(d.getHours()) + ':' + two(d.getMinutes())
}

const ago = (ms: number) => (ms < 60000 ? `${Math.floor(ms / 1000)} s` : `${Math.floor(ms / 60000)} min`)

function PullBadge({ progress, reload }: { progress: number; reload: boolean }) {
  if (progress <= 0) return null
  const ready = progress >= 1
  const Icon = ready ? RotateCw : ArrowDown
  return (
    <div className="pointer-events-none fixed inset-x-0 top-[calc(var(--safe-top)+8px)] z-[65] flex justify-center">
      <span
        role="status"
        className={clsx(
          'inline-flex items-center gap-1.5 rounded-full border bg-raised px-3.5 py-1.5 text-body shadow-md',
          ready ? 'border-accent text-accent' : 'border-line text-mute',
        )}
      >
        <Icon className="size-4" />
        {ready ? 'Release' : 'Pull'} to {reload ? 'reload' : 'reconnect'}
      </span>
    </div>
  )
}

// The pull of `scroller` and its badge, apart from the page so a move of the finger renders only this.
export function PullToReload({ scroller, connected }: { scroller: RefObject<HTMLElement | null>; connected: boolean }) {
  return <PullBadge {...usePullReload(scroller, connected)} />
}

// A paired phone's screen over the whole interface.
function PhoneScreen(p: {
  title: string
  text: string
  since?: string
  action: string
  onAction: () => void
  hint: string
  connected: boolean
}) {
  const root = useRef<HTMLDivElement>(null)
  return (
    <div ref={root} role="alert" className="fixed inset-0 z-[60] flex flex-col overflow-auto bg-bg">
      <div className="m-auto flex w-full max-w-[430px] flex-col items-center gap-3 px-6 py-8 text-center">
        <span className="robot-rock inline-block">
          <Critter kind="patrol" name="patrol" mood="rest" size={96} />
        </span>
        <div className="mt-2 text-title font-semibold">{p.title}</div>
        <div className="text-body text-mute">{p.text}</div>
        {p.since && <pre className="max-w-full font-mono text-meta whitespace-pre-wrap text-mute">{p.since}</pre>}
        <button
          type="button"
          className="mt-2 inline-flex h-12 w-44 cursor-pointer items-center justify-center gap-2 rounded-lg bg-accent text-title font-semibold text-bg"
          onClick={p.onAction}
        >
          <RotateCw className="size-4" />
          {p.action}
        </button>
        <div className="text-body text-mute">{p.hint}</div>
      </div>
      <PullToReload scroller={root} connected={p.connected} />
    </div>
  )
}

export function OutdatedScreen() {
  return (
    <PhoneScreen
      title="patrol was updated"
      text="This screen is older than patrol."
      action="Update"
      onAction={() => location.reload()}
      hint="or pull down to update"
      connected
    />
  )
}

// `at` is the last board's time; 0 means none arrived.
export function DownScreen({ lostAt, at }: { lostAt: number; at: number }) {
  const now = useNow(1000)
  const age = at > 0 ? now - at : 0
  const text = `since ${clock(lostAt)}` + (age > 0 ? ` · last board ${ago(age)} ago` : '')
  if (fullPhone())
    return (
      <PhoneScreen
        title="No connection to patrol"
        text="Check that the phone is online and patrol is running on the Mac."
        since={text}
        action="Retry"
        onAction={reconnect}
        hint="or pull down to reconnect"
        connected={false}
      />
    )
  return (
    <Broken title="patrol is not answering" text={text}>
      <button type="button" className={btn} onClick={reconnect}>
        <RotateCw className="size-3.5" />
        Retry
      </button>
    </Broken>
  )
}
