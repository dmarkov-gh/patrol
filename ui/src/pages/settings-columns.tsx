import type { FocusEvent, ReactNode } from 'react'

import { ArrowUpRight, ChevronRight } from 'lucide-react'
import { useRef, useState } from 'react'

import { unavailable, whyOff } from '../app/key-echo'
import { AutoToggle } from '../features/docker'
import { FOLDS, PinChoice, PLACES, pinsFold, pinsPlace } from '../features/pins'
import { phoneWhy, run } from '../lib/api'
import { match } from '../lib/board'
import { goHash, href } from '../lib/route'
import { useAvailable, useBoard, useHealth, usePersistent } from '../lib/store'
import { textSize } from '../lib/text-size'
import { parseTheme } from '../lib/theme'
import { disarmDrawn } from '../ui/cmd'
import { Columns, useColumnPicks, type Column, type ColumnRow } from '../ui/columns'
import { useRecordRow, type RecordRow } from '../ui/desk-keys'
import { Empty } from '../ui/section'
import { Skeleton } from '../ui/skeleton'
import { Switch } from '../ui/switch'
import { FindField, goColumn, HOME, useFoldKey, useSearchBack } from './columns-parts'
import { intakeOn, leaderName } from './leader/leader'
import { FeatureSwitch } from './patrol/feature'
import { FeatureIcon, featureHref } from './patrol/feature-map'
import { SETTINGS_ROUTE, settingsHref } from './patrol/feature-pages'
import { TextSizeChoice, ThemeChoice, useIntake } from './patrol/settings'
import { SETTINGS_LINKS, settingSections, TEXT_SIZES, THEMES, turnedOff, type Setting } from './patrol/settings-model'

import type { FeatureRow } from '../api/web'
import type { Board } from '../lib/types'
import type { DeskAct } from '../ui/desk'

const LIST_REM = 24
const mark = 'size-3.5'
const RUNNING = 'The last change is still running'

type Section = ReturnType<typeof settingSections>[number]

const labelOf = (options: readonly (readonly [string, string])[], value: string) =>
  options.find(([id]) => id === value)?.[1] ?? value

const onOf = (all: boolean[]) => `${all.filter(Boolean).length} of ${all.length} on`

const useTheme = () => {
  const [stored, setTheme] = usePersistent<unknown>('theme', 'system')
  return { theme: parseTheme(stored), setTheme }
}

// What a section's row says of its settings.
function valueOf(b: Board, { id, settings }: Section, theme: string): string {
  switch (id) {
    case 'theme':
      return labelOf(THEMES, theme)
    case 'text-size':
      return labelOf(TEXT_SIZES, textSize(b.text_size?.size))
    case 'intake':
      return onOf(settings.map(s => intakeOn(b, s.key)))
    case 'power':
      return onOf((b.power?.units ?? []).map(u => !!u.on))
    case 'pins':
      return b.pins ? `${labelOf(PLACES, pinsPlace(b.pins))} · ${labelOf(FOLDS, pinsFold(b.pins))}` : ''
    case 'features': {
      const off = turnedOff(b)
      return off ? `${off} off` : ''
    }
  }
}

const Line = ({ title, end, out }: { title: string; end: string; out?: boolean }) => (
  <span className="flex h-7 items-center gap-2 px-3">
    <span className="min-w-0 flex-1 truncate">{title}</span>
    <span className="flex-none text-12 text-mute tabular-nums">{end}</span>
    <span className="flex w-4 flex-none justify-center text-faint">
      {out ? <ArrowUpRight className={mark} /> : <ChevronRight className={mark} />}
    </span>
  </span>
)

function useRows(b: Board | null, sections: Section[], q = ''): ColumnRow[] {
  const { theme } = useTheme()
  if (!b) return []
  const links = SETTINGS_LINKS.filter(l => match(q, l.label))
  return [
    ...sections.map((s): ColumnRow => ({
      key: s.id,
      title: s.title,
      href: settingsHref(s.id),
      line: <Line title={s.title} end={valueOf(b, s, theme)} />,
    })),
    ...links.map((l, n): ColumnRow => ({
      key: l.id,
      title: l.label,
      href: l.to,
      head: n === 0 && sections.length > 0 && <div className="my-2 border-t border-line" />,
      line: <Line title={l.label} end={l.meta} out />,
      away: () => goHash(l.to),
    })),
  ]
}

// The sections of Settings as Patrol's desk draws them.
export function SettingsPreview() {
  const b = useBoard()
  const rows = useRows(b, b ? settingSections(b) : [])
  if (!b) return <Skeleton />
  return (
    <div>
      {rows.map(r => (
        <div key={r.key}>
          {r.head}
          <a href={r.href} className="block min-w-0 outline-none hover:bg-hover/60 focus-visible:bg-accent/15">
            {r.line}
          </a>
        </div>
      ))}
    </div>
  )
}

const leave = (e: FocusEvent<HTMLElement>) => {
  if (!(e.relatedTarget instanceof Node && e.currentTarget.contains(e.relatedTarget))) disarmDrawn(e.currentTarget)
}

