import clsx from 'clsx'
import { ChevronRight } from 'lucide-react'
import { useContext, useEffect, useRef, useState } from 'react'

import { useAnchorFlash } from '../../app/hooks'
import { anchorKey, ConfigModeToggle, useConfig, useConfigMode } from '../../features/app'
import { href, useAnchor, usePanel } from '../../lib/route'
import { useBoard, usePersistent } from '../../lib/store'
import { ToneText } from '../../rows/parts'
import { CrumbsContext, PageHead } from '../../ui/page-head'
import { Empty } from '../../ui/section'
import { Skeleton } from '../../ui/skeleton'
import { Failed, FindField } from '../columns-parts'
import { configAnchor } from './anchors'
import { pageLabel, pageRoute } from './feature-pages'
import { SettingRows, SettingsHead, waitText } from './setting-row'
import {
  findSettings,
  setCount,
  settingCount,
  settingGroups,
  waitCount,
  type SettingAt,
  type SettingGroup,
} from './settings-model'

import type { ConfigMode, ConfigRead } from '../../features/app'

// The settings of every feature, with what the search and the filter leave of them; `at` answers the feature and key
// the address names, which stay without a search.
export function useSettings(at: (groups: SettingGroup[], config: ConfigRead) => SettingAt | undefined) {
  const config = useConfig()
  const [mode, setMode] = useConfigMode()
  const [q, setQ] = useState('')
  const themed = usePersistent<unknown>('theme', undefined)[0] !== undefined
  const groups = config.view ? settingGroups(config.view) : []
  const named = at(groups, config)
  const found = findSettings(groups, { q, onlySet: mode === 'set', themed, at: q ? undefined : named })
  return { config, mode, setMode, q, setQ, themed, groups, found, named }
}

const featuresText = (n: number) => `${n} ${n === 1 ? 'feature' : 'features'}`

export const foundText = (n: number, q: string) => (q ? `${n} found` : featuresText(n))

export const noneText = (mode: ConfigMode, q: string) => {
  if (q) return 'Nothing matches.'
  return mode === 'set' ? 'Nothing is set.' : 'No settings.'
}

type CountProps = { group: SettingGroup; mode: ConfigMode; themed: boolean }

// What a feature's row in a list says of its settings.
export function SettingCount({ group, mode, themed }: CountProps) {
  const waits = waitCount(group)
  const set = setCount(group, themed)
  const total = settingCount(group)
  return (
    <>
      {waits > 0 && (
        <>
          <ToneText tone="you">{waitText(waits)}</ToneText>{' '}
        </>
      )}
      {mode === 'set' ? `${set} set` : [!!set && `${set} set`, total].filter(Boolean).join(' · ')}
    </>
  )
}

const featureHash = (name: string) => href(...pageRoute('settings')) + '#' + configAnchor(name, '')

// The settings of every feature in Lookout and on a phone: the features, then the one the address names.
export function SettingsPage() {
  const b = useBoard()
  const panel = usePanel()
  const anchor = useAnchor()
  const [patrol] = useContext(CrumbsContext)
  const head = useRef<HTMLDivElement>(null)
  const { config, mode, setMode, q, setQ, themed, groups, found, named } = useSettings((all, { view }) => {
    const own = all.find(g => configAnchor(g.feature, '') === anchor)
    if (own) return { section: own.feature }
    return view ? anchorKey(view.sections, anchor) : undefined
  })
  const { view, err, reload } = config
  const feature = named?.section
  const byKey = !!named?.key
  useAnchorFlash(undefined, byKey, true)
  useEffect(() => {
    if (feature && !byKey) head.current?.scrollIntoView?.({ block: 'nearest' })
  }, [feature, byKey])
  if (!b) return null

  const title = pageLabel('settings')
  const settings = { label: title, to: pageRoute('settings') }
  const trail = patrol ? [patrol] : []
  const rowsOf = (g: SettingGroup, flat: boolean) => (
    <SettingRows
      key={g.feature}
      b={b}
      group={g}
      total={groups.find(x => x.feature === g.feature)?.keys.length ?? 0}
      at={byKey && g.feature === feature ? { key: named?.key, anchor } : undefined}
      flat={flat}
      hash={view?.hash}
      reload={reload}
    />
  )
  const none = <Empty>{noneText(mode, q)}</Empty>

  const body = () => {
    if (!view) return err ? <Failed reload={() => void reload().catch(() => undefined)}>{err}</Failed> : <Skeleton />
    if (feature) {
      const group = found.find(g => g.feature === feature) ?? (q ? groups.find(g => g.feature === feature) : undefined)
      return <div className="border-t border-line">{group ? rowsOf(group, false) : none}</div>
    }
    return (
      <>
        <FindField q={q} setQ={setQ} label="Search settings" placeholder="Name or description" />
        {(!q || mode === 'set') && (
          <div className="flex items-center gap-2 border-t border-line px-3 py-1.5 text-body text-mute">
            <span className="min-w-0 flex-1 truncate">{foundText(found.length, q)}</span>
            <ConfigModeToggle value={mode} onChange={setMode} />
          </div>
        )}
        {!found.length && none}
        {found.map(g =>
          q ? (
            <section key={g.feature} className="border-t border-line">
              <SettingsHead>{g.feature}</SettingsHead>
              {rowsOf(g, true)}
            </section>
          ) : (
            <a
              key={g.feature}
              data-list-row
              href={featureHash(g.feature)}
              className="flex min-h-11 min-w-0 items-center gap-2 border-t border-line px-3 text-body hover:bg-hover"
            >
              <span className="min-w-0 flex-1 truncate">{g.feature}</span>
              <span className="flex-none text-meta text-mute tabular-nums">
                <SettingCount group={g} mode={mode} themed={themed} />
              </span>
              <ChevronRight className="size-3.5 flex-none text-faint" />
            </a>
          ),
        )}
      </>
    )
  }
  return (
    <div className="flex min-w-0 flex-col">
      <div ref={head} className={clsx('pb-2', panel && 'px-3 pt-2')}>
        <PageHead title={feature ?? title} crumbs={feature ? [...trail, settings] : trail} />
      </div>
      {body()}
    </div>
  )
}
