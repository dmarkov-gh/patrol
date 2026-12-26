import clsx from 'clsx'
import { ChevronRight, FileCheck, List, Pencil } from 'lucide-react'
import { type ReactNode, useCallback, useEffect, useEffectEvent, useState } from 'react'

import {
  Cmd,
  configAnchor,
  Empty,
  errorText,
  getConfig,
  HeadChips,
  ModeToggle,
  modeActs,
  PageHead,
  pageLabel,
  recordKey,
  useAnchor,
  useAnchorFlash,
  useBoard,
  useHeldCommand,
  usePanel,
  usePersistent,
} from '../../sdk'

import type { ConfigRow, ConfigSection, ConfigView } from '../../sdk'

export type ConfigMode = 'all' | 'set'

const setRows = (s: ConfigSection) => s.rows.filter(r => r.set)

export const setCount = (s: ConfigSection) => setRows(s).length

export const shownSections = (view: ConfigView, mode: ConfigMode) =>
  mode === 'set' ? view.sections.filter(s => setCount(s) > 0) : view.sections

type AnchorKey = { section: string; key?: string }

// The key an anchor names: exactly, else the first of its `key[i]` and `key.…` rows, a `shown` one first; a known section
// without it comes alone. A section missing from `sections`, the unfiltered ones, is gone: the only key so named is it.
export function anchorKey(
  sections: ConfigSection[],
  anchor: string,
  shown: (r: ConfigRow) => boolean = () => true,
): AnchorKey | undefined {
  if (!anchor.startsWith('config-')) return undefined
  const all = sections.flatMap(s =>
    s.rows.map(r => ({ section: s.name, key: r.key, at: configAnchor(s.name, r.key), shown: shown(r) })),
  )
  const under = all.filter(x => x.at.startsWith(anchor + '-'))
  const hit = all.find(x => x.at === anchor) ?? under.find(x => x.shown) ?? under.at(0)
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

export const useConfigMode = () => usePersistent<ConfigMode>('config:mode', 'all')

const CONFIG_MODES: [ConfigMode, ReactNode, string][] = [
  ['all', <List key="all" className="size-3.5" />, 'All values'],
  ['set', <FileCheck key="set" className="size-3.5" />, 'Set in the file'],
]

export function ConfigModeToggle({ value, onChange }: { value: ConfigMode; onChange: (m: ConfigMode) => void }) {
  return <ModeToggle value={value} onChange={onChange} options={CONFIG_MODES} />
}

// The effective config read from the site's file: `set` rows come from the file, the rest are code defaults.
export function useConfig() {
  const [view, setView] = useState<ConfigView | null>(null)
  const [err, setErr] = useState('')
  useEffect(() => {
    const ac = new AbortController()
    getConfig(ac.signal).then(setView, (e: unknown) => ac.signal.aborted || setErr(errorText(e)))
    return () => ac.abort()
  }, [])
  const reload = useCallback(async () => {
    const now = await getConfig()
    setView(now)
    return now
  }, [])
  return { view, err, reload }
}

type Reload = () => Promise<ConfigView>

const CONFIG_SET = 'config-set'

// What the key falls back to without the file's value.
function defaultOf(r: ConfigRow) {
  if (r.builtin !== undefined) return r.builtin || '""'
  return !r.set || r.default ? r.value : 'none'
}

const nowLine = (r: ConfigRow) =>
  r.set ? `now ${r.value}, set in the config file · default ${defaultOf(r)}` : `now ${r.value}, the default`

type EditProps = {
  section: string
  row: ConfigRow
  hash: string // of the file the row was read from
  reload: Reload
  keyed?: boolean // Bridge: its keys on the controls, a second press for the default and the doc
  onArm?: (on: boolean) => void
}

// The value of a live key: a field, Save and the way back to the default. It stays busy until the file has changed; a
// refusal shows patrol's reason and reads the file again.
export function ConfigEdit({ section, row, hash, reload, keyed, onArm }: EditProps) {
  const key = `${section}.${row.key}`
  const { held, kept, send } = useHeldCommand('config:' + key, key)
  const failed = useBoard()?.commands?.find(c => c.cmd === CONFIG_SET && c.target === key && c.state === 'failed')
  const [typed, setTyped] = useState<string>()
  const [was, setWas] = useState(row.value)
  if (was !== row.value) {
    setWas(row.value)
    setTyped(undefined)
  }
  const failedAt = failed?.ts
  // A failed read leaves the row as it is.
  const refresh = useEffectEvent(() => void reload().catch(() => undefined))
  useEffect(() => {
    if (failedAt !== undefined) refresh()
  }, [failedAt])

  const text = typed ?? kept?.text ?? row.value
  const number = row.edit === 'int' || row.edit === 'float'
  const trimmed = text.trim()
  // As patrol writes it: a write that leaves the file as it is would never end the busy state.
  const value = number && trimmed ? String(Number(trimmed)) : trimmed
  const same = !value || value === row.value
  const change = (to?: string) =>
    void send(
      CONFIG_SET,
      { key, sha256: hash, ...(to !== undefined && { value: to }) },
      { text: to },
      undefined,
      async () => (await reload()).hash !== hash,
    )
  const save = () => {
    if (!same && !held) change(value)
  }
  return (
    <div data-config-edit className="flex min-w-0 flex-col gap-1 py-1">
      <div className="flex flex-wrap items-center gap-2">
        {keyed && recordKey('e')}
        <input
          type={number ? 'number' : 'text'}
          min={number ? 1 : undefined}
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
        {row.set && (
          <span data-config-default className="contents">
            <Cmd
              cmd=""
              label="Back to default"
              cue={keyed && recordKey('x')}
              confirm={keyed ? `Remove ${key} from the config file?` : undefined}
              safe
              title="Remove the key from the config file"
              busy={held && kept?.text === undefined}
              disabled={held && kept?.text !== undefined}
              onArm={onArm}
              onPress={() => {
                setTyped(undefined)
                change()
              }}
            />
          </span>
        )}
      </div>
      <div className="break-words text-mute">{nowLine(row)}</div>
      {keyed && row.doc && <div className="break-words text-mute">{row.doc}</div>}
      {failed && !held && (
        <div role="alert" className="break-words text-fail">
          {(failed.error || 'patrol did not write it').split('`').map((part, i) =>
            i % 2 ? (
              <code key={i} className="font-mono">
                {part}
              </code>
            ) : (
              part
            ),
          )}
        </div>
      )}
    </div>
  )
}

function Routes({ routes }: { routes: ConfigView['routes'] }) {
  if (!routes.length) return null
  return (
    <div className="border-b border-line px-3 py-2.5">
      <div className="mb-1 text-label font-semibold tracking-wide text-mute uppercase">Profiles by session</div>
      {routes.map(r => (
        <div key={r.sessions} className="flex flex-wrap gap-x-2 text-12 leading-relaxed">
          <span className="font-mono break-all">{r.sessions}</span>
          <span className="text-faint">→</span>
          <span className="font-medium">{r.profile}</span>
          <span className="font-mono break-all text-mute">{r.dir || 'default'}</span>
        </div>
      ))}
    </div>
  )
}

function Granted({ allowed }: { allowed: ConfigView['allowed'] }) {
  if (!allowed?.length) return null
  return (
    <div className="border-b border-line px-3 py-2.5">
      <div className="mb-1 text-label font-semibold tracking-wide text-mute uppercase">Granted capabilities</div>
      {allowed.map(g => (
        <div key={g.feature + g.capability} className="flex flex-wrap gap-x-2 text-12 leading-relaxed">
          <span className="font-medium">{g.feature}</span>
          <span className="font-mono">{g.capability}</span>
          <span className="text-mute">{g.does}</span>
        </div>
      ))}
    </div>
  )
}

export function rowTitle(r: ConfigRow) {
  if (!r.set) return 'default'
  return r.default ? 'set in the config file, equals the default' : 'set in the config file'
}

type KeyRowProps = { id: string; section: string; r: ConfigRow; hash?: string; reload?: Reload }

function KeyRow({ id, section, r, hash, reload }: KeyRowProps) {
  const [open, setOpen] = useState(false)
  const edits = !!r.edit && !!hash && !!reload
  const editing = edits && open
  return (
    <div id={id} className="py-0.5">
      <div title={rowTitle(r)} className={clsx('flex gap-2 text-12 leading-snug', r.set ? 'text-fg' : 'text-mute')}>
        <span
          aria-label={r.set ? 'set' : 'default'}
          className={clsx('mt-[7px] size-1.5 flex-none rounded-full', r.set ? 'bg-accent' : 'bg-line')}
        />
        <span className={clsx('w-2/5 min-w-0 font-mono break-all', r.set && 'font-medium')}>{r.key}</span>
        <span className="min-w-0 flex-1 font-mono break-all whitespace-pre-wrap">{r.value || '""'}</span>
        {r.default && <span className="flex-none text-time text-faint">default</span>}
        {edits && (
          <button
            type="button"
            title={'Edit ' + r.key}
            aria-label={'Edit ' + r.key}
            aria-expanded={open}
            onClick={() => setOpen(!open)}
            className={clsx(
              '-my-1 inline-flex size-7 flex-none cursor-pointer items-center justify-center rounded-lg text-mute hover:bg-hover hover:text-fg',
              open && 'bg-hover',
            )}
          >
            <Pencil className="size-3.5" />
          </button>
        )}
      </div>
      {r.builtin !== undefined && !editing && (
        <div data-builtin className="pl-3.5 font-mono text-time leading-snug break-all text-faint">
          built-in: {r.builtin || '""'}
        </div>
      )}
      {r.doc && (
        <div
          data-doc
          title={editing ? undefined : r.doc}
          className={clsx('pl-3.5 text-time leading-snug text-faint', editing ? 'break-words' : 'truncate')}
        >
          {r.doc}
        </div>
      )}
      {editing && (
        <div className="pl-3.5 text-12">
          <ConfigEdit section={section} row={r} hash={hash} reload={reload} />
        </div>
      )}
    </div>
  )
}

type GroupProps = {
  s: ConfigSection
  opened?: boolean
  onlySet?: boolean
  hit?: string // the key the URL's anchor names, whose row takes the anchor as its id
  hash?: string
  reload?: Reload
}

function Group({ s, opened, onlySet, hit, hash, reload }: GroupProps) {
  const anchor = useAnchor()
  const n = setCount(s)
  const rows = onlySet ? setRows(s) : s.rows
  const [open, setOpen] = useState(!!opened || hit !== undefined)
  const [seen, setSeen] = useState(hit)
  if (hit !== seen) {
    setSeen(hit)
    if (hit !== undefined) setOpen(true)
  }
  return (
    <section id={'config-group-' + s.name} className="border-b border-line last:border-b-0">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className="flex h-9 w-full cursor-pointer items-center gap-2 px-3 text-left select-none hover:bg-hover/60"
      >
        <ChevronRight className={clsx('size-4 flex-none text-faint transition-transform', open && 'rotate-90')} />
        <span className="min-w-0 flex-1 truncate font-mono text-12h">{s.name}</span>
        <span className="text-meta whitespace-nowrap text-faint">
          {n ? `${n} set · ` : ''}
          {s.rows.length}
        </span>
      </button>
      {open && (
        <div className="px-3 pb-2 pl-9">
          {rows.map(r => (
            <KeyRow
              key={r.key}
              id={r.key === hit ? anchor : configAnchor(s.name, r.key)}
              section={s.name}
              r={r}
              hash={hash}
              reload={reload}
            />
          ))}
          {!rows.length && <div className="text-12 text-faint">No keys.</div>}
        </div>
      )}
    </section>
  )
}

type BodyProps = { view: ConfigView; opened?: boolean; mode?: ConfigMode; reload?: Reload }

// Without `reload` nothing is edited.
export function ConfigBody({ view, opened, mode = 'all', reload }: BodyProps) {
  const only = mode === 'set'
  const sections = shownSections(view, mode)
  const shown = (r: ConfigRow) => !only || r.set
  const at = anchorKey(view.sections, useAnchor(), shown)
  const hitOf = (s: ConfigSection) =>
    at?.section === s.name ? s.rows.find(r => r.key === at.key && shown(r))?.key : undefined
  return (
    <>
      <div className="border-b border-line px-3 py-2 text-meta break-all text-mute">
        <span className="font-mono">{view.file}</span>
      </div>
      {!only && <Routes routes={view.routes} />}
      <Granted allowed={view.allowed} />
      {sections.map(s => (
        <Group key={s.name} s={s} opened={opened} onlySet={only} hit={hitOf(s)} hash={view.hash} reload={reload} />
      ))}
      {only && !sections.length && <Empty compact>Nothing is set in the file.</Empty>}
    </>
  )
}

type LoadProps = { view: ConfigView | null; err: string; mode?: ConfigMode; reload?: Reload }

export function ConfigLoad({ view, err, mode = 'all', reload }: LoadProps) {
  if (view) return <ConfigBody view={view} mode={mode} reload={reload} />
  return err ? <div className="px-3 py-3 text-12h text-fail">{err}</div> : <Empty compact>Loading…</Empty>
}

export function ConfigPage() {
  const c = useConfig()
  const [mode, setMode] = useConfigMode()
  const panel = usePanel()
  useAnchorFlash(undefined, !!c.view)
  const n = c.view?.sections.reduce((a, s) => a + setCount(s), 0)
  return (
    <div className="flex min-w-0 flex-col">
      <PageHead
        title={pageLabel('config')}
        meta={n ? <HeadChips items={[`${n} set`]} /> : undefined}
        acts={modeActs(mode, setMode, CONFIG_MODES)}
      />
      <div data-sub-block="Config" className={clsx('flex flex-col', !panel && 'card overflow-hidden')}>
        <ConfigLoad {...c} mode={mode} />
      </div>
    </div>
  )
}