// One setting as a stop of the arrows; a second press waiting in it drops when the focus leaves.
function Row({ name, row, children }: { name: string; row: RecordRow; children: ReactNode }) {
  return (
    <div
      {...useRecordRow(row)}
      data-act-name={name}
      role="presentation"
      onBlur={leave}
      className="border-t border-line first:border-t-0"
    >
      <div data-row-acts>{children}</div>
    </div>
  )
}

const Cells = ({ name, note, children }: { name: string; note?: string; children: ReactNode }) => (
  <div className="flex min-w-0 items-center gap-2 px-3 py-2">
    <span className="min-w-0 flex-1">
      <span className="block truncate">{name}</span>
      {note && <span className="block truncate text-meta text-mute">{note}</span>}
    </span>
    {children}
  </div>
)

// A setting with named values: Enter takes the one after the checked one, the last leads to the first.
function ChoiceRow({ name, acts, children }: { name: string; acts: DeskAct[]; children: ReactNode }) {
  const { ok, reason } = useAvailable()
  const next = acts[(acts.findIndex(a => a.checked) + 1) % acts.length]
  const enter = () => {
    if (next.onSelect) return next.onSelect()
    if (!next.cmd) return
    const why = ok ? phoneWhy(next.cmd) : (reason ?? 'Not available now')
    if (why) unavailable(why)
    else void run(next.cmd, next.args)
  }
  return (
    <Row name={name} row={{ enter, label: next.label, acts }}>
      <Cells name={name}>{children}</Cells>
    </Row>
  )
}

function ThemeRow({ name }: { name: string }) {
  const { theme, setTheme } = useTheme()
  const acts = THEMES.map(([id, label]): DeskAct => ({ label, checked: theme === id, onSelect: () => setTheme(id) }))
  return (
    <ChoiceRow name={name} acts={acts}>
      <ThemeChoice />
    </ChoiceRow>
  )
}

function TextSizeRow({ b, name }: { b: Board; name: string }) {
  const size = textSize(b.text_size?.size)
  const acts = TEXT_SIZES.map(([id, label]): DeskAct => ({
    label,
    checked: size === id,
    cmd: 'text-size',
    args: { size: id },
  }))
  return (
    <ChoiceRow name={name} acts={acts}>
      <TextSizeChoice size={size} />
    </ChoiceRow>
  )
}

function PinsRow({ pins, name }: { pins: NonNullable<Board['pins']>; name: string }) {
  const place = name === 'Place'
  const value = place ? pinsPlace(pins) : pinsFold(pins)
  const acts = place
    ? PLACES.map(([id, label]): DeskAct => ({ label, checked: value === id, cmd: 'pins-place', args: { place: id } }))
    : FOLDS.map(([id, label]): DeskAct => ({ label, checked: value === id, cmd: 'pins-fold', args: { fold: id } }))
  return (
    <ChoiceRow name={name} acts={acts}>
      <PinChoice of={place ? 'place' : 'fold'} value={value} bare />
    </ChoiceRow>
  )
}

function IntakeRow({ b, role }: { b: Board; role: string }) {
  const { on, shown, busy, flip, why } = useIntake(b, role)
  const label = on ? 'Pause intake' : 'Resume intake'
  const enter = () => {
    if (why) unavailable(why)
    else if (busy) unavailable(RUNNING)
    else flip()
  }
  return (
    <Row name={role} row={{ enter, label }}>
      <Cells name={role} note={on ? leaderName(b, role) + ' takes new work' : 'paused'}>
        <Switch small label={'Intake of ' + role} on={shown} disabled={!!why} title={why ?? label} onChange={flip} />
      </Cells>
    </Row>
  )
}

// Clicks the row's own button, or says why it is off.
function press(box: HTMLElement | null) {
  const button = box?.querySelector('button')
  if (!button) return
  if (button.ariaBusy === 'true') unavailable(RUNNING)
  else if (button.matches(':disabled, [aria-disabled="true"]')) unavailable(whyOff(button))
  else button.click()
}

function PowerRow({ b, name }: { b: Board; name: string }) {
  const box = useRef<HTMLDivElement>(null)
  const u = b.power?.units.find(x => x.name === name)
  const what = u?.switch ? 'Turn ' : 'Turn auto '
  return (
    <Row name={name} row={{ enter: () => press(box.current), label: what + (u?.on ? 'off' : 'on') }}>
      <Cells name={name} note={u?.on ? 'on' : 'off'}>
        <div ref={box}>
          <AutoToggle b={b} name={name} />
        </div>
      </Cells>
    </Row>
  )
}

