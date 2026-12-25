import clsx from 'clsx'
import { ChevronRight } from 'lucide-react'
import { useState } from 'react'

import { AutoToggle } from '../../features/docker'
import { pinsFold, pinsPlace, PinsSettings, SEG_BOX, segCls } from '../../features/pins'
import { run } from '../../lib/api'
import { fullPhone } from '../../lib/entry'
import { href, usePanel } from '../../lib/route'
import { useAvailable, useBoard, usePersistent } from '../../lib/store'
import { textSize } from '../../lib/text-size'
import { parseTheme, type Theme } from '../../lib/theme'
import { useAction } from '../../ui/cmd'
import { PageHead } from '../../ui/page-head'
import { Switch } from '../../ui/switch'
import { ShowMore, useShown } from '../../ui/windowed-list'
import { intakeFlip, intakeOn, LEADERS, leaderName } from '../leader/leader'
import { Block, FeatureSwitch } from './feature'
import { FeatureIcon, featureHref } from './feature-map'
import { PAGE_LABELS, pageRoute } from './feature-pages'

import type { FeatureRow } from '../../api/web'
import type { Board } from '../../lib/types'

const THEMES: [Theme, string][] = [
  ['system', 'System'],
  ['dark', 'Dark'],
  ['light', 'Light'],
]

const ROW = 'flex min-w-0 items-center gap-2 border-t border-line px-3 py-2 text-body first:border-t-0'

// The theme is the browser's own: the app shell follows the same stored key.
function ThemeBlock() {
  const [stored, setTheme] = usePersistent<unknown>('theme', 'system')
  const theme = parseTheme(stored)
  return (
    <Block id="settings-theme" title="Theme">
      {/* Keeps the row's `first:` match under the heading. */}
      <div>
        <div className={ROW}>
          <span role="radiogroup" aria-label="Theme" className={SEG_BOX}>
            {THEMES.map(([id, label]) => (
              <button
                key={id}
                type="button"
                role="radio"
                aria-checked={theme === id}
                onClick={() => setTheme(id)}
                className={clsx('h-7 cursor-pointer px-2.5 text-12 font-medium', segCls(theme === id))}
              >
                {label}
              </button>
            ))}
          </span>
          <span className="text-meta text-mute">this browser</span>
        </div>
      </div>
    </Block>
  )
}

const TEXT_SIZES: ['default' | 'large' | 'larger', string][] = [
  ['default', 'Default'],
  ['large', 'Large'],
  ['larger', 'Larger'],
]

function TextSizeBlock({ size }: { size: string }) {
  const { ok, reason } = useAvailable()
  return (
    <Block id="settings-text-size" title="Text size">
      <div>
        <div className={ROW}>
          <span role="radiogroup" aria-label="Text size" className={SEG_BOX}>
            {TEXT_SIZES.map(([id, label]) => (
              <button
                key={id}
                type="button"
                role="radio"
                aria-checked={size === id}
                disabled={!ok}
                title={reason ?? undefined}
                onClick={() => void run('text-size', { size: id })}
                className={clsx('h-7 cursor-pointer px-2.5 text-12 font-medium', segCls(size === id))}
              >
                {label}
              </button>
            ))}
          </span>
        </div>
      </div>
    </Block>
  )
}

// The knob moves on the click and stays there until the board shows the command done.
function IntakeRow({ b, role }: { b: Board; role: string }) {
  const on = intakeOn(b, role)
  const { busy, fire } = useAction('intake', intakeFlip(role, on))
  const [want, setWant] = useState(on)
  const { ok, reason } = useAvailable()
  return (
    <div className={ROW}>
      <span className="min-w-0 flex-1">
        <span className="block truncate">{role}</span>
        <span className="block truncate text-meta text-mute">
          {on ? leaderName(b, role) + ' takes new work' : 'paused'}
        </span>
      </span>
      <Switch
        small
        label={'Intake of ' + role}
        on={busy ? want : on}
        disabled={!ok}
        title={reason ?? (on ? 'Pause intake' : 'Resume intake')}
        onChange={next => {
          if (busy) return
          setWant(next)
          void fire()
        }}
      />
    </div>
  )
}

