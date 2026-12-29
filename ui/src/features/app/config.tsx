import clsx from 'clsx'
import { useCallback, useEffect, useEffectEvent, useRef, useState } from 'react'

import { Cmd, configAnchor, errorText, getConfig, recordKey, useBoard, useHeldCommand, usePersistent } from '../../sdk'
import { SEG_BOX, segCls, Switch, switchValue } from '../../sdk/patrol'

import type { Board, ConfigRow, ConfigSection, ConfigView, SwitchRow } from '../../sdk'

type AnchorKey = { section: string; key?: string }

// The key an anchor names: exactly, else the first of its `key[i]` and `key.…` rows; a known section without it comes
// alone. A section missing from `sections` is gone: the only key so named is it.
export function anchorKey(sections: ConfigSection[], anchor: string): AnchorKey | undefined {
  if (!anchor.startsWith('config-')) return undefined
  const all = sections.flatMap(s => s.rows.map(r => ({ section: s.name, key: r.key, at: configAnchor(s.name, r.key) })))
  const hit = all.find(x => x.at === anchor) ?? all.find(x => x.at.startsWith(anchor + '-'))
  if (hit) return { section: hit.section, key: hit.key }
  const longest = <T,>(xs: T[], size: (x: T) => number) => {
    const max = Math.max(...xs.map(size))
    return xs.filter(x => size(x) === max)
  }
  const named = sections.filter(s => anchor.startsWith(configAnchor(s.name, '')))
  if (named.length) return { section: longest(named, s => s.name.length)[0].name }
  const slug = (key: string) => configAnchor('', key).slice(configAnchor('', '').length - 1)
  const ends = longest(
    all.filter(x => anchor.endsWith(slug(x.key))),
    x => slug(x.key).length,
  )
  return ends.length === 1 ? { section: ends[0].section, key: ends[0].key } : undefined
}

export type ConfigMode = 'all' | 'set'

export const useConfigMode = () => usePersistent<ConfigMode>('config:mode', 'all')

const CONFIG_MODES: [ConfigMode, string][] = [
  ['all', 'All'],
  ['set', 'Set only'],
]

export function ConfigModeToggle({ value, onChange }: { value: ConfigMode; onChange: (m: ConfigMode) => void }) {
  return (
    <span role="radiogroup" aria-label="Settings shown" className={SEG_BOX}>
      {CONFIG_MODES.map(([id, label]) => (
        <button
          key={id}
          type="button"
          role="radio"
          aria-checked={value === id}
          onClick={() => onChange(id)}
          className={clsx('h-6 cursor-pointer px-2 text-12 whitespace-nowrap', segCls(value === id))}
        >
          {label}
        </button>
      ))}
    </span>
  )
}

const RUNS = new Set(['queued', 'running'])

// What the board says of the switches and of the keys that wait: a change of it makes the read config stale.
function stampOf(b: Board, switches: SwitchRow[]): string {
  const names = new Set(switches.flatMap(s => s.values.map(v => v.command)))
  const ended = (b.commands ?? []).filter(c => names.has(c.cmd) && !RUNS.has(c.state))
  return JSON.stringify([
    b.config_pending ?? [],
    switches.map(s => switchValue(b, { ...s, value: undefined, set: false })),
    ended.map(c => [c.cmd, c.target, c.ts]),
  ])
}

// The config in effect with the switches of every feature, read again once the board says something of it changed.
export function useConfig() {
  const b = useBoard()
  const [view, setView] = useState<ConfigView | null>(null)
  const [err, setErr] = useState('')
  const reload = useCallback(async () => {
    const now = await getConfig()
    setView(now)
    setErr('')
    return now
  }, [])
  const load = useEffectEvent((signal: AbortSignal) => {
    getConfig(signal).then(
      now => {
        setView(now)
        setErr('')
      },
      (e: unknown) => signal.aborted || setErr(errorText(e)),
    )
  })
  useEffect(() => {
    const ac = new AbortController()
    load(ac.signal)
    return () => ac.abort()
  }, [])
  const stamp = b && view ? stampOf(b, view.switches ?? []) : undefined
  const seen = useRef<string>(undefined)
  useEffect(() => {
    if (stamp === undefined || seen.current === stamp) return
    const first = seen.current === undefined
    seen.current = stamp
    if (first) return
    const ac = new AbortController()
    load(ac.signal)
    return () => ac.abort()
  }, [stamp])
  return { view, err, reload }
}

