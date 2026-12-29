import clsx from 'clsx'
import { useCallback, useEffect, useState } from 'react'

import { errorText } from '../lib/error'
import { useAnchor, usePanel } from '../lib/route'
import { shownRows } from '../lib/rows'

import type { BanterEntry, CallRow } from '../api/web'

// A server answer: the newest `window` entries below a cursor, the count of the whole list and the cursor of the page below.
export type WindowPage<T> = { entries: T[]; total: number; before?: string; window: number }

// Reads the window of entries below the cursor `before`; empty `before` is the newest.
export type ReadWindow<T = BanterEntry, P extends WindowPage<T> = WindowPage<T>> = (
  before: string,
  signal: AbortSignal,
) => Promise<P>

// An entry's identity, its place in the server's order (the cursor of the page below it) and that order, newest first.
export type Order<T> = { key: (e: T) => string; cursor: (e: T) => string; newest: (a: T, b: T) => number }

type Held<T, P> = {
  scope: string
  entries: T[]
  total: number
  window: number
  expanded: boolean
  loaded: boolean
  err: string
  first?: P
}

const fresh = <T, P>(scope: string): Held<T, P> => ({
  scope,
  entries: [],
  total: 0,
  window: 0,
  expanded: false,
  loaded: false,
  err: '',
})

// An entry's place in the server's order, the cursor of the page below it.
const cursorOf = (e: BanterEntry) => `${e.ts}:${e.key}`

// Newest first: by time, then kind, then id.
export function newest(a: BanterEntry, b: BanterEntry) {
  if (a.ts !== b.ts) return b.ts - a.ts
  if (a.kind !== b.kind) return a.kind < b.kind ? 1 : -1
  return b.id - a.id
}

export const banterOrder: Order<BanterEntry> = { key: e => e.key, cursor: cursorOf, newest }

// The server's order of a window of calls: time, then id, newest first.
export const callOrder: Order<CallRow> = {
  key: c => String(c.id),
  cursor: c => `${c.at}:${c.id}`,
  newest: (a, b) => b.at - a.at || b.id - a.id,
}

const MCP = /^mcp__.*?__/

export const callKind = (c: CallRow) => c.kind || (MCP.test(c.tool) ? 'mcp' : '')

// What a call's row says: its command, else in a `bare` list its kind and target.
export const callTitle = (c: CallRow, bare: boolean) =>
  bare ? [callKind(c), c.target].filter(Boolean).join(' · ') || '—' : c.command.replace(MCP, '')

function checked<P extends { entries: unknown }>(page: P) {
  if (!Array.isArray(page.entries)) throw new Error('not a window page')
  return page
}

// Merge a page into what is held; until the user asked for more, only the newest window stays.
// A re-read of the newest page replaces what is held at or above its last entry: an entry that left the list goes.
function merge<T, P extends WindowPage<T>>(
  o: Order<T>,
  h: Held<T, P>,
  scope: string,
  page: P,
  more: boolean,
): Held<T, P> {
  const base = h.scope === scope ? h : fresh<T, P>(scope)
  const tail = page.entries.at(-1)
  let kept = base.entries
  if (!more) kept = tail ? kept.filter(e => o.newest(e, tail) > 0) : []
  const byKey = new Map(kept.map(e => [o.key(e), e]))
  for (const e of page.entries) byKey.set(o.key(e), e)
  const expanded = base.expanded || more
  let entries = [...byKey.values()].sort(o.newest)
  if (!expanded) entries = entries.slice(0, page.window)
  const total = more && !page.entries.length ? entries.length : page.total
  return {
    ...base,
    entries,
    total,
    window: page.window,
    expanded,
    loaded: true,
    err: '',
    first: more ? base.first : page,
  }
}

const start = <T, P extends WindowPage<T>>(o: Order<T>, scope: string, seed?: P) =>
  seed ? merge(o, fresh<T, P>(scope), scope, seed, false) : fresh<T, P>(scope)

