import type { ReactNode } from 'react'

import clsx from 'clsx'
import { Pencil } from 'lucide-react'
import { useEffect, useEffectEvent, useLayoutEffect, useRef, useState } from 'react'

import { useAnchorFlash } from '../app/hooks'
import { anchorKey, ConfigEdit, rowTitle, setCount, shownSections, useConfig, useConfigMode } from '../features/app'
import { SEG_BOX, segCls } from '../features/pins'
import { match } from '../lib/board'
import { useAnchor } from '../lib/route'
import { useHealth } from '../lib/store'
import { disarmDrawn } from '../ui/cmd'
import { Columns, useColumnPicks, type Column, type ColumnKey, type ColumnRow } from '../ui/columns'
import { recordKey } from '../ui/desk'
import { useRecordRow } from '../ui/desk-keys'
import { Empty } from '../ui/section'
import { Skeleton } from '../ui/skeleton'
import { dotted, FindField, focusColumn, goColumn, HOME, Line, useFoldKey, useSearchBack } from './columns-parts'
import { configHref, pageLabel } from './patrol/feature-pages'

import type { ConfigRow, ConfigView } from '../api/web'
import type { ConfigMode } from '../features/app'

const LIST_REM = 24
const NONE_FOUND = 'Nothing matches.'
const NONE_SET = 'Nothing is set in the file.'

const MODES: [ConfigMode, string][] = [
  ['all', 'All'],
  ['set', 'Set in file'],
]

type Item = { name: string; value: string; key?: ConfigRow }

// A row of the first column; `set` is the count of a feature's keys set in the file, which no other group has.
type Group = { id: string; title: string; total: number; set?: number; items: Item[] }

type AnchorAt = ReturnType<typeof anchorKey>

const keyItem = (r: ConfigRow): Item => ({ name: r.key, value: r.value || '""', key: r })

// The groups the mode and the search leave, each with what they leave of it; what the anchor names stays whatever they are.
function groupsOf(view: ConfigView, mode: ConfigMode, q: string, at?: AnchorAt): Group[] {
  const own = shownSections(view, mode)
  const sections = view.sections
    .filter(s => own.includes(s) || s.name === at?.section)
    .map((s): Group => {
      const anchored = (r: ConfigRow) => s.name === at?.section && r.key === at.key
      const rows = s.rows.filter(r => anchored(r) || ((mode === 'all' || r.set) && match(q, r.key)))
      return { id: s.name, title: s.name, total: s.rows.length, set: setCount(s), items: rows.map(keyItem) }
    })
  if (q) return sections.filter(g => g.items.length || g.id === at?.section)
  const routes = mode === 'all' ? view.routes : []
  const allowed = view.allowed ?? []
  const others: Group[] = [
    {
      id: 'profiles',
      title: 'Profiles by session',
      total: routes.length,
      items: routes.map(r => ({ name: r.sessions, value: `${r.profile} · ${r.dir || 'default'}` })),
    },
    {
      id: 'granted',
      title: 'Granted capabilities',
      total: allowed.length,
      items: allowed.map(g => ({ name: `${g.feature} ${g.capability}`, value: g.does })),
    },
  ]
  return [...others.filter(g => g.total), ...sections]
}

const countOf = (g: Group, q = '') =>
  q ? `${g.items.length} of ${g.total}` : dotted([!!g.set && `${g.set} set`, String(g.total)])

const rowsOf = (groups: Group[], q?: string): ColumnRow[] =>
  groups.map(g => ({
    key: g.id,
    title: g.title,
    href: configHref(g.id),
    line: <Line title={g.title} end={countOf(g, q)} />,
  }))

const Failed = ({ children }: { children: string }) => (
  <p role="alert" className="px-3 py-3 text-12h break-words text-fail">
    {children}
  </p>
)

// What stands for an empty list of groups or keys.
function noneOf(mode: ConfigMode, q = '') {
  if (q) return <Empty>{NONE_FOUND}</Empty>
  return <Empty>{mode === 'set' ? NONE_SET : 'No keys.'}</Empty>
}

