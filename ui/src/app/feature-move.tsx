import { Power, X } from 'lucide-react'
import { useRef } from 'react'

import { useConfig } from '../features/app'
import { useBoard } from '../lib/store'
import { settingsHref } from '../pages/patrol/feature-pages'
import { SettingReadLine } from '../pages/patrol/setting-line'
import { ENABLE, settingGroups, switchValue } from '../pages/patrol/settings-model'
import { Cmd } from '../ui/cmd'
import { useHeldCommand } from '../ui/held'
import { plural } from '../ui/text'
import { cap, useCapKeys } from './move-keys'

import type { FeatureRow } from '../api/web'
import type { ConfigRead } from '../features/app'
import type { Board } from '../lib/types'

const SHOWN = 3
const CARD = 'overflow-hidden rounded-lg border border-line'

// What the buttons and the text above already say, and the key every feature has for its icon.
const SAID = new Set([ENABLE, 'what', 'icon'])

type Read = Pick<ConfigRead, 'view' | 'err'>

// The first settings of the feature, those of SAID apart; nothing for a feature without any.
function SettingsCard({ name, read: { view, err }, keys }: { name: string; read: Read; keys: boolean }) {
  const b = useBoard()
  if (!view)
    return err ? (
      <p role="alert" className="tone t-fail break-words">
        couldn’t read its settings: {err}
      </p>
    ) : (
      <div aria-busy className={CARD + ' flex flex-col gap-2.5 p-3'}>
        <div className="shimmer h-4 w-4/5 rounded" />
        <div className="shimmer h-4 w-3/5 rounded" />
      </div>
    )
  const group = settingGroups(view).find(g => g.feature === name)
  const rows = [...(group?.switches ?? []), ...(group?.keys ?? [])].filter(r => !SAID.has(r.key))
  if (!rows.length) return null
  const more = rows.length - SHOWN
  return (
    <div data-setting-card className={CARD}>
      <div className="px-3 py-2 text-12 font-semibold tracking-wide text-mute uppercase">
        settings · {plural(rows.length, 'key')}
      </div>
      {rows.slice(0, SHOWN).map(r => (
        <div key={r.key} className="border-t border-line">
          <SettingReadLine feature={name} row={r} value={b && 'values' in r ? switchValue(b, r) : undefined} />
        </div>
      ))}
      {more > 0 && (
        <div className="border-t border-line px-3 py-2 text-12h text-mute">
          {more} more {more === 1 ? 'key' : 'keys'} ·{' '}
          <a
            href={settingsHref(name)}
            className="-my-1.5 inline-flex min-h-6 items-center gap-1 text-accent hover:underline phone:-my-2.5 phone:min-h-8"
          >
            all in Settings
            {keys && cap('s')}
          </a>
        </div>
      )}
    </div>
  )
}

const answered = (name: string) => (b: Board) =>
  Promise.resolve(!b.features?.some(f => f.name === name && f.new && f.off_by === name))

// What a new feature does, its settings and the two answers; in Bridge `a` turns it on and `r` keeps it off, one press
// each, and `s` opens all its settings.
export function FeatureMoveCard({ f, read }: { f: FeatureRow; read: Read }) {
  const box = useRef<HTMLDivElement>(null)
  const keys = useCapKeys(box)
  const lock = 'feature-new:' + f.name
  const on = useHeldCommand(lock, 'on')
  const off = useHeldCommand(lock, 'off')
  const turnOn = { state: 'on' as const, name: f.name }
  const keepOff = { state: 'off' as const, name: f.name }
  const over = answered(f.name)
  return (
    <div ref={box} className="flex min-w-0 flex-col gap-2 text-12h">
      {f.what && <p className="break-words">{f.what}</p>}
      <SettingsCard name={f.name} read={read} keys={keys} />
      <div className="flex flex-wrap items-center gap-2">
        <Cmd
          cmd="feature"
          args={turnOn}
          onPress={() => void on.send('feature', turnOn, undefined, undefined, over)}
          busy={on.held}
          track={false}
          icon={<Power className="size-3.5" />}
          label="Turn on"
          tone="you"
          cue={keys ? cap('a') : undefined}
          title={'Turn on ' + f.name}
        />
        <Cmd
          cmd="feature"
          args={keepOff}
          onPress={() => void off.send('feature', keepOff, undefined, undefined, over)}
          busy={off.held}
          track={false}
          icon={<X className="size-3.5" />}
          label="Keep off"
          cue={keys ? cap('r') : undefined}
          title={'Keep ' + f.name + ' off'}
        />
      </div>
    </div>
  )
}

export function FeatureMove({ f }: { f: FeatureRow }) {
  return <FeatureMoveCard f={f} read={useConfig()} />
}