export type ConfigRead = ReturnType<typeof useConfig>

type Reload = () => Promise<ConfigView>

const CONFIG_SET = 'config-set'

type EditProps = {
  section: string
  row: ConfigRow
  hash: string // of the file the row was read from
  reload: Reload
  keyed?: boolean // Bridge: its keys on the controls and a second press for the default
  onArm?: (on: boolean) => void
}

// The change of a key: busy until the file has changed; a refusal reads the file again.
function useConfigSet({ section, row, hash, reload }: EditProps) {
  const key = `${section}.${row.key}`
  const { held, kept, send } = useHeldCommand('config:' + key, key)
  const failed = useBoard()?.commands?.find(c => c.cmd === CONFIG_SET && c.target === key && c.state === 'failed')
  const failedAt = failed?.ts
  // A failed read leaves the row as it is.
  const refresh = useEffectEvent(() => void reload().catch(() => undefined))
  useEffect(() => {
    if (failedAt !== undefined) refresh()
  }, [failedAt])
  const change = (to?: string) =>
    void send(
      CONFIG_SET,
      { key, sha256: hash, ...(to !== undefined && { value: to }) },
      { text: to },
      undefined,
      async () => (await reload()).hash !== hash,
    )
  return { key, held, kept, change, refused: failed && !held ? failed.error || 'patrol did not write it' : undefined }
}

const Refused = ({ children }: { children: string }) => (
  <div role="alert" className="break-words text-fail">
    {children.split('`').map((part, i) =>
      i % 2 ? (
        <code key={i} className="font-mono">
          {part}
        </code>
      ) : (
        part
      ),
    )}
  </div>
)

type BackProps = Pick<EditProps, 'row' | 'keyed' | 'onArm'> & {
  name: string
  held: boolean
  going: boolean // the way back is what was sent
  onBack: () => void
}

const BackToDefault = ({ row, name, keyed, held, going, onArm, onBack }: BackProps) => (
  <span data-config-default className="contents">
    <Cmd
      cmd=""
      label="Back to default"
      cue={keyed && recordKey('x')}
      confirm={keyed ? `Remove ${name} from the config file?` : undefined}
      safe
      inert={!row.set && !held}
      title={row.set ? 'Remove the key from the config file' : 'The file does not set this key'}
      busy={held && going}
      disabled={held && !going}
      onArm={onArm}
      onPress={onBack}
    />
  </span>
)

// The parts of a yes/no key: its switch, the way back to the default while the file sets it, and why patrol refused.
// `turn` and `askBack` press them.
export function useConfigFlip(props: EditProps) {
  const { row, keyed, onArm } = props
  const { key, held, kept, change, refused } = useConfigSet(props)
  const box = useRef<HTMLSpanElement>(null)
  const sent = kept?.text
  const on = (sent ?? row.value) === 'true'
  const turn = () => {
    if (!held) change(String(!on))
  }
  return {
    held,
    turn,
    askBack: () => box.current?.querySelector('button')?.click(),
    flip: <Switch small label={key} on={on} busy={held && sent !== undefined} onChange={turn} />,
    back: row.set && (
      <span ref={box} className="contents">
        <BackToDefault
          row={row}
          name={key}
          keyed={keyed}
          held={held}
          going={sent === undefined}
          onArm={onArm}
          onBack={() => {
            // The button leaves with the key; its row keeps the focus.
            box.current?.closest<HTMLElement>('[data-record-row]')?.focus({ preventScroll: true })
            change()
          }}
        />
      </span>
    ),
    refusal: refused && <Refused>{refused}</Refused>,
  }
}

