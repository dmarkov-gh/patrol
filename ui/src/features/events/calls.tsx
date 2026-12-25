import clsx from 'clsx'
import { Ban, Check, Circle, RotateCw, Square, X, type LucideIcon } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'

import {
  Age,
  AgentList,
  Critter,
  Empty,
  getCalls,
  headBtn,
  ListDetail,
  memberOf,
  members,
  Menu,
  MENU_BTN,
  MenuLabel,
  PageHead,
  pageLabel,
  PICKED,
  PickHint,
  Reason,
  recordHref,
  RecordPane,
  replaceRoute,
  ShowMore,
  Skeleton,
  ToneText,
  useAnchor,
  useAnchorFlash,
  useInListDetail,
  usePanel,
  usePick,
  usePickHref,
  useTick,
  useWindow,
  type Order,
  type ReadWindow,
} from '../../sdk'
import { callsRoute, parseCalls, printCalls, type CallsFilter } from './calls-query'
import { refFilter } from './events'

import type { CallPage, CallRow, Tone } from '../../sdk'

const POLL_MS = 10000
const NONE = '—'

const anchorOf = (c: CallRow) => 'call-' + c.id
const idOf = (anchor: string) => /^call-(\d+)$/.exec(anchor)?.[1]

// The server's order of a window of calls: time, then id, newest first.
export const callOrder: Order<CallRow> = {
  key: anchorOf,
  cursor: c => `${c.at}:${c.id}`,
  newest: (a, b) => b.at - a.at || b.id - a.id,
}

type Mark = { icon: LucideIcon; tone: Tone; fill?: boolean }

const STATUS: Record<string, Mark> = {
  ok: { icon: Check, tone: 'done' },
  failed: { icon: X, tone: 'fail' },
  denied: { icon: Ban, tone: 'fail' },
  background: { icon: RotateCw, tone: 'work' },
  interrupted: { icon: Square, tone: 'idle', fill: true },
}
const UNKNOWN: Mark = { icon: Circle, tone: 'idle' }

function Status({ status }: { status: string }) {
  const { icon: Icon, tone, fill } = STATUS[status] ?? UNKNOWN
  return (
    <ToneText tone={tone}>
      <span className="inline-flex items-center gap-1 whitespace-nowrap">
        <Icon className={clsx('size-3 flex-none', fill && 'fill-current')} />
        {status}
      </span>
    </ToneText>
  )
}

/** A run time in ms: `42ms`, `1.4s`, `1m 12s`, `2h 5m`. */
export function runTime(ms: number): string {
  if (ms < 1000) return `${ms}ms`
  const s = Math.floor(ms / 1000)
  if (s < 60) return `${Math.floor(ms / 100) / 10}s`
  if (s < 3600) return `${Math.floor(s / 60)}m ${s % 60}s`
  return `${Math.floor(s / 3600)}h ${Math.floor((s % 3600) / 60)}m`
}

const MCP = /^mcp__.*?__/
const kindOf = (c: CallRow) => c.kind || (MCP.test(c.tool) ? 'mcp' : '')
const runOf = (c: CallRow) => (c.run_ms === undefined ? NONE : runTime(c.run_ms))
const placeOf = (c: CallRow) => [kindOf(c), c.target].filter(Boolean).join(' · ') || NONE

// The head of the call's member, in a slot of one size.
const Head = ({ who }: { who: string }) => (
  <span className="flex h-6.5 w-8 flex-none items-center justify-center">
    <Critter kind={memberOf(who)?.kind ?? who} name={who} mood="waits" head />
  </span>
)

const WIDE =
  'grid-cols-[2.5rem_9rem_6.5rem_9.5rem_minmax(0,1fr)_6.5rem_4rem] items-center gap-x-3 px-4 py-2 @max-[70rem]:grid-cols-[2.5rem_8rem_5.5rem_8rem_minmax(0,1fr)_6rem_4rem]'

