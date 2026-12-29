import type { ReactNode } from 'react'

import { useEffect } from 'react'

import { useAnchorFlash } from '../app/hooks'
import { anchorKey, ConfigModeToggle } from '../features/app'
import { useAnchor } from '../lib/route'
import { useBoard, useHealth } from '../lib/store'
import { Columns, useColumnPicks, type Column, type ColumnKey, type ColumnRow } from '../ui/columns'
import { recordKey } from '../ui/desk'
import { Empty } from '../ui/section'
import { Skeleton } from '../ui/skeleton'
import { Failed, FindField, goColumn, HOME, Line, useFoldKey, useSearchBack } from './columns-parts'
import { pageLabel, settingsHref } from './patrol/feature-pages'
import { refocusSetting, useSettingKeys } from './patrol/setting-keys'
import { SettingRows, SettingsHead } from './patrol/setting-row'
import { foundText, noneText, SettingCount, useSettings } from './patrol/settings'

import type { ConfigMode } from '../features/app'
import type { SettingGroup } from './patrol/settings-model'

const LIST_REM = 24

// The rows of the features `found` leaves, each with the counts of all its settings, under `set` of the ones shown.
const rowsOf = (found: SettingGroup[], groups: SettingGroup[], mode: ConfigMode, themed: boolean): ColumnRow[] =>
  found.map(left => {
    const { feature } = left
    const counted = mode === 'set' ? left : groups.find(g => g.feature === feature)
    return {
      key: feature,
      title: feature,
      href: settingsHref(feature),
      line: <Line title={feature} end={counted && <SettingCount group={counted} mode={mode} themed={themed} />} />,
    }
  })

// The features of Settings as Patrol's desk draws them.
export function SettingsPreview() {
  const { config, mode, groups, found, themed } = useSettings(() => undefined)
  const { view, err, reload } = config
  if (!view) return err ? <Failed reload={() => void reload().catch(() => undefined)}>{err}</Failed> : <Skeleton />
  if (!found.length) return <Empty>{noneText(mode, '')}</Empty>
  return (
    <div>
      {rowsOf(found, groups, mode, themed).map(r => (
        <a
          key={r.key}
          href={r.href}
          className="block min-w-0 outline-none hover:bg-hover/60 focus-visible:bg-accent/15"
        >
          {r.line}
        </a>
      ))}
    </div>
  )
}

// Settings and those of one feature as columns under Patrol's hero; `route` is what follows the Settings route. Without
// a feature in it the URL's anchor picks the feature, and stays there so that a reload shows its key again.
export function SettingsColumns({ route: [name] }: { route: string[] }) {
  const b = useBoard()
  const anchor = useAnchor()
  const { gone } = useHealth()
  const fold = useFoldKey()
  const { config, mode, setMode, q, setQ, themed, groups, found, named } = useSettings((_, { view }) => {
    const at = view ? anchorKey(view.sections, anchor) : undefined
    return name === undefined || name === at?.section ? at : undefined
  })
  const { view, err } = config
  const opened = name ?? named?.section
  const { picks, pick, hold } = useColumnPicks({ settings: opened })
  const search = useSearchBack(settingsHref(), opened)

  const shown = opened ?? (found.find(g => g.feature === picks.settings) ?? found.at(0))?.feature
  const whole = groups.find(g => g.feature === shown)
  const listed = q ? found : found.filter(g => g.feature === shown)
  const { keys: editKeys, editing, reload } = useSettingKeys(listed, config)
  useAnchorFlash(undefined, !!named?.key && !q && listed.length > 0, true)
  useEffect(() => {
    if (q) document.querySelector('[data-picked-group]')?.scrollIntoView?.({ block: 'nearest' })
  }, [q, shown])

  const change = (to: ConfigMode) => {
    setMode(to)
    refocusSetting()
  }
  const only = mode === 'set'
  const flip: ColumnKey = {
    letter: 'g',
    label: only ? 'all' : 'set only',
    hint: true,
    run: () => change(only ? 'all' : 'set'),
  }

  const failed = !view && err && <Failed reload={() => void config.reload().catch(() => undefined)}>{err}</Failed>
  const listBody = (): ReactNode => {
    if (found.length) return undefined
    return view ? <Empty>{noneText(mode, q)}</Empty> : failed || <Skeleton />
  }
  const list: Column = {
    id: 'settings',
    name: 'settings',
    title: pageLabel('settings'),
    href: settingsHref(),
    rem: LIST_REM,
    rows: rowsOf(found, groups, mode, themed),
    loading: !view,
    find: { q, setQ },
    keys: [flip, fold],
    body: listBody(),
    head: (
      <>
        <div className="flex items-center pr-3">
          <div className="min-w-0 flex-1">
            <FindField q={q} setQ={setQ} label="Search settings" placeholder="Name or description" />
          </div>
          {recordKey('/')}
        </div>
        <div className="flex min-w-0 items-center gap-2 border-t border-line px-3 py-1.5">
          <span className="min-w-0 flex-1 truncate text-12h text-mute">{view && foundText(found.length, q)}</span>
          {recordKey('g')}
          <ConfigModeToggle value={mode} onChange={change} />
        </div>
      </>
    ),
  }

  const rows = (g: SettingGroup) =>
    b && (
      <SettingRows
        key={g.feature}
        b={b}
        group={g}
        total={groups.find(x => x.feature === g.feature)?.keys.length ?? 0}
        at={!q && named?.section === g.feature ? { key: named.key, anchor } : undefined}
        flat={!!q}
        hash={view?.hash}
        reload={reload}
        editing={editing}
      />
    )
  const bodyOf = (): ReactNode => {
    if (!view || !b) return <Skeleton />
    if (!q && !whole) return <Empty>No such feature.</Empty>
    if (!listed.length) return <Empty>{noneText(mode, q)}</Empty>
    if (!q) return listed.map(rows)
    return listed.map(g => (
      <section
        key={g.feature}
        data-picked-group={g.feature === shown ? '' : undefined}
        className="border-t border-line first:border-t-0"
      >
        <SettingsHead>{g.feature}</SettingsHead>
        {rows(g)}
      </section>
    ))
  }
  const content: Column[] =
    shown === undefined || failed
      ? []
      : [
          {
            id: q ? 'setting:found' : 'setting:' + shown,
            name: 'settings',
            title: shown,
            href: settingsHref(shown),
            marks: true,
            main: ['[data-anchored]', '[data-picked-group] [data-record-row]', '[data-record-row]'],
            head: !q && whole && <SettingsHead>{shown}</SettingsHead>,
            body: bodyOf(),
            keys: [...editKeys, flip, { letter: '/', label: 'find', hint: true, run: search }, fold],
          },
        ]

  return (
    <Columns
      columns={[list, ...content]}
      at={opened && content.length ? 1 : 0}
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