const UNITS: { [unit: string]: number } = { ns: 1, us: 1e3, µs: 1e3, μs: 1e3, ms: 1e6, s: 1e9, m: 6e10, h: 3.6e12 }
const SPAN = /(\d+\.?\d*|\.\d+)(ns|us|µs|μs|ms|s|m|h)/g
const DURATION = /^[+-]?(?:0|(?:(?:\d+\.?\d*|\.\d+)(?:ns|us|µs|μs|ms|s|m|h))+)$/

// The nanoseconds of a duration as Go reads it, undefined for what it does not.
function lengthOf(text: string): number | undefined {
  if (!DURATION.test(text)) return undefined
  const sum = [...text.matchAll(SPAN)].reduce((n, [, count, unit]) => n + Number(count) * UNITS[unit], 0)
  return Math.round(text.startsWith('-') ? -sum : sum)
}

// `text` as patrol writes it, and whether the file already says so: such a write would never end the busy state.
function writtenOf(row: ConfigRow, text: string): { value: string; same: boolean } {
  const trimmed = text.trim()
  if (!trimmed) return { value: '', same: true }
  if (row.edit !== 'duration') {
    const value = String(Number(trimmed))
    return { value, same: value === row.value }
  }
  const length = lengthOf(trimmed)
  return {
    value: length === 0 && row.zero ? '0s' : trimmed,
    same: trimmed === row.value || (length !== undefined && length === lengthOf(row.value)),
  }
}

// The value of a number or a duration: a field, Save and the way back to the default.
export function ConfigEdit(props: EditProps) {
  const { row, keyed, onArm } = props
  const { key, held, kept, change, refused } = useConfigSet(props)
  const [typed, setTyped] = useState<string>()
  const [was, setWas] = useState(row.value)
  if (was !== row.value) {
    setWas(row.value)
    setTyped(undefined)
  }

  const text = typed ?? kept?.text ?? row.value
  const number = row.edit !== 'duration'
  const { value, same } = writtenOf(row, text)
  const save = () => {
    if (!same && !held) change(value)
  }
  return (
    <div
      data-config-edit
      data-unsent={(typed !== undefined && !same && !held) || undefined}
      className="flex min-w-0 flex-col gap-1 py-1"
    >
      <div className="flex flex-wrap items-center gap-2">
        {keyed && recordKey('e')}
        <input
          type={number ? 'number' : 'text'}
          min={number ? Number(!row.zero) : undefined}
          step={row.edit === 'float' ? 'any' : undefined}
          inputMode={row.edit === 'int' ? 'numeric' : undefined}
          value={text}
          readOnly={held}
          aria-label={'New value of ' + key}
          onChange={e => setTyped(e.target.value)}
          onKeyDown={e => {
            if (e.key !== 'Enter' || e.nativeEvent.isComposing) return
            e.preventDefault()
            if (!e.repeat) save()
          }}
          className="h-7 w-20 rounded-lg border border-line bg-raised px-2 font-mono text-12h outline-none focus:border-accent phone:h-[44px] phone:w-16"
        />
        <Cmd
          cmd=""
          solid
          label="Save"
          cue={keyed && <span aria-hidden>⏎</span>}
          inert={same && !held}
          title={same ? 'Type another value first' : `Write ${value} to the config file`}
          busy={held && kept?.text !== undefined}
          disabled={held && kept?.text === undefined}
          onPress={save}
        />
        <BackToDefault
          row={row}
          name={key}
          keyed={keyed}
          held={held}
          going={kept?.text === undefined}
          onArm={onArm}
          onBack={() => {
            setTyped(undefined)
            change()
          }}
        />
      </div>
      {row.zero && <div className="text-mute">0 = {row.zero}</div>}
      {refused && <Refused>{refused}</Refused>}
    </div>
  )
}