function WideCells({ c, title }: { c: CallRow; title: string }) {
  return (
    <>
      <Age epoch={c.at} className="text-time text-faint" />
      <span className="flex min-w-0 items-center gap-2">
        <Head who={c.who} />
        <span className="truncate">{c.who}</span>
      </span>
      <span className="truncate text-mute">{kindOf(c) || NONE}</span>
      <span className="truncate font-mono text-mute" title={c.target}>
        {c.target || NONE}
      </span>
      <span className="truncate font-mono" title={c.command || undefined}>
        {title}
      </span>
      <Status status={c.status} />
      <span className="text-right text-mute tabular-nums">{runOf(c)}</span>
    </>
  )
}

function NarrowCells({ c, title, bare }: { c: CallRow; title: string; bare: boolean }) {
  return (
    <>
      <Head who={c.who} />
      <span className="min-w-0">
        <span className="block truncate font-mono" title={bare ? undefined : c.command}>
          {title}
        </span>
        <span className="block truncate text-meta text-mute">
          {c.who}
          {!bare && kindOf(c) && ` · ${kindOf(c)}`}
          {!bare && c.target && (
            <>
              {' · '}
              <span className="font-mono">{c.target}</span>
            </>
          )}
          {' · '}
          <Age epoch={c.at} className="text-faint" />
        </span>
      </span>
      <span className="flex flex-col items-end">
        <Status status={c.status} />
        <span className="text-meta text-mute tabular-nums">{runOf(c)}</span>
      </span>
    </>
  )
}

function CallLine({ c, bare, narrow }: { c: CallRow; bare: boolean; narrow: boolean }) {
  const anchor = anchorOf(c)
  const picked = usePick(anchor)
  const to = usePickHref(anchor, recordHref('call', c.id))
  const title = bare ? placeOf(c) : c.command.replace(MCP, '')
  return (
    <a
      id={anchor}
      href={to}
      data-pick={anchor}
      data-list-row
      className={clsx(
        'grid min-w-0 border-t border-line text-12 first:border-t-0 hover:bg-hover focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-accent',
        narrow ? 'grid-cols-[2rem_minmax(0,1fr)_auto] items-center gap-x-2 px-3 py-2' : WIDE,
        picked && PICKED,
      )}
    >
      {narrow ? <NarrowCells c={c} title={title} bare={bare} /> : <WideCells c={c} title={title} />}
    </a>
  )
}

const FIELD =
  'h-7 min-w-0 rounded-lg border border-line bg-panel px-2.5 text-12 text-fg placeholder:text-mute focus-visible:outline-2 focus-visible:outline-accent'

// A text filter, applied on Enter and on leaving the field; one `apply` refuses stays marked and unapplied.
function FilterField({
  name,
  value,
  apply,
  search,
  className,
}: {
  name: string
  value: string
  apply: (text: string) => boolean
  search?: boolean
  className: string
}) {
  const [seen, setSeen] = useState(value)
  const [text, setText] = useState(value)
  const [bad, setBad] = useState(false)
  if (seen !== value) {
    setSeen(value)
    setText(value)
    setBad(false)
  }
  const commit = () => setBad(text.trim() !== value && !apply(text.trim()))
  return (
    <input
      type="text"
      aria-label={name}
      aria-invalid={bad}
      placeholder={search ? name + ' /' : name}
      value={text}
      data-page-search={search ? '' : undefined}
      onChange={e => setText(e.target.value)}
      onBlur={commit}
      onKeyDown={e => {
        if (e.key === 'Enter') commit()
      }}
      className={clsx(FIELD, className, bad && 'border-fail')}
    />
  )
}

// `#12` or `ABC-1` as a filter, `NOTASK-slug` too; null is no reference.
function refOf(text: string): Pick<CallsFilter, 'item' | 'task'> | null {
  const slug = /^notask-([a-z0-9-]+)$/i.exec(text)
  return slug ? { task: 'NOTASK-' + slug[1].toLowerCase() } : refFilter(text)
}

function PickMenu({
  name,
  value,
  options,
  onPick,
  className,
}: {
  name: string
  value: string
  options: string[]
  onPick: (v: string) => void
  className: string
}) {
  const all = value && !options.includes(value) ? [value, ...options] : options
  return (
    <Menu
      title={name}
      labelled
      align="start"
      triggerClass={clsx(MENU_BTN, className)}
      trigger={<MenuLabel name={name} value={value || 'All'} />}
      items={['', ...all].map(v => ({
        label: v || 'All',
        checked: value === v,
        radio: true,
        onSelect: () => onPick(v),
      }))}
    />
  )
}

