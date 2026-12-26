import { useRef, type ReactNode } from 'react'
import clsx from 'clsx'

import { Empty, useDeskLevel, useRecordRow } from '../../sdk'
import {
  BusyNow,
  CaptureList,
  DayBlock,
  FeatureTable,
  Funcs,
  Holds,
  OpenedCapture,
  PageTiles,
  poolsOf,
  Pools,
  Queries,
  Streams,
  TabPart,
  Tiles,
  when,
  WorstBuild,
  type RuntimePart,
  type useCaptures,
  type useDay,
} from './runtime'
import { heading, type TabReading } from './runtime-page'

import type { Entry, Reading } from '../../sdk'

const BOX = 'flex min-h-0 flex-col gap-3 overflow-y-auto border-t border-line px-3 py-2.5'

const failed = (err: string) => <div className="text-12h text-fail">{err}</div>

const waiting = (err: string) => (err ? failed(err) : <Empty compact>Loading…</Empty>)

function CaptureRow({
  entry,
  first,
  on,
  onOpen,
}: {
  entry: Entry
  first: boolean
  on: boolean
  onOpen: (name: string) => void
}) {
  const mark = useRecordRow({ enter: () => onOpen(entry.name), label: 'open capture' })
  return (
    <button
      {...mark}
      type="button"
      data-capture={entry.name}
      data-desk-into={first ? '' : undefined}
      aria-pressed={on}
      onClick={() => onOpen(entry.name)}
      className={clsx(
        'flex h-8 w-full flex-none cursor-pointer items-center gap-2 px-3 text-left text-12 hover:bg-hover/60',
        on && 'font-semibold',
      )}
    >
      <span className="min-w-0 flex-1 truncate">{entry.reason}</span>
      <span className="flex-none text-mute tabular-nums">{when(entry.at)}</span>
    </button>
  )
}

// The captures with the opened one as a column to their right, a level Esc closes onto its row. Wide, the two columns
// scroll apart.
function CaptureColumns({ captures, expanded }: { captures: ReturnType<typeof useCaptures>; expanded?: boolean }) {
  const { list, opened, err, open, close } = captures
  const rows = useRef<HTMLDivElement>(null)
  const level = useDeskLevel(
    opened
      ? {
          close: () => {
            const all = rows.current?.querySelectorAll<HTMLElement>('[data-capture]') ?? []
            ;[...all].find(el => el.dataset.capture === opened.name)?.focus({ preventScroll: true })
            close()
          },
          changed: false,
          to: 'close capture',
        }
      : undefined,
  )
  // A column is a scrolling body of its own only when wide, else the whole record is.
  const own = expanded ? '' : undefined
  const scrolls = expanded && 'min-h-0 overflow-y-auto'
  return (
    <div
      {...level}
      data-desk-body={expanded ? undefined : ''}
      className={clsx('flex min-h-0 border-t border-line', expanded ? 'flex-1 overflow-hidden' : 'overflow-y-auto')}
    >
      <div
        ref={rows}
        data-desk-body={own}
        className={clsx('py-2.5', opened ? 'w-64 flex-none border-r border-line' : 'min-w-0 flex-1', scrolls)}
      >
        {list ? (
          <CaptureList
            list={list}
            expanded={expanded}
            pad="px-3"
            row={(c, at) => (
              <CaptureRow key={c.name} entry={c} first={at === 0} on={opened?.name === c.name} onOpen={open} />
            )}
          />
        ) : (
          !err && <Empty compact>Loading…</Empty>
        )}
        {err && <div className="px-3">{failed(err)}</div>}
      </div>
      {opened && (
        <div data-desk-body={own} className={clsx('flex min-w-0 flex-1 flex-col gap-3 px-3 py-2.5', scrolls)}>
          <div className={heading}>
            {opened.reason} · {when(opened.at)}
          </div>
          <OpenedCapture key={opened.name} opened={opened} expanded={expanded} />
        </div>
      )}
    </div>
  )
}

function DayPart({ day, err }: ReturnType<typeof useDay>): ReactNode {
  if (day?.points.length) return <DayBlock day={day} bare />
  if (err) return failed(err)
  return day ? <span className="text-12 text-faint">no readings</span> : <Empty compact>Loading…</Empty>
}

type Live = { part: Exclude<RuntimePart['id'], 'day' | 'captures'>; r: Reading; tab: TabReading | null; err: string }

function LivePart({ part, r, tab, err, expanded }: Live & { expanded?: boolean }): ReactNode {
  const columns = expanded ? 'grid grid-cols-2 items-start gap-x-6 gap-y-3' : 'flex flex-col gap-3'
  switch (part) {
    case 'overview':
      return <Tiles r={r} />
    case 'database':
      return (
        <>
          <Pools r={r} />
          <Holds list={r.writer} expanded={expanded} />
          <div className={columns}>
            {poolsOf(r).map(([name]) => (
              <Queries key={name} pool={name} list={r.queries[name] ?? []} expanded={expanded} />
            ))}
          </div>
        </>
      )
    case 'jobs':
      return (
        <>
          <BusyNow r={r} />
          <FeatureTable r={r} expanded={expanded} />
        </>
      )
    case 'goroutines':
      return (
        <Funcs
          heading="Goroutines by function"
          rows={r.funcs.map(f => ({ key: f.name, name: f.name, count: f.count }))}
          expanded={expanded}
        />
      )
    case 'tabs':
      return (
        <>
          <PageTiles r={r} />
          <div className={columns}>
            <Streams list={r.streams ?? []} expanded={expanded} />
            <WorstBuild worst={r.builds.worst} expanded={expanded} />
          </div>
        </>
      )
    case 'tab':
      return tab ? <TabPart tab={tab} expanded={expanded} bare /> : waiting(err)
  }
}

// One part of Runtime as the desk's record draws it, in its own scrolling body; `expanded` draws every list whole.
export function RuntimePartBody({
  part,
  reading,
  tab,
  err,
  day,
  captures,
  expanded,
}: {
  part: RuntimePart['id']
  reading: Reading | null
  tab: TabReading | null
  err: string
  day: ReturnType<typeof useDay>
  captures: ReturnType<typeof useCaptures>
  expanded?: boolean
}): ReactNode {
  if (part === 'captures') return <CaptureColumns captures={captures} expanded={expanded} />
  let body: ReactNode
  if (part === 'day') body = <DayPart {...day} />
  else if (reading) body = <LivePart part={part} r={reading} tab={tab} err={err} expanded={expanded} />
  else body = waiting(err)
  return (
    <div data-desk-body className={BOX}>
      {body}
    </div>
  )
}