// The groups of Config as Patrol's desk draws them.
export function ConfigPreview() {
  const { view, err } = useConfig()
  const [mode] = useConfigMode()
  if (!view) return err ? <Failed>{err}</Failed> : <Skeleton />
  const rows = rowsOf(groupsOf(view, mode, ''))
  if (!rows.length) return noneOf(mode)
  return (
    <div>
      {rows.map(r => (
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

function ModeChoice({ mode, setMode }: { mode: ConfigMode; setMode: (m: ConfigMode) => void }) {
  return (
    <span role="radiogroup" aria-label="Values" className={SEG_BOX}>
      {MODES.map(([id, label]) => (
        <button
          key={id}
          type="button"
          role="radio"
          aria-checked={mode === id}
          onClick={() => setMode(id)}
          className={clsx('h-6 cursor-pointer px-2 text-12 whitespace-nowrap', segCls(mode === id))}
        >
          {label}
        </button>
      ))}
    </span>
  )
}

type Press = { name: string; act: 'edit' | 'default' }

// What the rows of a feature's live keys need to edit them.
type Editing = {
  section: string
  hash: string
  reload: () => Promise<ConfigView>
  press?: Press // a letter pressed on a row, until the row took it
  onPressed: () => void
  onArm: (on: boolean) => void
}

type ItemProps = { item: Item; anchor?: string; editing?: Editing; onFocus: () => void }

// One line that Enter or a click unfolds in place; the row an `anchor` names opens unfolded.
function ItemRow({ item: { name, value, key }, anchor, editing, onFocus }: ItemProps) {
  const edits = !!key?.edit && !!editing
  const press = edits && editing.press?.name === name ? editing.press : undefined
  const [open, setOpen] = useState(anchor !== undefined)
  if (press && !open) setOpen(true)
  const more = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    if (open) more.current?.scrollIntoView?.({ block: 'nearest' })
  }, [open])
  const take = useEffectEvent((act: Press['act']) => {
    if (act === 'edit') {
      const field = more.current?.querySelector('input')
      field?.focus({ preventScroll: true })
      field?.select()
    } else more.current?.querySelector<HTMLElement>('[data-config-default] button')?.click()
    editing?.onPressed()
  })
  // After the effects of the control's own mount, which disarm its button.
  useEffect(() => {
    if (press && open) take(press.act)
  }, [press, open])
  const flip = () => setOpen(!open)
  const mark = useRecordRow({ enter: flip, label: open ? 'fold' : 'unfold' })
  const plain = key && !key.set
  return (
    <div
      {...mark}
      id={anchor}
      data-anchored={anchor && ''}
      data-act-name={name}
      onFocus={onFocus}
      className="border-t border-line first:border-t-0"
    >
      <div
        role="presentation"
        onClick={flip}
        className={clsx('flex min-h-7 cursor-pointer items-center gap-2 px-3', plain ? 'text-mute' : 'text-fg')}
      >
        <span
          title={key && rowTitle(key)}
          className={clsx('size-1.5 flex-none rounded-full', key && (key.set ? 'bg-accent' : 'bg-line'))}
        />
        <span title={name} className={clsx('w-2/5 min-w-0 flex-none', open ? 'break-all' : 'truncate')}>
          {name}
        </span>
        <span title={value} className="min-w-0 flex-1 truncate">
          {value}
        </span>
        {(plain || key?.default) && <span className="flex-none text-time text-faint">default</span>}
        {editing && (
          <span title={edits ? 'Editable here' : undefined} className="flex size-3.5 flex-none text-mute">
            {edits && <Pencil className="size-3.5" />}
          </span>
        )}
      </div>
      {open && edits && (
        <div ref={more} data-unfolded className="pr-3 pb-2 pl-6.5 text-12h">
          <ConfigEdit
            section={editing.section}
            row={key}
            hash={editing.hash}
            reload={editing.reload}
            keyed
            onArm={editing.onArm}
          />
        </div>
      )}
      {open && !edits && (
        <div ref={more} data-unfolded className="pr-3 pb-2 pl-6.5 text-12h">
          <div className="break-all whitespace-pre-wrap">{value}</div>
          {key && <div className="text-faint">{rowTitle(key)}</div>}
          {key?.builtin !== undefined && (
            <div className="break-all whitespace-pre-wrap text-mute">built-in: {key.builtin || '""'}</div>
          )}
          {key?.doc && <div className="break-words text-mute">{key.doc}</div>}
        </div>
      )}
    </div>
  )
}

function GroupHead({ group: { title, total, set, items } }: { group: Group }) {
  const some = items.length < total
  const keys = `${some ? items.length + ' of ' : ''}${total} ${total === 1 ? 'key' : 'keys'}`
  const live = items.filter(i => i.key?.edit).length
  return (
    <h2 className="truncate px-3 py-2 text-12 text-mute" title={title}>
      <span className="uppercase">{title}</span>
      {set !== undefined &&
        ` · ${dotted([!some && set > 0 && `${set} set`, keys, live ? `${live} editable` : 'read only'])}`}
    </h2>
  )
}

// The first drawn row takes the keys when the focused one left with the mode.
const refocus = () =>
  requestAnimationFrame(() => {
    const held = document.activeElement
    if (held !== document.body && !held?.matches('[data-desk-detail]')) return
    const row = document.querySelector<HTMLElement>('[data-desk-detail]:has([data-on]) [data-record-row]')
    if (!row) return void focusColumn()
    row.focus({ preventScroll: true })
    row.scrollIntoView?.({ block: 'nearest' })
  })

// Config and one group of it as columns under Patrol's hero; `route` is what follows the Config route. Without a group
// in it the URL's anchor picks the group, and stays there so that a reload shows its key again.
export function ConfigColumns({ route: [id] }: { route: string[] }) {
  const { view, err, reload } = useConfig()
  const [mode, setMode] = useConfigMode()
  const [q, setQ] = useState('')
  const [on, setOn] = useState('') // the row that had the focus last
  const [press, setPress] = useState<Press>()
  const [armed, setArmed] = useState(false)
  const anchor = useAnchor()
  const { gone } = useHealth()
  const fold = useFoldKey()

  const named = view ? anchorKey(view.sections, anchor) : undefined
  const at = id === undefined || id === named?.section ? named : undefined
  const opened = id ?? at?.section
  const groups = view ? groupsOf(view, mode, q, at) : []
  const { picks, pick, hold } = useColumnPicks({ config: opened })
  const search = useSearchBack(configHref(), opened)

  const shown = opened ?? (groups.find(g => g.id === picks.config) ?? groups.at(0))?.id
  const listed = groups.find(g => g.id === shown)
  const hidden = view && !listed ? groupsOf(view, 'all', '').find(g => g.id === shown) : undefined
  // A feature that the mode or the search leaves out has no key to show.
  const group = listed ?? (hidden?.set === undefined ? hidden : { ...hidden, items: [] })
  useAnchorFlash(undefined, !!at?.key && group?.id === at.section, true)

  const change = (to: ConfigMode) => {
    setMode(to)
    refocus()
  }
  const only = mode === 'set'
  const flip: ColumnKey = {
    letter: 'g',
    label: only ? 'all values' : 'set in file',
    hint: true,
    run: () => change(only ? 'all' : 'set'),
  }

  const listBody = (): ReactNode => {
    if (groups.length) return undefined
    if (view) return noneOf(mode, q)
    return err ? <Failed>{err}</Failed> : <Skeleton />
  }
  const list: Column = {
    id: 'config',
    name: 'config',
    title: pageLabel('config'),
    href: configHref(),
    rem: LIST_REM,
    rows: rowsOf(groups, q),
    loading: !view,
    find: { q, setQ },
    keys: [flip, fold],
    body: listBody(),
    head: (
      <>
        <FindField q={q} setQ={setQ} label="Search config keys" placeholder="Key name" />
        <div className="flex min-w-0 items-center gap-2 border-t border-line px-3 py-1.5">
          <span title={view?.file} className="min-w-0 flex-1 truncate text-12 text-mute">
            {view?.file.split('/').at(-1)}
          </span>
          {recordKey('g')}
          <ModeChoice mode={mode} setMode={change} />
        </div>
      </>
    ),
  }

  const live = view?.hash ? group?.items.find(i => i.name === on)?.key : undefined
  const edits = !!live?.edit
  const editKeys: ColumnKey[] = [
    {
      letter: 'e',
      label: 'edit',
      hint: edits,
      run: () => {
        if (!edits) return 'This key is changed only in the file'
        setPress({ name: on, act: 'edit' })
      },
    },
    {
      letter: 'x',
      label: 'default',
      hint: edits && live.set,
      wait: armed
        ? {
            confirm: 'back to default',
            drop: () => {
              const pane = document.querySelector('[data-desk-detail]')
              if (pane) disarmDrawn(pane)
            },
          }
        : undefined,
      run: () => {
        if (!edits) return 'This key is changed only in the file'
        if (!live.set) return 'The file does not set this key'
        setPress({ name: on, act: 'default' })
      },
    },
  ]
  // A key back at its default leaves the set ones, and its row the focus.
  const again = async () => {
    const now = await reload()
    refocus()
    return now
  }
  const editing = view?.hash &&
    group?.items.some(i => i.key?.edit) && {
      section: group.id,
      hash: view.hash,
      reload: again,
      press,
      onPressed: () => setPress(undefined),
      onArm: setArmed,
    }

  const bodyOf = (): ReactNode => {
    if (!view) return <Skeleton />
    if (!group) return <Empty>Nothing here now.</Empty>
    if (!group.items.length) return noneOf(mode, q)
    return group.items.map(item => {
      const hit = !!at?.key && item.key?.key === at.key
      return (
        <ItemRow
          key={item.name + (hit ? '#' + anchor : '')}
          item={item}
          anchor={hit ? anchor : undefined}
          editing={editing || undefined}
          onFocus={() => setOn(item.name)}
        />
      )
    })
  }
  const content: Column[] =
    shown === undefined || (!view && err)
      ? []
      : [
          {
            id: 'group:' + shown,
            name: 'config',
            title: group?.title ?? shown,
            href: configHref(shown),
            marks: true,
            main: ['[data-anchored]', '[data-record-row]'],
            head: group && <GroupHead group={group} />,
            body: bodyOf(),
            keys: [...(editing ? editKeys : []), flip, { letter: '/', label: 'find', hint: true, run: search }, fold],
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
