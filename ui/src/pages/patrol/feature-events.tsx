import { useEffect, useState } from 'react'

import { getJournal } from '../../lib/api'
import { shownRows } from '../../lib/rows'
import { fullDate, RowAge } from '../../ui/marks'
import { ShowMore } from '../../ui/windowed-list'
import { Failed } from '../columns-parts'

import type { Event } from '../../api/journal'
import type { FeatureRow } from '../../api/web'

export const failure = (e: unknown) => (e instanceof Error ? e.message : String(e))

export type JournalPages = ReturnType<typeof useJournalPages>

// The journal's newest page of `query` (oldest first within it) and `older` reads the page before; `more` while the last page was full. No query reads nothing.
export function useJournalPages(query?: string) {
  const [held, setHeld] = useState<{
    query: string
    events: Event[]
    more: boolean
    err?: string
    reading?: boolean
  }>()
  const [busy, setBusy] = useState(false)
  const [tries, setTries] = useState(0)
  useEffect(() => {
    if (!query) return
    const ac = new AbortController()
    getJournal(new URLSearchParams(`${query}&limit=${shownRows()}`), ac.signal).then(
      rows => setHeld({ query, events: rows ?? [], more: (rows?.length ?? 0) >= shownRows() }),
      (e: unknown) => {
        if (!ac.signal.aborted) setHeld({ query, events: [], more: false, err: failure(e) })
      },
    )
    return () => ac.abort()
  }, [query, tries])
  const mine = held?.query === query ? held : undefined
  const older = () => {
    const first = mine?.events[0]
    if (!query || !first || busy) return
    setBusy(true)
    setHeld(h => (h?.query === query ? { ...h, reading: true } : h))
    getJournal(new URLSearchParams(`${query}&limit=${shownRows()}&before=${first.seq}`)).then(
      rows => {
        const full = (rows?.length ?? 0) >= shownRows()
        setHeld(h => {
          if (h?.query !== query) return h
          return { ...h, events: [...(rows ?? []), ...h.events], more: full, err: undefined, reading: false }
        })
        setBusy(false)
      },
      (e: unknown) => {
        setHeld(h => (h?.query === query ? { ...h, err: failure(e), reading: false } : h))
        setBusy(false)
      },
    )
  }
  const retry = () => {
    if (mine?.reading) return
    if (mine?.events.length) older()
    else {
      setHeld(h => h && { ...h, reading: true })
      setTries(n => n + 1)
    }
  }
  return { events: mine?.events, more: !!mine?.more, busy, err: mine?.err, reading: !!mine?.reading, older, retry }
}

// An entry covers its own kind; `x.*` every kind starting `x.`.
const kindMatches = (entry: string, kind: string) =>
  entry.endsWith('.*') ? kind.startsWith(entry.slice(0, -1)) : entry === kind

// The kinds the feature publishes with their payload keys, a picked one narrowing its last journal events; `events`
// replaces the fetch, `plain` leaves the kinds out.
export function EventRows({ f, events, plain }: { f: FeatureRow; events?: Event[]; plain?: boolean }) {
  const [picked, setPicked] = useState<string>()
  const kinds = picked ?? f.publishes?.map(p => p.kind).join(',') ?? ''
  const pages = useJournalPages(
    events || !kinds ? undefined : new URLSearchParams({ kind: kinds, of: f.name }).toString(),
  )
  const given = picked ? events?.filter(e => kindMatches(picked, e.kind)) : events
  const rows = [...(given ?? pages.events ?? [])].reverse()
  return (
    <>
      {!plain && !!f.publishes?.length && (
        <div className="flex min-w-0 flex-wrap gap-1.5 px-3 py-2">
          {f.publishes.map(p => (
            <button
              key={p.kind}
              type="button"
              aria-pressed={picked === p.kind}
              onClick={() => setPicked(picked === p.kind ? undefined : p.kind)}
              className={
                'flex items-baseline gap-1.5 rounded-md border px-1.5 py-0.5 font-mono text-meta hover:border-accent ' +
                (picked === p.kind ? 'border-accent bg-hover text-accent' : 'border-line bg-raised')
              }
            >
              {p.kind}
              {!!p.keys?.length && <span className="text-faint">{p.keys.join(' ')}</span>}
            </button>
          ))}
        </div>
      )}
      {!events && pages.err && (
        <Failed reload={pages.retry} reading={pages.reading}>
          {pages.err}
        </Failed>
      )}
      {rows.map(e => (
        <div
          key={e.seq}
          className="flex min-w-0 items-baseline gap-3 border-t border-line px-3 py-2 text-body"
          title={fullDate(e.at)}
        >
          <span className="flex-none font-mono text-mute">{e.kind}</span>
          <span className="min-w-0 flex-1 truncate">{e.text}</span>
          <RowAge ts={e.at} className="flex-none text-time text-faint tabular-nums" />
        </div>
      ))}
      <ShowMore hidden={!events && pages.more ? true : 0} busy={pages.busy} onShow={pages.older} />
    </>
  )
}