// The newest window of a server-paged list of `scope`, read again when `stamp` changes; `more` reads the page below.
// `want` is a linked entry, `beyond` a held one older than it, `seed` the first window, `first` the newest page last read.
export function useWindow<T, P extends WindowPage<T> = WindowPage<T>>({
  scope,
  stamp,
  read,
  order,
  want,
  beyond,
  seed,
}: {
  scope: string
  stamp: string
  read: ReadWindow<T, P>
  order: Order<T>
  want?: (e: T) => boolean
  beyond?: (e: T) => boolean
  seed?: P
}) {
  const [held, setHeld] = useState(() => start(order, scope, seed))
  const [ask, setAsk] = useState({ scope: '', cursor: '' })
  const cur = held.scope === scope ? held : start(order, scope, seed)
  const { entries, total, err } = cur
  const tail = entries.at(-1)
  const cursor = tail ? order.cursor(tail) : ''
  const hidden = Math.max(0, total - entries.length)
  const found = !want || entries.some(want)
  const passed = !!beyond && entries.some(beyond)
  const seeking = cur.loaded && !found && !passed && hidden > 0 && !err
  const next = (ask.scope === scope && ask.cursor) || (seeking ? cursor : '')

  useEffect(() => {
    const ctrl = new AbortController()
    read('', ctrl.signal)
      .then(checked)
      .then(
        page => setHeld(h => merge(order, h, scope, page, false)),
        (e: unknown) => {
          if (!ctrl.signal.aborted)
            setHeld(h => ({ ...(h.scope === scope ? h : fresh<T, P>(scope)), err: errorText(e) }))
        },
      )
    return () => ctrl.abort()
  }, [read, order, scope, stamp])

  const older = useCallback(
    (before: string, signal: AbortSignal) =>
      read(before, signal)
        .then(checked)
        .then(
          page => setHeld(h => merge(order, h, scope, page, true)),
          (e: unknown) => {
            if (!signal.aborted) setHeld(h => ({ ...h, err: errorText(e) }))
          },
        ),
    [read, order, scope],
  )

  useEffect(() => {
    if (!next) return
    const ctrl = new AbortController()
    void older(next, ctrl.signal).then(() => {
      if (!ctrl.signal.aborted) setAsk({ scope, cursor: '' })
    })
    return () => ctrl.abort()
  }, [next, older, scope])

  return {
    entries,
    total,
    hidden,
    err,
    busy: !!next,
    more: () => setAsk({ scope, cursor }),
    ready: cur.loaded && (found || passed || hidden === 0 || !!err), // the first page is in and the `want` entry held, or the search is over
    missed: cur.loaded && !!want && !found && !err && (passed || hidden === 0), // the `want` entry is in no page
    first: cur.first,
  }
}

// A stamp that changes every ms while the page is visible, for a windowed list to read its newest page again.
export function useTick(ms: number) {
  const [n, setN] = useState(0)
  useEffect(() => {
    const t = setInterval(() => {
      if (!document.hidden) setN(k => k + 1)
    }, ms)
    return () => clearInterval(t)
  }, [ms])
  return String(n)
}

// The window of a list held whole by the page, `more` adds a window; an anchor on a row past it opens the window to it.
export function useShown<T>(rows: T[], at?: (row: T, anchor: string) => boolean, size = shownRows()) {
  const [count, setCount] = useState(size)
  const anchor = useAnchor()
  const behind = at && anchor ? rows.findIndex(r => at(r, anchor)) : -1
  if (behind >= count) setCount(behind + 1)
  const shown = rows.slice(0, count)
  return { shown, hidden: rows.length - shown.length, more: () => setCount(n => n + size) }
}

// `Show more M` under a windowed list; `true` is a list of no known count. `flush` drops the side padding. `rowKey`
// makes it a stop of a desk's arrows, `on` the picked one, `hot` while the list has focus.
export function ShowMore({
  hidden,
  busy = false,
  onShow,
  flush,
  rowKey,
  on,
  hot,
}: {
  hidden: number | true
  busy?: boolean
  onShow: () => void
  flush?: boolean
  rowKey?: string
  on?: boolean
  hot?: boolean
}) {
  const panel = usePanel()
  if (hidden !== true && hidden <= 0) return null
  return (
    <button
      type="button"
      disabled={busy}
      onClick={onShow}
      data-list-row={rowKey ? '' : undefined}
      data-desk-row={rowKey}
      data-select-row={rowKey || flush ? undefined : ''}
      aria-current={on || undefined}
      className={clsx(
        'block w-full cursor-pointer py-1.5 text-left text-12 text-mute hover:text-fg disabled:cursor-default disabled:opacity-60',
        'in-data-key-cue:w-fit in-data-key-cue:rounded-md',
        !flush && (panel ? 'px-3' : 'px-4'),
        rowKey && 'scroll-mb-16',
        on &&
          'shadow-[inset_2px_0_0_var(--color-accent)] outline-none focus-visible:outline-none in-data-key-cue:shadow-none',
        on && (hot ? 'bg-accent/15' : 'bg-hover'),
      )}
    >
      {hidden === true ? 'Show more' : `Show more ${hidden}`}
    </button>
  )
}