type Span = { from?: number; to?: number }

const PRESETS: [string, number][] = [
  ['Last hour', 3600],
  ['Last 24h', 86400],
  ['Last 7d', 7 * 86400],
]

const two = (n: number) => String(n).padStart(2, '0')

// An epoch as the value of a datetime-local input, and back.
function localOf(epoch?: number): string {
  if (!epoch) return ''
  const d = new Date(epoch * 1000)
  return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}T${two(d.getHours())}:${two(d.getMinutes())}`
}

function epochOf(local: string): number | undefined {
  const at = Math.floor(new Date(local).getTime() / 1000)
  return at > 0 ? at : undefined
}

const shortOf = (epoch: number) => localOf(epoch).slice(5).replace('T', ' ')

function spanLabel({ from, to }: Span): string {
  if (from && to) return `${shortOf(from)} – ${shortOf(to)}`
  if (from) return 'from ' + shortOf(from)
  return to ? 'to ' + shortOf(to) : 'All'
}

function TimePanel({ span, onPick }: { span: Span; onPick: (s: Span, label?: string) => void }) {
  const [from, setFrom] = useState(localOf(span.from))
  const [to, setTo] = useState(localOf(span.to))
  const field = (name: string, value: string, set: (v: string) => void) => (
    <label className="flex items-center gap-2 px-1.5 text-12 text-mute">
      <span className="w-9 flex-none">{name}</span>
      <input
        type="datetime-local"
        value={value}
        onChange={e => set(e.target.value)}
        className={clsx(FIELD, 'flex-1')}
      />
    </label>
  )
  const row = 'h-7 cursor-pointer rounded-md px-1.5 text-left text-12h hover:bg-hover'
  return (
    <div className="flex w-64 flex-col gap-1">
      <button type="button" className={row} onClick={() => onPick({})}>
        All
      </button>
      {PRESETS.map(([label, secs]) => (
        <button
          key={label}
          type="button"
          className={row}
          onClick={() => onPick({ from: Math.floor(Date.now() / 1000) - secs }, label)}
        >
          {label}
        </button>
      ))}
      <div className="mt-1 flex flex-col gap-1.5 border-t border-line pt-2">
        {field('From', from, setFrom)}
        {field('To', to, setTo)}
        <button
          type="button"
          className={clsx(headBtn, 'justify-center border-line hover:bg-hover')}
          onClick={() => onPick({ from: epochOf(from), to: epochOf(to) })}
        >
          Apply
        </button>
      </div>
    </div>
  )
}

function Filters({ f, kinds, statuses }: { f: CallsFilter; kinds: string[]; statuses: string[] }) {
  const [preset, setPreset] = useState<{ from?: number; label: string }>()
  const set = (part: CallsFilter) => replaceRoute(...callsRoute({ ...f, ...part }))
  const apply = (part: CallsFilter) => {
    set(part)
    return true
  }
  const agents = [
    ...new Set([...members().map(m => m.role), 'chat', 'patrol', 'user', ...(f.agent ? [f.agent] : [])]),
  ].sort()
  const byPreset = preset?.from !== undefined && preset.from === f.from && !f.to
  const time = byPreset ? preset.label : spanLabel(f)
  return (
    <div data-sub-block="Filters" className="grid min-w-0 grid-cols-2 items-center gap-2 @2xl:flex @2xl:flex-wrap">
      <Menu
        title="Agent"
        labelled
        align="start"
        triggerClass={clsx(MENU_BTN, 'w-full @2xl:w-36')}
        trigger={<MenuLabel name="Agent" value={f.agent ?? 'All'} />}
        items={[]}
        panel={close => (
          <AgentList
            items={['', ...agents]}
            picked={f.agent ?? ''}
            onPick={a => {
              set({ agent: a === f.agent ? undefined : a })
              close()
            }}
          />
        )}
      />
      <PickMenu
        name="Kind"
        value={f.kind ?? ''}
        options={kinds}
        onPick={kind => set({ kind })}
        className="w-full @2xl:w-36"
      />
      <PickMenu
        name="Status"
        value={f.status ?? ''}
        options={statuses}
        onPick={status => set({ status })}
        className="w-full @2xl:w-40"
      />
      <Menu
        title={'Time: ' + time}
        labelled
        align="start"
        triggerClass={clsx(MENU_BTN, 'w-full @2xl:w-44')}
        trigger={<MenuLabel name="Time" value={time} />}
        items={[]}
        panel={close => (
          <TimePanel
            span={f}
            onPick={(span, label) => {
              setPreset(label ? { from: span.from, label } : undefined)
              set({ from: span.from, to: span.to })
              close()
            }}
          />
        )}
      />
      <FilterField
        name="Task or issue"
        value={f.item ? '#' + f.item : (f.task ?? '')}
        search
        apply={text => {
          const ref = refOf(text)
          return !!ref && apply({ item: ref.item, task: ref.task })
        }}
        className="@2xl:w-40"
      />
      <FilterField name="Session" value={f.session ?? ''} apply={session => apply({ session })} className="@2xl:w-44" />
      <FilterField name="Target" value={f.target ?? ''} apply={target => apply({ target })} className="@2xl:w-36" />
      {printCalls(f) && (
        <button
          type="button"
          onClick={() => replaceRoute(...callsRoute({}))}
          className={clsx(headBtn, 'justify-self-start border-line bg-panel hover:bg-hover')}
        >
          Reset
        </button>
      )}
    </div>
  )
}

// Flashes the anchored row; in Lookout an anchor outside the rows read opens the call's record page.
function CallsAnchor({ ready, id, held }: { ready: boolean; id?: string; held: boolean }) {
  const active = useInListDetail()
  useAnchorFlash(undefined, ready && held, active)
  useEffect(() => {
    if (ready && id && !held && !active) location.replace(recordHref('call', id))
  }, [ready, id, held, active])
  return null
}

function callDetail(anchor: string, gone: boolean) {
  const id = idOf(anchor)
  return id ? <RecordPane table="call" id={id} gone={gone} aside={<PickHint />} /> : undefined
}

// The Calls page of events: the agents' tool calls, newest first, narrowed by `query`, the filter segment of its address.
export function CallsPage({ query }: { query?: string }) {
  const panel = usePanel()
  const f = parseCalls(query)
  const key = printCalls(f)
  const read = useCallback<ReadWindow<CallRow, CallPage>>((before, signal) => getCalls(key, before, signal), [key])
  const win = useWindow<CallRow, CallPage>({ scope: key, stamp: useTick(POLL_MS), read, order: callOrder })
  const anchor = useAnchor()
  const id = idOf(anchor)
  const first = win.first
  const [lists, setLists] = useState<{ kinds: string[]; statuses: string[] }>({ kinds: [], statuses: [] })
  if (first && (first.kinds.join() !== lists.kinds.join() || first.statuses.join() !== lists.statuses.join()))
    setLists({ kinds: first.kinds, statuses: first.statuses })
  const bare = !!first?.bare
  const rows = win.entries
  return (
    <div id="patrol-calls" className="@container flex min-w-0 flex-col">
      <PageHead title={pageLabel('calls')} />
      <div className="flex min-w-0 flex-col gap-3">
        <Filters f={f} {...lists} />
        {bare && (
          <div className="text-meta text-mute">This list leaves out the commands; a call’s page shows its own.</div>
        )}
        {!first && !win.err ? (
          <Skeleton />
        ) : (
          <ListDetail detail={callDetail}>
            <CallsAnchor ready={!!first} id={id} held={rows.some(c => anchorOf(c) === anchor)} />
            <div className="card flex flex-col overflow-hidden">
              {win.err && (
                <div className="px-3 py-2">
                  <Reason>{win.err}</Reason>
                </div>
              )}
              {first && !rows.length && <Empty compact>No call matches.</Empty>}
              {rows.map(c => (
                <CallLine key={c.id} c={c} bare={bare} narrow={panel || !!id || bare} />
              ))}
              {win.hidden > 0 && (
                <div className="border-t border-line">
                  <ShowMore hidden busy={win.busy} onShow={win.more} />
                </div>
              )}
            </div>
          </ListDetail>
        )}
      </div>
    </div>
  )
}
