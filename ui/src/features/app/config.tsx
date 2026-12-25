import clsx from 'clsx'
import { ChevronRight, FileCheck, List } from 'lucide-react'
import { type ReactNode, useEffect, useState } from 'react'

import {
  configAnchor,
  Empty,
  errorText,
  getConfig,
  HeadChips,
  ModeToggle,
  modeActs,
  PageHead,
  pageLabel,
  useAnchor,
  useAnchorFlash,
  usePanel,
  usePersistent,
} from '../../sdk'

import type { ConfigRow, ConfigSection, ConfigView } from '../../sdk'

export type ConfigMode = 'all' | 'set'

const setCount = (s: ConfigSection) => s.rows.filter(r => r.set).length

const shownSections = (view: ConfigView, mode: ConfigMode) =>
  mode === 'set' ? view.sections.filter(s => setCount(s) > 0) : view.sections

const useConfigMode = () => usePersistent<ConfigMode>('config:mode', 'all')

const CONFIG_MODES: [ConfigMode, ReactNode, string][] = [
  ['all', <List key="all" className="size-3.5" />, 'All values'],
  ['set', <FileCheck key="set" className="size-3.5" />, 'Set in the file'],
]

export function ConfigModeToggle({ value, onChange }: { value: ConfigMode; onChange: (m: ConfigMode) => void }) {
  return <ModeToggle value={value} onChange={onChange} options={CONFIG_MODES} />
}

// The effective config read from the site's file: `set` rows come from the file, the rest are code defaults.
function useConfig() {
  const [view, setView] = useState<ConfigView | null>(null)
  const [err, setErr] = useState('')
  useEffect(() => {
    const ac = new AbortController()
    getConfig(ac.signal).then(setView, (e: unknown) => ac.signal.aborted || setErr(errorText(e)))
    return () => ac.abort()
  }, [])
  return { view, err }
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

function rowTitle(r: ConfigRow) {
  if (!r.set) return 'default'
  return r.default ? 'set in the config file, equals the default' : 'set in the config file'
}

function Group({ s, opened, onlySet }: { s: ConfigSection; opened?: boolean; onlySet?: boolean }) {
  const anchor = useAnchor()
  const n = setCount(s)
  const rows = onlySet ? s.rows.filter(r => r.set) : s.rows
  // The row the anchor names: exactly, else the first of its `key[i]` and `key.…` rows.
  const hit = anchor
    ? (
        rows.find(r => configAnchor(s.name, r.key) === anchor) ??
        rows.find(r => configAnchor(s.name, r.key).startsWith(anchor + '-'))
      )?.key
    : undefined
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
            <div key={r.key} id={r.key === hit ? anchor : configAnchor(s.name, r.key)} className="py-0.5">
              <div
                title={rowTitle(r)}
                className={clsx('flex gap-2 text-12 leading-snug', r.set ? 'text-fg' : 'text-mute')}
              >
                <span
                  aria-label={r.set ? 'set' : 'default'}
                  className={clsx('mt-[7px] size-1.5 flex-none rounded-full', r.set ? 'bg-accent' : 'bg-line')}
                />
                <span className={clsx('w-2/5 min-w-0 font-mono break-all', r.set && 'font-medium')}>{r.key}</span>
                <span className="min-w-0 flex-1 font-mono break-all whitespace-pre-wrap">{r.value || '""'}</span>
                {r.default && <span className="flex-none text-time text-faint">default</span>}
              </div>
              {r.builtin !== undefined && (
                <div data-builtin className="pl-3.5 font-mono text-time leading-snug break-all text-faint">
                  built-in: {r.builtin || '""'}
                </div>
              )}
              {r.doc && (
                <div data-doc title={r.doc} className="truncate pl-3.5 text-time leading-snug text-faint">
                  {r.doc}
                </div>
              )}
            </div>
          ))}
          {!rows.length && <div className="text-12 text-faint">No keys.</div>}
        </div>
      )}
    </section>
  )
}

export function ConfigBody({ view, opened, mode = 'all' }: { view: ConfigView; opened?: boolean; mode?: ConfigMode }) {
  const only = mode === 'set'
  const sections = shownSections(view, mode)
  return (
    <>
      <div className="border-b border-line px-3 py-2 text-meta break-all text-mute">
        <span className="font-mono">{view.file}</span>
      </div>
      {!only && <Routes routes={view.routes} />}
      <Granted allowed={view.allowed} />
      {sections.map(s => (
        <Group key={s.name} s={s} opened={opened} onlySet={only} />
      ))}
      {only && !sections.length && <Empty compact>Nothing is set in the file.</Empty>}
    </>
  )
}

export function ConfigLoad({ view, err, mode = 'all' }: ReturnType<typeof useConfig> & { mode?: ConfigMode }) {
  if (view) return <ConfigBody view={view} mode={mode} />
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
