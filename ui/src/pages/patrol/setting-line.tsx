import type { ReactNode } from 'react'

import clsx from 'clsx'
import { Fragment, useContext } from 'react'

import { DeskRecordRows } from '../../ui/desk-keys'
import { defaultOf, isEmpty, shownValue, signsOf, valueText, WAITS, type Signs } from './settings-model'

import type { ConfigRow, SettingChange, SwitchRow } from '../../api/web'

// Bridge draws a row as one line of cells, Lookout and a phone as a stack.
export const useCells = () => useContext(DeskRecordRows) !== null

type LineProps = {
  name: ReactNode
  keyed?: boolean // a key of config.yml
  doc?: string
  value: ReactNode
  fallback?: string
  running?: string // the value in effect while another waits
  signs: Signs
  waits?: boolean
  dotted?: boolean // a name that breaks at its dots, a value under it kept right
  short?: boolean // an armed row keeps its description cut
  note?: ReactNode
  form?: ReactNode
}

const storeWord = ({ store, edit }: Signs, cells: boolean) => {
  if (cells && store.kind === 'file') return '.run/ file'
  return edit ? 'edit config.yml' : store.text
}

const SetSign = ({ set }: { set: boolean }) =>
  set ? <span className="font-semibold text-accent">set</span> : <span className="text-faint">by default</span>

export const cut = (short?: boolean) =>
  clsx('truncate', !short && 'group-focus-within/setting:break-words group-focus-within/setting:whitespace-normal')

// The value in effect beside a waiting one, then the default.
function Beside({ running, fallback, className }: { running?: string; fallback?: string; className: string }) {
  if (running === undefined && fallback === undefined) return null
  const parts = [running !== undefined && 'in effect: ' + running, fallback !== undefined && 'default: ' + fallback]
  return (
    <div title={parts.filter(Boolean).join(' · ')} className={clsx('text-meta text-faint', className)}>
      {running !== undefined && <span className="text-mute">{parts[0]}</span>}
      {running !== undefined && fallback !== undefined && ' · '}
      {parts[1]}
    </div>
  )
}

function CellLine({ name, doc, value, fallback, running, signs, waits, short, note, form }: LineProps) {
  return (
    <div className="grid grid-cols-[minmax(0,1fr)_minmax(0,1fr)_18.1rem] gap-x-4 px-3 py-1.5">
      <div className="min-w-0">
        <div
          title={typeof name === 'string' ? name : undefined}
          className={clsx('text-12h', cut(short), signs.set && 'font-semibold')}
        >
          {name}
        </div>
        {doc && (
          <div title={doc} className={clsx('text-meta text-mute', cut(short))}>
            {doc}
          </div>
        )}
      </div>
      <div className="min-w-0">
        <div className="text-12h">{value}</div>
        <Beside running={running} fallback={fallback} className={cut(short)} />
      </div>
      <div className="grid grid-cols-[4.4rem_5.25rem_minmax(0,1fr)] content-start gap-x-3 pt-px text-meta whitespace-nowrap text-mute">
        <SetSign set={signs.set} />
        <span>{signs.acts}</span>
        <span className="truncate">{storeWord(signs, true)}</span>
        {signs.store.kind === 'file' && <span className="col-span-3 truncate text-faint">{signs.store.text}</span>}
        {waits && <span className="col-span-3 text-you">{WAITS}</span>}
      </div>
      {note && <div className="col-span-3 text-meta break-words text-you">{note}</div>}
      {form && <div className="col-span-3">{form}</div>}
    </div>
  )
}

function StackLine({ name, keyed, doc, value, fallback, running, signs, waits, dotted, note, form }: LineProps) {
  return (
    <div className="flex min-w-0 flex-col px-3 py-2">
      <div className="flex min-w-0 flex-wrap items-start justify-between gap-x-3">
        <span
          className={clsx(
            'min-w-0 text-body font-medium',
            dotted ? 'max-w-full [overflow-wrap:anywhere]' : 'break-all',
            keyed && 'font-mono',
          )}
        >
          {name}
        </span>
        <span className={clsx('max-w-full min-w-0 text-body', dotted && 'ml-auto')}>{value}</span>
      </div>
      {doc && <div className="text-body break-words text-mute">{doc}</div>}
      <Beside running={running} fallback={fallback} className="break-words" />
      <div className="text-meta break-words text-mute">
        <SetSign set={signs.set} />
        <span className="text-faint"> · </span>
        {signs.acts}
        <span className="text-faint"> · </span>
        {storeWord(signs, false)}
      </div>
      {waits && <div className="text-meta text-you">{WAITS}</div>}
      {note && <div className="text-meta break-words text-you">{note}</div>}
      {form}
    </div>
  )
}

export function Line(p: LineProps) {
  return useCells() ? <CellLine {...p} /> : <StackLine {...p} />
}

const UNSET = 'unset'

// A setting's full name, breaking at its dots.
function FullName({ feature, name }: { feature: string; name: string }) {
  const [first, ...rest] = (feature + '.' + name).split('.')
  return (
    <>
      {first}
      {rest.map((part, i) => (
        <Fragment key={i}>
          .<wbr />
          {part}
        </Fragment>
      ))}
    </>
  )
}

type ReadProps = { feature: string; row: SwitchRow | ConfigRow; value?: string }

// A setting outside Settings, only read there; `value` is what a switch stands at.
export function SettingReadLine({ feature, row, value }: ReadProps) {
  const own = 'values' in row
  return (
    <StackLine
      keyed
      dotted
      name={<FullName feature={feature} name={row.key} />}
      doc={row.doc}
      fallback={own ? valueText(row.default) : shownValue(row, defaultOf(row))}
      signs={{ ...signsOf(row), edit: false }}
      waits={own ? undefined : row.pending}
      value={
        <span className="block text-right font-mono break-words whitespace-pre-wrap">
          {own ? valueText(value) : shownValue(row, row.value)}
        </span>
      }
    />
  )
}

// A key a proposal changes, as Settings draws it: the value in effect, the one to come, what the key means and its signs.
export function SettingChangeLine({ c, unset = UNSET }: { c: SettingChange; unset?: string }) {
  const to = c.gone ? UNSET : shownValue(c, c.value)
  return (
    <StackLine
      keyed
      dotted
      name={
        <>
          <FullName feature={c.feature} name={c.key} />
          {c.new && <span className="ml-2.5 text-meta font-semibold whitespace-nowrap text-claude">new</span>}
        </>
      }
      doc={c.doc}
      fallback={shownValue(c, c.gone ? c.builtin : defaultOf(c))}
      signs={{ ...signsOf(c), edit: false }}
      waits={c.pending}
      value={
        <span className="block text-right font-mono break-words whitespace-pre-wrap text-mute">
          {c.was === '' ? unset : shownValue(c, c.was)}
          <span aria-hidden className="text-faint">
            {' → '}
          </span>
          <span className="sr-only"> to </span>
          <span className={clsx('font-semibold', c.gone || isEmpty(c.value) ? 'text-mute' : 'text-fg')}>{to}</span>
        </span>
      }
    />
  )
}