function FeatureSettingRow({ f, features }: { f: FeatureRow; features: FeatureRow[] }) {
  const box = useRef<HTMLDivElement>(null)
  const [armed, setArmed] = useState(false)
  const by = f.off_by && f.off_by !== f.name ? f.off_by : undefined
  let label = f.off_by ? 'Turn on' : 'Turn off'
  if (by) label = 'why it is off'
  else if (armed) label = 'again: Turn off ' + f.name
  const enter = () => (by ? unavailable('Off: you turned off ' + by, 'idle') : press(box.current))
  return (
    <Row name={f.name} row={{ enter, label, acts: [{ label: 'Open feature', href: featureHref(f.name) }] }}>
      <div ref={box}>
        <FeatureSwitch
          f={f}
          features={features}
          onArm={setArmed}
          lead={
            <a href={featureHref(f.name)} className="flex min-w-0 items-center gap-2 text-body hover:underline">
              <FeatureIcon f={f} className="size-3.5 flex-none text-mute" />
              <span className="truncate">{f.name}</span>
              <span className="flex-none text-meta text-mute">{f.off_by ? 'off' : 'on'}</span>
            </a>
          }
        />
      </div>
    </Row>
  )
}

// The features keep the order they had when the section opened; one that comes later goes last.
function FeatureRows({ b, settings }: { b: Board; settings: Setting[] }) {
  const features = b.features ?? []
  const names = settings.map(s => s.key)
  const [opened] = useState(() => settingSections(b).flatMap(s => (s.id === 'features' ? s.settings : [])))
  const kept = opened.map(s => s.key).filter(n => names.includes(n))
  return [...new Set([...kept, ...names])].map(name => {
    const f = features.find(x => x.name === name)
    return f && <FeatureSettingRow key={name} f={f} features={features} />
  })
}

function SectionRows({ b, section: { id, settings } }: { b: Board; section: Section }) {
  if (id === 'features') return <FeatureRows b={b} settings={settings} />
  return settings.map(({ key, name }) => {
    if (id === 'theme') return <ThemeRow key={key} name={name} />
    if (id === 'text-size') return <TextSizeRow key={key} b={b} name={name} />
    if (id === 'intake') return <IntakeRow key={key} b={b} role={key} />
    if (id === 'power') return <PowerRow key={key} b={b} name={key} />
    return b.pins && <PinsRow key={key} pins={b.pins} name={name} />
  })
}

const SectionHead = ({ section: { id, title, settings } }: { section: Section }) => (
  <h2 className="truncate px-3 py-2 text-12 text-mute">
    <span className="uppercase">{title}</span>
    {id === 'theme' && ' · kept by this browser'}
    {id === 'features' && ` ${settings.length}`}
  </h2>
)

// The sections the words find: by the title with every setting, else with the settings they name.
const findIn = (all: Section[], q: string): Section[] =>
  all.flatMap(s => {
    if (match(q, s.title)) return [s]
    const settings = s.settings.filter(x => match(q, x.name))
    return settings.length ? [{ ...s, settings }] : []
  })

// Settings and one section of it as columns under Patrol's hero; `route` is what follows the Settings route.
export function SettingsColumns({ route: [id] }: { route: string[] }) {
  const b = useBoard()
  const [q, setQ] = useState('')
  const all = b ? settingSections(b) : []
  const found = findIn(all, q)
  const rows = useRows(b, found, q)
  const { picks, pick, hold } = useColumnPicks({ settings: id })
  const { gone } = useHealth()
  const fold = useFoldKey()

  const search = useSearchBack(settingsHref(), id)

  const shown = id ?? (rows.find(r => r.key === picks.settings) ?? rows.at(0))?.key
  const section = found.find(s => s.id === shown) ?? all.find(s => s.id === shown)
  const none = b ? <p className="px-3 py-3 text-12h text-faint">Nothing matches.</p> : <Skeleton />

  const list: Column = {
    id: 'settings',
    name: 'settings',
    title: 'Settings',
    href: settingsHref(),
    rem: LIST_REM,
    rows,
    find: { q, setQ },
    keys: [fold],
    body: rows.length ? undefined : none,
    head: <FindField q={q} setQ={setQ} label="Search settings" placeholder="Setting or feature" />,
  }

  const contentOf = (): Column[] => {
    if (!shown) return []
    const keys = [{ letter: '/', label: 'find', hint: true, run: search }, fold]
    if (b && section)
      return [
        {
          id: section.id,
          name: 'settings',
          title: section.title,
          href: settingsHref(section.id),
          marks: true,
          main: ['[data-record-row]'],
          head: <SectionHead section={section} />,
          body: <SectionRows b={b} section={section} />,
          keys,
        },
      ]
    const link = SETTINGS_LINKS.find(l => l.id === shown)
    if (link)
      return [
        {
          id: link.id,
          name: 'settings',
          title: link.label,
          href: '',
          body: <Empty>Opens on a page of its own.</Empty>,
        },
      ]
    return [
      {
        id: shown,
        name: 'settings',
        title: 'Settings',
        href: href(...SETTINGS_ROUTE, shown),
        body: b ? <Empty>Nothing here now.</Empty> : <Skeleton />,
        keys,
      },
    ]
  }

  return (
    <Columns
      columns={[list, ...contentOf()]}
      at={id ? 1 : 0}
      home={HOME}
      picks={picks}
      onPick={pick}
      onShow={hold}
      onGo={goColumn}
      keys={!gone}
      widens
    />
  )
}