// What is off leads, each turned-off feature before the ones it holds.
function switchRows(features: FeatureRow[]) {
  const rank = (f: FeatureRow) => (f.off_by ? `0 ${f.off_by} ${f.off_by === f.name ? 0 : 1}` : '1')
  return features.filter(f => f.switch || f.off_by).sort((a, b) => rank(a).localeCompare(rank(b)))
}

function FeaturesBlock({ features }: { features: FeatureRow[] }) {
  const rows = switchRows(features)
  const { shown, hidden, more } = useShown(rows)
  return (
    <Block id="settings-features" title="Features" count={rows.length}>
      <div>
        {shown.map(f => (
          <FeatureSwitch
            key={f.name}
            f={f}
            features={features}
            lead={
              <a href={featureHref(f.name)} className="flex min-w-0 items-center gap-2 text-body hover:underline">
                <FeatureIcon f={f} className="size-3.5 flex-none text-mute" />
                <span className="truncate">{f.name}</span>
              </a>
            }
          />
        ))}
      </div>
      <ShowMore hidden={hidden} onShow={more} />
    </Block>
  )
}

function LinkRow({ to, label, meta }: { to: string; label: string; meta: string }) {
  return (
    <a data-list-row href={to} className={clsx(ROW, 'hover:bg-hover')}>
      <span className="min-w-0 flex-1">
        <span className="block truncate">{label}</span>
        <span className="block text-meta text-mute">{meta}</span>
      </span>
      <ChevronRight className="size-3.5 flex-none text-faint" />
    </a>
  )
}

// Every choice the user changes by hand in one place, and links to the records edited on their own pages.
export function SettingsPage() {
  const b = useBoard()
  const panel = usePanel()
  if (!b) return null
  const units = b.power?.units ?? []
  return (
    <div className="flex min-w-0 flex-col gap-3">
      <div className={clsx(panel && 'px-3 pt-2')}>
        <PageHead title={PAGE_LABELS.settings} />
      </div>
      <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] items-start gap-3 @3xl:grid-cols-2">
        <div className="flex min-w-0 flex-col gap-3">
          <ThemeBlock />
          {!fullPhone() && <TextSizeBlock size={textSize(b.text_size?.size)} />}
          <Block id="settings-intake" title="Intake">
            <div>
              {LEADERS.map(role => (
                <IntakeRow key={role} b={b} role={role} />
              ))}
            </div>
          </Block>
          {units.length > 0 && (
            <Block id="settings-power" title="Power">
              <div>
                {units.map(u => (
                  <div key={u.name} className={ROW}>
                    <span className="min-w-0 flex-1 truncate font-mono">{u.name}</span>
                    <AutoToggle b={b} name={u.name} />
                  </div>
                ))}
              </div>
            </Block>
          )}
          {b.pins && (
            <Block id="settings-pins" title="Pins">
              <PinsSettings place={pinsPlace(b.pins)} fold={pinsFold(b.pins)} />
            </Block>
          )}
          <Block id="settings-more" title="More">
            <div>
              <LinkRow to={href(...pageRoute('config'))} label="Config" meta="config.yml in effect, read only" />
              <LinkRow to={href(...pageRoute('instructions'))} label="Instructions" meta="For repos and agents" />
              <LinkRow to={href('reviews') + '#sq-rules'} label="Review rules" meta="On the inspector's page" />
              <LinkRow to="#/patrol/feature/remote#page-tailnet" label="Paired devices" meta="On the remote feature" />
            </div>
          </Block>
        </div>
        <FeaturesBlock features={b.features ?? []} />
      </div>
    </div>
  )
}
