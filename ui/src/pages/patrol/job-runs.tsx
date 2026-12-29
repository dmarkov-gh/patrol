import clsx from 'clsx'
import { ChevronRight } from 'lucide-react'
import { useEffect, useState, type ReactNode } from 'react'

import { getJobRuns } from '../../lib/api'
import { errorText } from '../../lib/error'
import { ToneText } from '../../rows/parts'
import { Age } from '../../ui/marks'
import { RecordLink, recordHref } from '../../ui/record-link'
import { RecordPeek } from '../../ui/record-links'
import { JOB_TONE, jobState } from '../areas/areas'
import { Failed } from '../columns-parts'

import type { Page, Run } from '../../api/jobrun'

export const tookOf = (r: Run) => {
  const s = Math.max(0, r.ended - r.started)
  if (s < 60) return s + 's'
  if (s < 3600) return Math.floor(s / 60) + 'm ' + (s % 60) + 's'
  return Math.floor(s / 3600) + 'h ' + Math.floor((s % 3600) / 60) + 'm'
}

const FOLD = 'inline-flex cursor-pointer list-none items-center gap-1 text-meta text-mute select-none hover:text-fg'

function RunRow({ r }: { r: Run }) {
  const state = jobState(r)
  return (
    <li className="min-w-0 border-t border-line py-1 first:border-t-0">
      <div className="flex min-w-0 items-center gap-2 text-12">
        <ToneText tone={JOB_TONE[state]}>{state}</ToneText>
        {(state === 'failed' || state === 'finding') && <span className="text-mute">exit {r.exit}</span>}
        {r.ended > 0 && <span className="text-mute tabular-nums">{tookOf(r)}</span>}
        <Age epoch={r.started} className="text-time text-faint" />
        {state === 'ok' && r.output && <span className="min-w-0 truncate text-mute">{r.output}</span>}
        <span className="ml-auto flex flex-none items-center gap-2">
          {!!r.area_run && <RecordLink kind="run" id={r.area_run} href={recordHref('area_run', r.area_run)} bare />}
          <RecordLink
            kind="job_run"
            id={r.id}
            href={recordHref('job_run', r.id)}
            bare
            card={<RecordPeek table="job_run" id={String(r.id)} />}
          />
        </span>
      </div>
    </li>
  )
}

type Load = (before: number, signal?: AbortSignal) => Promise<Page>

// The newest page over the read ones, which stay below it while the two meet.
function withNewest(was: Page | undefined, next: Page): Page {
  const last = next.runs.at(-1)
  if (!last || !was?.runs.some(r => r.id === last.id)) return next
  return { runs: [...next.runs, ...was.runs.filter(r => r.id < last.id)], total: next.total }
}

// A job's finished runs, newest first: the newest page once `on`, read again over the shown ones when `stamp` changes;
// `more` reads the next one and answers with its first run. The pages of each job stay read.
export function useJobRuns(
  job: string | undefined,
  { on = true, stamp, load }: { on?: boolean; stamp?: number; load?: Load } = {},
) {
  const [held, setHeld] = useState<Partial<Record<string, { page: Page; stamp?: number }>>>({})
  const [busyOf, setBusyOf] = useState<string>()
  const [failed, setFailed] = useState<{ job: string; err: string; more?: boolean; reading?: boolean }>()
  const [tries, setTries] = useState(0)
  const mine = job === undefined ? undefined : held[job]
  const fresh = !!mine && mine.stamp === stamp
  useEffect(() => {
    if (!on || !job || fresh) return
    const ac = new AbortController()
    const first = load ? load(0, ac.signal) : getJobRuns(job, 0, ac.signal)
    first.then(
      next => {
        if (ac.signal.aborted) return
        setHeld(was => ({ ...was, [job]: { page: withNewest(was[job]?.page, next), stamp } }))
        setFailed(undefined)
      },
      (e: unknown) => {
        if (!ac.signal.aborted) setFailed({ job, err: errorText(e) })
      },
    )
    return () => ac.abort()
  }, [on, fresh, job, stamp, load, tries])
  const runs = mine?.page.runs ?? []
  const busy = !!job && busyOf === job
  const more = async (): Promise<Run | undefined> => {
    if (!job || busy) return undefined
    const before = runs.at(-1)?.id ?? 0
    setBusyOf(job)
    setFailed(f => (f?.job === job ? { ...f, reading: true } : f))
    return (load ? load(before) : getJobRuns(job, before)).then(
      next => {
        setHeld(was => {
          const now = was[job]
          if (!now || now.page.runs.at(-1)?.id !== before) return was
          const all = [...now.page.runs, ...next.runs]
          return { ...was, [job]: { ...now, page: { runs: all, total: next.runs.length ? next.total : all.length } } }
        })
        setFailed(f => (f?.job === job ? undefined : f))
        setBusyOf(undefined)
        return next.runs.at(0)
      },
      (e: unknown) => {
        setFailed({ job, err: errorText(e), more: true })
        setBusyOf(undefined)
        return undefined
      },
    )
  }
  const mineFailed = failed?.job === job ? failed : undefined
  const retry = () => {
    if (mineFailed?.reading) return
    if (mineFailed?.more) void more()
    else {
      setFailed(f => f && { ...f, reading: true })
      setTries(n => n + 1)
    }
  }
  const total = mine?.page.total ?? 0
  return {
    retry,
    runs,
    read: !!mine,
    total,
    hidden: total - runs.length,
    busy,
    err: mineFailed?.err,
    reading: !!mineFailed?.reading,
    more,
  }
}

// A job's finished runs, read when the fold first opens; `Show more N` reads the rest, 20 at a time.
export function JobRuns({
  job,
  load,
  defaultOpen = false,
}: {
  job: string
  load?: Load
  defaultOpen?: boolean
}): ReactNode {
  const [open, setOpen] = useState(defaultOpen)
  const { runs, read, hidden, busy, err, reading, retry, more } = useJobRuns(job, { on: open, load })
  return (
    <div className="mt-1 min-w-0">
      <button type="button" aria-expanded={open} onClick={() => setOpen(!open)} className={FOLD}>
        <ChevronRight className={clsx('size-3 transition-transform', open && 'rotate-90')} />
        History
      </button>
      {open && (
        <div className="mt-1 pl-4">
          {err && (
            <Failed reload={retry} reading={reading} flush>
              {err}
            </Failed>
          )}
          {read && !runs.length && <div className="text-12 text-mute">no runs yet</div>}
          {runs.length > 0 && (
            <ul className="flex flex-col">
              {runs.map(r => (
                <RunRow key={r.id} r={r} />
              ))}
            </ul>
          )}
          {hidden > 0 && (
            <button
              type="button"
              disabled={busy}
              onClick={() => void more()}
              className="mt-1 cursor-pointer text-12 text-mute hover:text-fg disabled:cursor-default disabled:opacity-60"
            >
              Show more {hidden}
            </button>
          )}
        </div>
      )}
    </div>
  )
}
