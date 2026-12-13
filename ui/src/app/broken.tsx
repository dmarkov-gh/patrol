import { ArrowLeftRight, RotateCw } from 'lucide-react'
import { type ReactNode } from 'react'

import { reconnect, useNow } from '../lib/store'
import { Critter } from '../scene/critter'

export const btn =
  'inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-lg border border-line bg-panel px-2.5 text-[12px] font-medium hover:bg-hover'

export function Broken({ title, text, children }: { title: string; text?: string; children: ReactNode }) {
  return (
    <div className="flex justify-center px-3 py-8">
      <div className="flex w-full max-w-[430px] flex-col items-center gap-3 rounded-lg border border-line bg-bg px-3 py-6 text-center">
        <span className="robot-rock inline-block">
          <Critter kind="patrol" name="patrol" mood="asks" size={72} />
        </span>
        <div className="text-[14px] font-semibold">{title}</div>
        {text && (
          <pre className="max-w-full font-mono text-[12px] break-words whitespace-pre-wrap text-fail">{text}</pre>
        )}
        <div className="flex gap-2">{children}</div>
      </div>
    </div>
  )
}

export function NarrowScreen({ width, target }: { width: number; target: number }) {
  const left = target - width
  return (
    <div role="alert" className="fixed inset-0 z-[70] flex flex-col justify-center overflow-auto bg-bg">
      <Broken title="Widen the window">
        <div className="flex w-full max-w-56 flex-col items-center gap-2 text-center text-[12px] text-mute">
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

// `at` is the last board's time; 0 means none arrived.
export function DownScreen({ lostAt, at }: { lostAt: number; at: number }) {
  const now = useNow(1000)
  const age = at > 0 ? now - at : 0
  const text = `since ${clock(lostAt)}` + (age > 0 ? ` · last board ${ago(age)} ago` : '')
  return (
    <Broken title="patrol is not answering" text={text}>
      <button type="button" className={btn} onClick={reconnect}>
        <RotateCw className="size-3.5" />
        Retry
      </button>
    </Broken>
  )
}
