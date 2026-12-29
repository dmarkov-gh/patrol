import type { ReactNode } from 'react'

import { useState } from 'react'
import clsx from 'clsx'

import { Cmd, phoneWhy } from '../../sdk'
import { SEG_BOX, segCls } from '../../sdk/patrol'
import { Holders } from './holders'

import type { AwakeView } from '../../sdk'

type Mode = 'off' | 'system' | 'display'
type Hours = '0' | '1' | '4' | '8'

const MODES: [Mode, string][] = [
  ['off', 'Off'],
  ['system', 'Mac'],
  ['display', 'Mac + screen'],
]

const HOURS: [Hours, string][] = [
  ['0', 'No limit'],
  ['1', '1h'],
  ['4', '4h'],
  ['8', '8h'],
]

const MODE_LINE: Record<Mode, string> = {
  off: 'Mac sleeps as usual',
  system: 'Mac stays awake, screen may turn off',
  display: 'Mac and screen stay awake',
}

const modeOf = (m?: string): Mode => (m === 'system' || m === 'display' ? m : 'off')

// With the mode off the Mac sleeps as usual only when a good reading shows no holder.
function offLine(view: AwakeView | undefined): string {
  const kinds = (view?.holders ?? []).flatMap(h => h.kinds)
  if (kinds.some(k => k !== 'PreventUserIdleDisplaySleep')) return 'Mac is kept awake'
  if (kinds.length) return 'Screen is kept on'
  return view?.at && !view.error ? MODE_LINE.off : 'Awake mode off'
}

const hourMinute = (epoch: number) =>
  new Date(epoch * 1000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })

// The shortest limit that covers the time left until `until`, so a new mode keeps the running one's end or a bit more.
const carried = (until: number): Hours => {
  const left = until - Date.now() / 1000
  return (['1', '4', '8'] as const).find(h => Number(h) * 3600 >= left) ?? '8'
}

const seg = (picked: boolean) => clsx('h-8! flex-auto justify-center', segCls(picked))

const selected = (on: boolean) => (on ? <span className="sr-only">selected</span> : undefined)

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div role="group" aria-label={label} className="flex items-center gap-3">
      <span className="w-12 flex-none text-12h text-mute">{label}</span>
      <div className={clsx(SEG_BOX, 'min-w-0 flex-1')}>{children}</div>
    </div>
  )
}

// The Mac's lock and screen, what keeps it awake and the user's awake mode with its end; `waits` are the features held
// while it is locked.
export function Mac({ view, waits }: { view: AwakeView | undefined; waits: string[] }) {
  const mode = modeOf(view?.mode)
  const [picked, setPicked] = useState<Hours>()
  const hours: Hours = picked ?? (mode !== 'off' && view?.until ? carried(view.until) : '0')
  const phone = phoneWhy('awake-mode')
  return (
    <div className="grid gap-3 px-3 py-3 @2xl:grid-cols-2 @2xl:gap-6">
      <div className="flex min-w-0 flex-col gap-2">
        <p className="text-body" data-state>
          <span className="font-semibold">{view?.locked ? 'Locked' : 'Unlocked'}</span>
          <span className="text-mute"> · {view?.display_off ? 'screen off' : 'screen on'}</span>
        </p>
        {waits.length > 0 && <p className="text-12h text-mute">While the Mac is locked, {waits.join(', ')} wait.</p>}
        <Holders view={view} />
      </div>
      <div className="flex min-w-0 flex-col gap-2">
        <Row label="Awake">
          {MODES.map(([m, label]) => (
            <Cmd
              key={m}
              cmd="awake-mode"
              args={{ mode: m, hours }}
              label={label}
              cue={selected(m === mode)}
              className={seg(m === mode)}
            />
          ))}
        </Row>
        <Row label="For">
          {HOURS.map(([h, label]) => (
            <Cmd
              key={h}
              cmd="awake-mode"
              args={{ mode, hours: h }}
              label={label}
              cue={selected(h === hours)}
              className={seg(h === hours)}
              onPress={mode === 'off' ? () => setPicked(h) : undefined}
              onDone={ok => ok && setPicked(h)}
            />
          ))}
        </Row>
        <p className="text-12h text-mute" data-mode>
          {mode === 'off' ? offLine(view) : MODE_LINE[mode]}
          {mode !== 'off' && view?.until ? ' · until ' + hourMinute(view.until) : ''}
        </p>
        {view?.error && <p className="t-fail text-12h text-[var(--t)]">{view.error}</p>}
        {phone && <p className="text-12h text-mute">{phone}</p>}
      </div>
    </div>
  )
}
